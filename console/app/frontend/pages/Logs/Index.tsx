import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Head, router, usePage } from '@inertiajs/react'
import { Play, Square } from 'lucide-react'
import { toast } from 'sonner'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { TimeRangePicker } from '@/components/TimeRangePicker'
import { AutoRefreshPicker, useAutoRefresh } from '@/components/AutoRefreshPicker'
import { copyText } from '@/components/copyText'
import { useShortcut } from '@/components/useShortcut'
import { Button } from '@/components/ui/button'
import { vizOfForm } from '@/lib/dashboards/dashboard'
import { RunError, fetchHistogram, fetchLogPage, fetchReadableSql, fetchRun, runSql, validateQuery, type QueryProblem } from '@/lib/logs/api'
import {
  EMPTY_BUILDER,
  addFilter,
  builderOf,
  chartField,
  groupBy,
  queryOf,
  type Builder,
  type Chip,
} from '@/lib/logs/builder'
import {
  allLogsNow,
  chooseViz,
  fillEmptyQuery,
  inBuilder,
  linkSearch,
  modesFor,
  openExplorer,
  pickRange,
  resolveRange,
  runExplorer,
  runsOnOpen,
  searchOf,
  switchMode,
  type Explorer,
  type ExplorerState,
  type LinkKind,
  type Mode,
  type TimeRange,
  type Viz,
  typeQuery,
  typeSql,
} from '@/lib/logs/explorerState'
import { binsTime, chartOf } from '@/lib/charts/series'
import { columnsFromSearch, commonValues, fieldInfos, rememberLogs, toggleColumn, withColumns } from '@/lib/logs/columns'
import { errorParts } from '@/lib/logs/errorParts'
import { bucketSeconds, filterByLevel, type HistogramLevel } from '@/lib/logs/histogram'
import { editAsBuilder, pivotQuery, toBuilder } from '@/lib/logs/queryMode'
import { discardSql, enterSql, leaveSql } from '@/lib/logs/sqlMode'
import { PAGE_LOGS, fillStream, keepsFetching, seekLog, startStream, streamEnd, wantOlder, type Log, type Stream } from '@/lib/logs/stream'
import { aroundLog, aroundMissed, narrowAround } from '@/lib/logs/inspector'
import type { Refusal } from '@/lib/logs/refusal'
import type { LogTable } from '@/lib/logs/table'
import { registerPaletteSource } from '@/lib/palette'
import { readLogsAutoRefresh, saveLogsAutoRefresh, type AutoRefresh } from '@/lib/autoRefresh'
import { browserStorage, recordQuery } from '@/lib/recentQueries'
import { SharedProps } from '@/types'
import { BuilderBar, type BuilderView } from './components/BuilderBar'
import { BuilderPanel, type ProjectOption } from './components/BuilderPanel'
import { AddToDashboard } from './components/AddToDashboard'
import { CreateMonitor } from './components/CreateMonitor'
import { GetStarted, TelemetryGetStarted } from './components/GetStarted'
import { CopyLink } from './components/CopyLink'
import { HistogramStrip, type HistogramView } from './components/HistogramStrip'
import { LogInspector } from './components/LogInspector'
import { LogStream, StreamSkeleton } from './components/LogStream'
import { LogTableView, type TableChart } from './components/LogTableView'
import { RefusalNotice, type RefusalNoticeProps } from './components/RefusalNotice'
import { ModeSwitch } from './components/ModeSwitch'
import { QueryBox, type LeavingQuery } from './components/QueryBox'
import { SqlBox } from './components/SqlBox'
import { TagMenuProvider, type OnFilter, type OnSummarize } from './components/TagMenu'

interface LogsIndexProps {
  project: ProjectOption
  projects: ProjectOption[]
  sql_queries_enabled: boolean
  get_started: { kind: 'snippets'; url: string; key: string | null } | { kind: 'telemetry'; capture_setup_path: string; has_key: boolean }
  has_logs?: boolean | null
}

type Result =
  | { status: 'waiting' }
  | { status: 'running' }
  | { status: 'cancelled' }
  | { status: 'error'; message: string; sql?: string }
  | { status: 'refused'; refusal: Refusal }
  | { status: 'done'; stream: Stream; loadingOlder: boolean; olderError: string | null }
  | { status: 'table'; table: LogTable; elapsedMs: number | null }

interface Run {
  controller: AbortController
  query: string
  from: Date
  to: Date
  force: boolean
}

export default function LogsIndex({ project, projects, sql_queries_enabled, get_started, has_logs }: LogsIndexProps) {
  const { current_org: currentOrg, current_user: currentUser } = usePage<SharedProps>().props
  const orgSlug = currentOrg?.slug ?? ''
  const viewer = currentUser?.id ?? null
  const basePath = `/${orgSlug}/projects/${project.slug}/logs`
  const modes = modesFor(sql_queries_enabled)
  const projectQuery = queryOf(EMPTY_BUILDER, project.slug)

  // Back remounts the page (Inertia restores it without preserving state), so
  // reading the URL once here is enough to undo the last run.
  const [explorer, setExplorer] = useState<Explorer>(() => fillEmptyQuery(openExplorer(window.location.search, modes), projectQuery))
  const latest = useRef(explorer)
  latest.current = explorer
  const [result, setResult] = useState<Result>(() => runsOnOpen(explorer) ? { status: 'running' } : { status: 'waiting' })
  const [histogram, setHistogram] = useState<HistogramView>({ status: 'running' })
  const [builderView, setBuilderView] = useState<BuilderView>(() =>
    explorer.current.query === '' || explorer.current.query === projectQuery ? { status: 'ready', builder: EMPTY_BUILDER } : { status: 'reading' })
  const [inspected, setInspected] = useState<Log | null>(null)
  const [problems, setProblems] = useState<QueryProblem[]>([])
  const [leaving, setLeaving] = useState<LeavingQuery | null>(null)
  const [sqlSeed, setSqlSeed] = useState<string | null>(null)
  const [leavingSql, setLeavingSql] = useState<Mode | null>(null)
  const currentRun = useRef<Run | null>(null)
  const [columns, setColumns] = useState<string[]>(() => columnsFromSearch(window.location.search))
  const shownColumns = useRef(columns)
  shownColumns.current = columns

  const fill = useCallback((run: Run, stream: Stream) => {
    const show = (s: Stream) => {
      if (currentRun.current === run) setResult({ status: 'done', stream: s, loadingOlder: keepsFetching(s), olderError: null })
    }
    show(stream)
    fillStream(stream, cursor => fetchLogPage({
      orgSlug, projectSlug: project.slug, query: run.query, from: run.from, to: run.to, cursor, force: run.force, signal: run.controller.signal,
    }), show)
      .catch((error: Error) => {
        if (currentRun.current !== run || run.controller.signal.aborted) return
        setResult(r => r.status === 'done' ? { ...r, loadingOlder: false, olderError: error.message } : r)
      })
  }, [orgSlug, project.slug])

  const start = useCallback((state: ExplorerState, quiet = false, force = false) => {
    currentRun.current?.controller.abort()
    const run: Run = { controller: new AbortController(), query: state.query, ...resolveRange(state.range, new Date()), force }
    currentRun.current = run
    if (!quiet) setResult({ status: 'running' })
    if (!quiet && viewer !== null && state.mode !== 'sql' && state.query !== '' && state.query !== projectQuery) {
      recordQuery(browserStorage(), viewer, orgSlug, project.slug, { query: state.query, search: searchOf(state), at: Date.now() })
    }

    if (state.mode === 'sql') {
      runSql({ orgSlug, projectSlug: project.slug, sql: state.sql, from: run.from, to: run.to, signal: run.controller.signal })
        .then(({ table, elapsedMs }) => {
          if (currentRun.current === run) setResult({ status: 'table', table, elapsedMs })
        })
        .catch((error: Error) => {
          if (currentRun.current === run && !run.controller.signal.aborted) setResult({ status: 'error', message: error.message, sql: state.sql })
        })
      return
    }

    if (!quiet) setHistogram({ status: 'running' })

    fetchHistogram({
      orgSlug, projectSlug: project.slug, query: run.query, from: run.from, to: run.to,
      bucketSeconds: bucketSeconds(run.from, run.to), force: run.force, signal: run.controller.signal,
    })
      .then(answer => {
        if (currentRun.current !== run) return
        setHistogram(answer.kind === 'refused' ? { status: 'refused' } : { status: 'done', histogram: answer.histogram, from: run.from, to: run.to })
      })
      .catch((error: Error) => {
        if (currentRun.current === run && !run.controller.signal.aborted) setHistogram({ status: 'error', message: error.message })
      })

    fetchRun({ orgSlug, projectSlug: project.slug, query: run.query, from: run.from, to: run.to, totals: true, force: run.force, signal: run.controller.signal })
      .then(answer => {
        if (currentRun.current !== run) return
        if (answer.kind === 'refused') setResult({ status: 'refused', refusal: answer.refusal })
        else if (answer.kind === 'table') setResult({ status: 'table', table: answer.table, elapsedMs: answer.elapsedMs })
        else fill(run, startStream(answer.page))
      })
      .catch((error: Error) => {
        if (currentRun.current !== run || run.controller.signal.aborted) return
        setResult({ status: 'error', message: error.message })
        if (error instanceof RunError && error.problems.length > 0) setProblems(error.problems)
      })
  }, [viewer, orgSlug, project.slug, projectQuery, fill])

  useEffect(() => {
    if (runsOnOpen(explorer)) start(explorer.current)
    return () => currentRun.current?.controller.abort()
  }, [])

  useEffect(() => {
    if (builderView.status !== 'reading') return
    const query = explorer.current.query
    const controller = new AbortController()
    const unshowable = () => {
      setBuilderView(v => v.status === 'reading' ? { status: 'ready', builder: EMPTY_BUILDER } : v)
      if (latest.current.current.mode !== 'builder') return
      const { explorer: next, replace } = switchMode(latest.current, 'query')
      setExplorer(next)
      replaceUrl(replace)
    }
    validateQuery({ orgSlug, projectSlug: project.slug, query, signal: controller.signal })
      .then(({ chips }) => {
        if (chips) setBuilderView(v => v.status === 'reading' ? { status: 'ready', builder: builderOf(chips) } : v)
        else unshowable()
      })
      .catch(() => {
        if (!controller.signal.aborted) unshowable()
      })
    return () => controller.abort()
  }, [])

  const urlOf = (search: string) => basePath + withColumns(search, shownColumns.current)
  const replaceUrl = (search: string) => router.replace({ url: urlOf(search), preserveState: true, preserveScroll: true })

  const changeColumns = useCallback((next: string[]) => {
    shownColumns.current = next
    setColumns(next)
    router.replace({ url: basePath + withColumns(searchOf(latest.current.current), next), preserveState: true, preserveScroll: true })
  }, [basePath])

  const run = (next: Explorer, history: 'push' | 'replace' = 'push') => {
    const { explorer: ran, push } = runExplorer(next)
    setExplorer(ran)
    if (push) router[history]({ url: urlOf(push), preserveState: true, preserveScroll: true })
    start(ran.current)
  }

  const commit = (next: Explorer) => {
    setLeaving(null)
    setLeavingSql(null)
    if (next.draft.mode !== 'query') return run(next)
    validateQuery({ orgSlug, projectSlug: project.slug, query: next.draft.query })
      .then(({ errors, source }) => {
        const named = source !== project.slug ? projects.find(p => p.slug === source) : undefined
        if (named) return router.get(`/${orgSlug}/projects/${named.slug}/logs${withColumns(searchOf(next.draft), columns)}`)
        setProblems(errors)
        if (errors.length === 0) run(next)
      })
      .catch(() => {
        setProblems([])
        run(next)
      })
  }

  const enterBuilder = (builder: Builder, runIt: boolean) => {
    setLeaving(null)
    setProblems([])
    setBuilderView({ status: 'ready', builder })
    const { explorer: next, replace } = switchMode(latest.current, 'builder')
    if (runIt) {
      commit(typeQuery(next, queryOf(builder, project.slug)))
    } else {
      setExplorer(next)
      replaceUrl(replace)
    }
  }

  const switchTo = (mode: Mode) => {
    if (explorer.current.mode === 'sql') {
      const answer = leaveSql(explorer, sqlSeed, mode)
      if (answer.kind === 'ask') setLeavingSql(answer.mode)
      else exitSql(mode)
      return
    }
    if (mode === 'sql') return openSql()
    if (mode === 'query') {
      const next = fillEmptyQuery(switchMode(explorer, 'query').explorer, projectQuery)
      setExplorer(next)
      replaceUrl(searchOf(next.current))
      setProblems([])
      return
    }
    const query = explorer.draft.query
    validateQuery({ orgSlug, projectSlug: project.slug, query })
      .then(validation => {
        const answer = toBuilder(query, validation)
        if (answer.kind === 'switch') enterBuilder(answer.builder, query !== latest.current.current.query)
        else setLeaving({ stages: answer.stages, problems: answer.problems })
      })
      .catch((error: Error) => toast.error(error.message))
  }

  const openSql = () => {
    const { query, range } = explorer.draft
    fetchReadableSql({ orgSlug, projectSlug: project.slug, query, ...resolveRange(range, new Date()) })
      .then(sql => {
        const { explorer: next, replace } = enterSql(latest.current, sql)
        setExplorer(next)
        replaceUrl(replace)
        setSqlSeed(sql)
        setLeaving(null)
        setProblems([])
        currentRun.current?.controller.abort()
        currentRun.current = null
        setResult({ status: 'waiting' })
      })
      .catch((error: Error) => {
        if (error instanceof RunError && error.problems.length > 0 && explorer.current.mode === 'query') setProblems(error.problems)
        toast.error(`SQL mode needs a Query without mistakes. ${error.message}`)
      })
  }

  const exitSql = (mode: Mode) => {
    setLeavingSql(null)
    setSqlSeed(null)
    const leave = (to: Mode) => {
      const next = fillEmptyQuery(discardSql(latest.current, to).explorer, projectQuery)
      latest.current = next
      setExplorer(next)
      replaceUrl(searchOf(next.current))
      start(next.current)
    }
    if (mode !== 'builder') return leave(mode)

    const query = explorer.current.query
    validateQuery({ orgSlug, projectSlug: project.slug, query })
      .then(validation => {
        const answer = toBuilder(query, validation)
        if (answer.kind === 'switch') {
          setBuilderView({ status: 'ready', builder: answer.builder })
          leave('builder')
        } else {
          leave('query')
          setLeaving({ stages: answer.stages, problems: answer.problems })
        }
      })
      .catch(() => leave('query'))
  }

  const discardQuery = () => {
    const builder = builderView.status === 'ready' ? builderView.builder : EMPTY_BUILDER
    enterBuilder(builder, queryOf(builder, project.slug) !== explorer.current.query)
  }

  const summarizeQuery = (edit: (builder: Builder) => Builder) => {
    const query = explorer.current.query || projectQuery
    validateQuery({ orgSlug, projectSlug: project.slug, query })
      .then(validation => {
        const next = editAsBuilder(validation, project.slug, edit)
        if (next === null) return toast.error('Only a Query the Builder can show can be grouped or charted from here. Add a summarize to the Query instead.')
        setInspected(null)
        commit(typeQuery(latest.current, next))
      })
      .catch((error: Error) => toast.error(error.message))
  }

  const pivot = (chip: Chip) => {
    const query = explorer.current.query || projectQuery
    validateQuery({ orgSlug, projectSlug: project.slug, query })
      .then(({ errors, stages }) => {
        if (errors.length > 0) toast.error('Fix the Query before filtering from its results.')
        else commit(typeQuery(latest.current, pivotQuery(query, stages, chip)))
      })
      .catch((error: Error) => toast.error(error.message))
  }

  const changeBuilder = (builder: Builder, run: boolean) => {
    setBuilderView({ status: 'ready', builder })
    const next = typeQuery(explorer, queryOf(builder, project.slug))
    if (run) commit(next)
    else setExplorer(next)
  }

  const mode = explorer.current.mode
  const sqlMode = mode === 'sql'
  const builder = mode === 'builder' && builderView.status === 'ready' ? builderView.builder : null
  let addToQuery: ((chip: Chip) => void) | null = null
  let editSummarize: ((edit: (builder: Builder) => Builder) => void) | null = null
  let onLevel: ((level: HistogramLevel) => void) | null = null
  if (builder) {
    addToQuery = chip => changeBuilder(addFilter(builder, chip), true)
    editSummarize = edit => {
      setInspected(null)
      changeBuilder(edit(builder), true)
    }
    onLevel = level => {
      const filtered = filterByLevel(builder, level)
      if (filtered) changeBuilder(filtered, true)
    }
  } else if (mode === 'query') {
    addToQuery = pivot
    editSummarize = summarizeQuery
    onLevel = level => {
      if (level !== 'none') pivot({ field: 'level', op: '==', value: level })
    }
  }
  const filterWith = addToQuery
  const onFilter: OnFilter = filterWith && ((kind, field, value) => filterWith({ field, op: kind === 'show' ? '==' : '!=', value }))
  const summarizeWith = editSummarize
  const groupByField = summarizeWith && ((field: string) => summarizeWith(b => groupBy(b, field)))
  const chartNumber = summarizeWith && ((field: string) => summarizeWith(b => chartField(b, field, true)))
  const onSummarize: OnSummarize = summarizeWith && ((kind, field, numeric) =>
    summarizeWith(b => (kind === 'group' ? groupBy(b, field) : chartField(b, field, numeric))))
  const columnControl = { shown: columns, toggle: (field: string) => changeColumns(toggleColumn(columns, field)) }

  const streamLogs = result.status === 'done' ? result.stream.logs : []
  const inspectedAt = inspected ? streamLogs.findIndex(l => l.id === inspected.id) : -1
  const onNewer = inspectedAt > 0 ? () => setInspected(streamLogs[inspectedAt - 1]) : null
  const onOlder = inspectedAt >= 0 && inspectedAt < streamLogs.length - 1 ? () => setInspected(streamLogs[inspectedAt + 1]) : null

  const pickBarRange = (range: TimeRange) => sqlMode ? setExplorer(pickRange(explorer, range)) : commit(pickRange(explorer, range))

  const filterOnFile = filterWith && ((file: string) => filterWith({ field: 'file', op: '==', value: file }))
  const runAnyway = () => start(latest.current.current, false, true)

  const closeInspector = useCallback(() => setInspected(null), [])

  const copyLink = (kind: LinkKind) => {
    const run = currentRun.current
    const ran = run ?? resolveRange(explorer.current.range, new Date())
    copyText(window.location.origin + urlOf(linkSearch(explorer.current, kind, ran)), 'Link')
  }
  const copyLinkNow = useRef(copyLink)
  copyLinkNow.current = copyLink
  useEffect(() => registerPaletteSource('explorer', () => [
    { id: 'explorer/link-shown', group: 'Actions', label: 'Copy link as shown', detail: "with the run's times", run: () => copyLinkNow.current('shown') },
  ]), [])

  useShortcut('run', () => commit(explorer))

  const changeViz = (viz: Viz) => {
    const { explorer: next, replace } = chooseViz(latest.current, viz)
    latest.current = next
    setExplorer(next)
    replaceUrl(replace)
  }
  const colorSlots = useRef<ReadonlyMap<string, number>>(new Map())
  const hiddenSeries = useRef<ReadonlySet<string>>(new Set())
  const ranQuery = explorer.current.query
  const tableChart: TableChart = {
    viz: explorer.current.viz, onViz: changeViz, onZoom: pickBarRange, colors: colorSlots, hidden: hiddenSeries,
    beside: sqlMode ? undefined : shown => (
      <div className="flex items-center gap-2">
        <AddToDashboard projectId={project.id} query={ranQuery} viz={vizOfForm(shown)} />
        <CreateMonitor projectId={project.id} query={ranQuery} range={explorer.current.range} />
      </div>
    ),
  }

  const answered = useRef<LogTable | null>(null)
  if (result.status === 'table') answered.current = result.table
  else if (result.status !== 'running' && result.status !== 'cancelled') answered.current = null
  const answeredChart = useMemo(() => (answered.current ? chartOf(answered.current) : null), [answered.current])
  const timeChart = answeredChart
    ? answeredChart.kind === 'time'
    : result.status === 'running' && binsTime(explorer.current.query)

  const cancel = () => {
    currentRun.current?.controller.abort()
    setResult(r => r.status === 'done' && r.stream.logs.length > 0
      ? { ...r, loadingOlder: false, olderError: 'the search was cancelled.' }
      : { status: 'cancelled' })
    setHistogram(h => h.status === 'running' ? { status: 'cancelled' } : h)
  }

  const loadOlder = useCallback(() => {
    const run = currentRun.current
    if (!run || result.status !== 'done' || result.loadingOlder) return
    if (run.controller.signal.aborted) run.controller = new AbortController()
    fill(run, wantOlder(result.stream))
  }, [fill, result])

  const [seeking, setSeeking] = useState<{ log: Log; run: Run } | null>(null)
  const seekIn = (log: Log) => {
    const started = currentRun.current
    setSeeking(started && { log, run: started })
  }
  const showAround = (log: Log) => {
    const { builder, range } = aroundLog(log)
    setBuilderView({ status: 'ready', builder })
    setProblems([])
    setLeaving(null)
    run(inBuilder(latest.current, queryOf(builder, project.slug), range))
    seekIn(log)
  }
  const runNow = useRef(run)
  runNow.current = run
  const seekInNow = useRef(seekIn)
  seekInNow.current = seekIn
  useEffect(() => {
    if (seeking === null || result.status === 'running') return
    if (currentRun.current !== seeking.run || result.status !== 'done' || result.olderError) return setSeeking(null)
    const next = seekLog(result.stream, seeking.log.id)
    if (next !== 'older') {
      if (next === 'missing') toast.error(aroundMissed(result.stream))
      return setSeeking(null)
    }
    if (result.loadingOlder) return
    const { query, from, to } = seeking.run
    const narrower = narrowAround({ kind: 'absolute', from, to }, result.stream, seeking.log)
    if (!narrower) return loadOlder()
    runNow.current(inBuilder(latest.current, query, narrower), 'replace')
    seekInNow.current(seeking.log)
  }, [seeking, result, loadOlder])

  const openProject = (slug: string) => {
    if (slug === project.slug) return
    const query = builder ? queryOf(builder, slug) : explorer.current.query
    router.get(`/${orgSlug}/projects/${slug}/logs${withColumns(searchOf({ ...explorer.current, query }), columns)}`)
  }

  const seen = useRef<{ from: Log[] | null; logs: Log[] }>({ from: null, logs: [] })
  if (result.status === 'done' && result.stream.logs.length > 0 && result.stream.logs !== seen.current.from) {
    seen.current = { from: result.stream.logs, logs: rememberLogs(seen.current.logs, result.stream.logs) }
  }
  const fields = useMemo(() => fieldInfos(seen.current.logs), [seen.current.logs])
  const valuesOf = useCallback((field: string) => commonValues(seen.current.logs, field), [seen.current.logs])

  const running = result.status === 'running' || (result.status === 'done' && result.loadingOlder)

  const [autoRefresh, setAutoRefresh] = useState<AutoRefresh>(() => readLogsAutoRefresh(browserStorage()))
  const pickAutoRefresh = (value: AutoRefresh) => {
    setAutoRefresh(value)
    saveLogsAutoRefresh(browserStorage(), value)
  }
  let refreshPaused: string | null = null
  if (sqlMode) refreshPaused = 'SQL runs only on Run'
  else if (explorer.current.range.kind === 'absolute') refreshPaused = 'the range is fixed'
  else if (result.status === 'refused') refreshPaused = "the Query wasn't run"
  else if (currentRun.current?.force) refreshPaused = 'the Query was run anyway'
  else if (inspected) refreshPaused = 'a Log is open'
  else if (result.status === 'done' && result.stream.target > PAGE_LOGS) refreshPaused = 'older Logs are loaded'
  else if (result.status === 'cancelled') refreshPaused = 'the run was cancelled'
  const refreshes = refreshPaused === null && seeking === null && !running && (result.status === 'done' || result.status === 'table' || result.status === 'error')
  useAutoRefresh(autoRefresh, refreshes, () => start(latest.current.current, true))

  const showTestLog = () => {
    setBuilderView({ status: 'ready', builder: EMPTY_BUILDER })
    setProblems([])
    run(allLogsNow(latest.current, projectQuery))
  }
  const getStarted = has_logs === false && seen.current.logs.length === 0 ? (
    get_started.kind === 'telemetry' ? (
      <TelemetryGetStarted
        captureSetupPath={get_started.capture_setup_path}
        hasKey={get_started.has_key}
        orgSlug={orgSlug}
        projectSlug={project.slug}
      />
    ) : (
      <GetStarted
        target={{ url: get_started.url, projectId: project.id, key: get_started.key }}
        orgSlug={orgSlug}
        projectSlug={project.slug}
        projectQuery={projectQuery}
        onSent={showTestLog}
      />
    )
  ) : null

  return (
    <DashboardLayout>
      <Head title={`Logs · ${project.name}`} />
      <h1 className="sr-only">Logs</h1>
      <div className="h-[calc(100vh-2rem)] flex flex-col border overflow-hidden bg-card">
        <div className="flex flex-wrap items-center gap-2 border-b px-3 py-2">
          <TimeRangePicker range={explorer.draft.range} onChange={pickBarRange} retentionDays={project.log_retention_days} />
          <ModeSwitch modes={modes} mode={mode} onSwitch={switchTo} />
          <div className="hidden h-5 w-px bg-border sm:block" />
          {mode === 'builder' ? (
            <BuilderBar view={builderView} />
          ) : (
            <span className="flex-1 text-[11px] text-muted-foreground"><span className="hidden sm:inline">Ctrl+Enter runs the {sqlMode ? 'SQL' : 'Query'}.</span></span>
          )}
          <CopyLink onCopy={copyLink} />
          <AutoRefreshPicker value={autoRefresh} onChange={pickAutoRefresh} paused={refreshPaused} />
          {running ? (
            <Button variant="outline" onClick={cancel}><Square className="h-3.5 w-3.5" /> Cancel</Button>
          ) : (
            <Button variant="outline" onClick={() => commit(explorer)}><Play className="h-3.5 w-3.5" /> Run</Button>
          )}
        </div>

        {builder && (
          <div className="border-b">
            <BuilderPanel
              builder={builder}
              project={project}
              projects={projects}
              onProject={openProject}
              fields={fields}
              valuesOf={valuesOf}
              onChange={b => changeBuilder(b, true)}
            />
          </div>
        )}

        {mode === 'query' && (
          <QueryBox
            projectSlug={project.slug}
            text={explorer.draft.query}
            onChange={text => {
              setExplorer(typeQuery(explorer, text))
              setLeaving(null)
            }}
            onRun={() => commit(explorer)}
            problems={problems}
            completions={{ fields, valuesOf, source: projectQuery }}
            leaving={leaving}
            onDiscard={discardQuery}
            onStay={() => setLeaving(null)}
          />
        )}

        {sqlMode && (
          <SqlBox
            text={explorer.draft.sql}
            onChange={text => {
              setExplorer(typeSql(explorer, text))
              setLeavingSql(null)
            }}
            onRun={() => commit(explorer)}
            leaving={leavingSql !== null}
            onDiscard={() => leavingSql && exitSql(leavingSql)}
            onStay={() => setLeavingSql(null)}
          />
        )}

        {!sqlMode && !timeChart && (
          <HistogramStrip view={histogram} onZoom={range => commit(pickRange(explorer, range))} onLevel={onLevel} />
        )}

        <div className="relative flex-1 min-h-0">
          <TagMenuProvider onFilter={onFilter} onSummarize={onSummarize} columns={columnControl}>
            <ResultArea
              result={result}
              getStarted={getStarted}
              sql={sqlMode}
              chart={tableChart}
              refused={{ onRange: pickBarRange, onFile: filterOnFile, onRunAnyway: runAnyway }}
              onLoadOlder={loadOlder}
              selectedId={inspected?.id ?? null}
              onSelect={setInspected}
              columns={columns}
              onColumns={changeColumns}
            />
            {inspected && (
              <LogInspector
                key={inspected.id}
                log={inspected}
                orgSlug={orgSlug}
                projectSlug={project.slug}
                actions={{
                  filter: addToQuery, groupBy: groupByField, chart: chartNumber, around: sqlMode ? null : showAround, columns: columnControl,
                }}
                onNewer={onNewer}
                onOlder={onOlder}
                onClose={closeInspector}
              />
            )}
          </TagMenuProvider>
        </div>
      </div>
    </DashboardLayout>
  )
}

function ResultArea({ result, getStarted, sql, chart, refused, onLoadOlder, selectedId, onSelect, columns, onColumns }: {
  result: Result; getStarted: React.ReactNode; sql: boolean; chart: TableChart; refused: Omit<RefusalNoticeProps, 'refusal'>
  onLoadOlder: () => void; selectedId: string | null; onSelect: (log: Log) => void; columns: string[]; onColumns: (columns: string[]) => void
}) {
  switch (result.status) {
    case 'waiting':
      return <Notice>Press Run to run the SQL.</Notice>
    case 'running':
      return <StreamSkeleton label={sql ? 'Running the SQL…' : 'Running the Query…'} />
    case 'cancelled':
      return <Notice>{sql ? 'SQL cancelled. Run it again.' : 'Query cancelled. Run it again to see Logs.'}</Notice>
    case 'error':
      return <ErrorNotice message={result.message} sql={result.sql} />
    case 'refused':
      return <RefusalNotice refusal={result.refusal} {...refused} />
    case 'table':
      return <LogTableView table={result.table} elapsedMs={result.elapsedMs} chart={chart} />
    case 'done':
      if (result.stream.logs.length === 0) {
        if (result.loadingOlder) return <Notice>Searching… no matching Logs yet.</Notice>
        return getStarted ?? <Notice>No Logs match. Widen the time range or change the Query.</Notice>
      }
      return (
        <LogStream
          logs={result.stream.logs}
          end={streamEnd(result.stream)}
          loadingOlder={result.loadingOlder}
          olderError={result.olderError}
          onLoadOlder={onLoadOlder}
          selectedId={selectedId}
          onSelect={onSelect}
          columns={columns}
          onColumns={onColumns}
        />
      )
  }
}

function Notice({ children }: { children: React.ReactNode }) {
  return <div className="p-10 text-center text-sm text-muted-foreground">{children}</div>
}

function ErrorNotice({ message, sql }: { message: string; sql?: string }) {
  return (
    <div role="alert" className="p-10 text-sm text-destructive">
      <div className="mx-auto w-fit max-w-full space-y-5">
        {errorParts(message, sql).map((part, i) => part.kind === 'pointer'
          ? <PointerLines key={i} text={part.text} />
          : <p key={i} className="whitespace-pre-wrap break-words">{part.text}</p>)}
      </div>
    </div>
  )
}

function PointerLines({ text }: { text: string }) {
  const scrollToCaret = useCallback((pre: HTMLPreElement | null) => {
    const node = pre?.firstChild
    if (!pre || !node || pre.scrollWidth <= pre.clientWidth) return
    const caret = document.createRange()
    caret.setStart(node, text.length - 1)
    caret.setEnd(node, text.length)
    const left = caret.getBoundingClientRect().left - pre.getBoundingClientRect().left + pre.scrollLeft
    pre.scrollLeft = left - pre.clientWidth / 2
  }, [text])
  return <pre ref={scrollToCaret} className="overflow-x-auto font-mono">{text}</pre>
}
