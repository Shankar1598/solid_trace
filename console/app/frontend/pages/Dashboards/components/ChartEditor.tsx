import { useEffect, useMemo, useRef, useState } from 'react'
import { QueryEditor } from '@/components/QueryEditor'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Segmented } from '@/components/ui/segmented'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import {
  DASHBOARD_VIZES, THRESHOLD_VIZES, drawnThresholds, newChartQuery, notItsFilters, savedThresholds, sqlFilterHelp, thresholdRows, titleOfQuery,
  unknownFilterProblems, withSource,
  type ChartOptions, type DashboardChart, type DashboardFilter, type DashboardSection, type DashboardViz, type FilterValues,
  type SavedThreshold, type ThresholdRow,
} from '@/lib/dashboards/dashboard'
import { fetchChartPreview } from '@/lib/dashboards/api'
import { RunError, fetchReadableSql, validateQuery, type QueryProblem } from '@/lib/logs/api'
import { sqlErrorMarks } from '@/lib/logs/errorParts'
import { SQL_PLACEHOLDER } from '@/lib/logs/sqlMode'
import { EMPTY_BUILDER, builderOf, queryOf, type Builder } from '@/lib/logs/builder'
import { fieldInfos } from '@/lib/logs/columns'
import { BuilderPanel, type ProjectOption } from '../../Logs/components/BuilderPanel'
import { ChartBody, type ChartRun } from './ChartBody'
import { saveItem } from './saveItem'
import { SectionSelect } from './SectionSelect'
import { ThresholdsField } from './ThresholdsField'

const VIZ_LABELS: Record<DashboardViz, string> = { line: 'Line', area: 'Area', bar: 'Bar', stat: 'Stat', table: 'Table' }
const NO_FIELDS = fieldInfos([])
const noValues = () => []
const PREVIEW_DELAY_MS = 500

type Mode = 'builder' | 'query' | 'sql'
const MODE_LABELS: Record<Mode, string> = { builder: 'Builder', query: 'Query', sql: 'SQL' }
const SQL_TITLE = 'SQL chart'

export function ChartEditor({
  chart, sectionId = null, projects, sections, orgSlug, dashboardId, filters, ran, values, search, sqlQueriesEnabled, onClose,
}: {
  chart: DashboardChart | null
  sectionId?: number | null
  projects: ProjectOption[]
  sections: DashboardSection[]
  orgSlug: string
  dashboardId: number
  filters: DashboardFilter[]
  ran: { from: Date; to: Date }
  values: FilterValues
  search: string
  sqlQueriesEnabled: boolean
  onClose: () => void
}) {
  const [projectId, setProjectId] = useState(chart?.project_id ?? projects[0]?.id)
  const project = projects.find(p => p.id === projectId) ?? projects[0]
  const openedInSql = chart?.language === 'sql'
  const [query, setQuery] = useState(() => (openedInSql ? null : chart?.query) ?? newChartQuery(project?.slug ?? ''))
  const [sql, setSql] = useState(openedInSql ? chart.query : '')
  const [mode, setMode] = useState<Mode>(openedInSql ? 'sql' : 'builder')
  const sqlMode = mode === 'sql'
  const sqlReadOnly = sqlMode && !sqlQueriesEnabled
  const modes: Mode[] = sqlQueriesEnabled ? ['builder', 'query', 'sql'] : ['builder', 'query']
  const [sqlChecked, setSqlChecked] = useState<{ sql: string; names: string[] } | null>(null)
  const known = new Set(filters.map(f => f.name))
  const sqlUnknown = sqlChecked && sqlChecked.sql === sql ? sqlChecked.names.filter(name => !known.has(name)) : []
  const [builder, setBuilder] = useState<Builder | null>(null)
  const [title, setTitle] = useState(chart?.title ?? '')
  const [section, setSection] = useState<number | null>(chart ? chart.section_id : sectionId)
  const [viz, setViz] = useState<DashboardViz>(chart?.viz ?? 'line')
  const [options, setOptions] = useState<ChartOptions>(chart?.options ?? {})
  const [thresholds, setThresholds] = useState<ThresholdRow[]>(() => thresholdRows(chart?.options.thresholds))
  const takesThresholds = THRESHOLD_VIZES.includes(viz)
  const previewOptions = useMemo(() => ({ ...options, thresholds: drawnThresholds(thresholds) }), [options, thresholds])
  const [problems, setProblems] = useState<QueryProblem[]>([])
  const [namesUnknown, setNamesUnknown] = useState(false)
  const [preview, setPreview] = useState<ChartRun>({ status: 'running' })
  const [notice, setNotice] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [again, setAgain] = useState(0)
  const [errors, setErrors] = useState<Record<string, string>>({})

  useEffect(() => {
    if (!project) return
    const controller = new AbortController()
    validateQuery({ orgSlug, projectSlug: project.slug, query, signal: controller.signal })
      .then(({ chips }) => {
        if (chips) setBuilder(builderOf(chips))
        else setMode(m => (m === 'sql' ? m : 'query'))
      })
      .catch(() => { if (!controller.signal.aborted) setMode(m => (m === 'sql' ? m : 'query')) })
    return () => controller.abort()
  }, [])

  const check = async (signal?: AbortSignal) => {
    const { errors, parameters } = await validateQuery({ orgSlug, projectSlug: project.slug, query, signal })
    const unknown = unknownFilterProblems(query, parameters, filters)
    setProblems([...errors, ...unknown])
    setNamesUnknown(unknown.length > 0)
    return [...errors, ...unknown]
  }

  const previewRun = useRef<AbortController | null>(null)
  useEffect(() => {
    if (!project) return
    const controller = new AbortController()
    previewRun.current?.abort()
    previewRun.current = controller
    setPreview({ status: 'running' })
    const timer = setTimeout(async () => {
      try {
        if (sqlMode) {
          setSqlChecked(null)
          const answer = await fetchChartPreview({
            orgSlug, dashboardId, projectId: project.id, query: sql, language: 'sql', from: ran.from, to: ran.to, parameters: values, signal: controller.signal,
          })
          setSqlChecked({ sql, names: answer.parameters ?? [] })
          setPreview({ status: 'done', table: answer.table, elapsedMs: answer.elapsedMs })
          return
        }
        const errors = await check(controller.signal)
        if (errors.length > 0) {
          const p = errors[0]
          setPreview({ status: 'error', message: `Line ${p.line}, column ${p.column}: ${p.message}` })
          return
        }
        const answer = await fetchChartPreview({
          orgSlug, dashboardId, projectId: project.id, query, from: ran.from, to: ran.to, parameters: values, signal: controller.signal,
        })
        setPreview({ status: 'done', table: answer.table, elapsedMs: answer.elapsedMs })
      } catch (error) {
        if (controller.signal.aborted) return
        setPreview({ status: 'error', message: error instanceof RunError ? error.message : 'The preview failed. Try again.' })
      }
    }, PREVIEW_DELAY_MS)
    return () => {
      clearTimeout(timer)
      controller.abort()
    }
  }, [sqlMode ? sql : query, sqlMode, project?.slug, ran, again])

  const pickProject = (id: number) => {
    const next = projects.find(p => p.id === id)
    if (!next) return
    setProjectId(id)
    setQuery(builder && mode === 'builder' ? queryOf(builder, next.slug) : withSource(query, next.slug))
  }

  const changeBuilder = (next: Builder) => {
    setBuilder(next)
    setQuery(queryOf(next, project.slug))
  }

  const switchMode = (next: Mode) => {
    setNotice(null)
    if (next === 'sql') return openSql()
    if (next === 'query') {
      setMode('query')
      return
    }
    validateQuery({ orgSlug, projectSlug: project.slug, query })
      .then(({ chips }) => {
        if (!chips) {
          setNotice("The Builder can't show this Query. Keep editing it here.")
          return
        }
        setBuilder(builderOf(chips))
        setMode('builder')
      })
      .catch(error => setNotice(error.message))
  }

  const openSql = () => {
    setMode('sql')
    if (sql.trim() !== '') return
    fetchReadableSql({ orgSlug, projectSlug: project.slug, query, from: ran.from, to: ran.to })
      .then(readable => setSql(s => (s.trim() === '' ? readable : s)))
      .catch(() => setNotice('The Query has mistakes, so it could not be written as SQL. Write the SQL here.'))
  }

  const save = async () => {
    setSaving(true)
    setErrors({})
    if (sqlMode) return send()
    try {
      const mistakes = await check()
      if (mistakes.length > 0) {
        setSaving(false)
        setMode('query')
        return
      }
    } catch (error) {
      setErrors({ query: error instanceof Error ? error.message : 'The Query could not be checked.' })
      setSaving(false)
      return
    }
    send()
  }

  const send = () => {
    const saved: Record<string, string | number | boolean | SavedThreshold[]> = { stacked: options.stacked !== false }
    if (options.unit) saved.unit = options.unit
    if (options.decimals !== undefined && !Number.isNaN(options.decimals)) saved.decimals = options.decimals
    if (takesThresholds &&thresholds.length > 0) saved.thresholds = savedThresholds(thresholds)
    const text = sqlMode
      ? { language: 'sql', query: sql, title: title.trim() || SQL_TITLE }
      : { language: 'query', query, title: title.trim() || titleOfQuery(query) }
    const data = { chart: { project_id: project.id, section_id: section ?? '', ...text, viz, options: saved } }
    saveItem({
      orgSlug, dashboardId, id: chart?.id ?? null, search, data, onSuccess: onClose, onError: setErrors, onFinish: () => setSaving(false),
    })
  }

  const projectItems = useMemo(() => projects.map(p => ({ value: String(p.id), label: p.name })), [projects])
  if (!project) {
    return (
      <Dialog open onOpenChange={open => !open && onClose()}>
        <DialogContent>
          <DialogTitle>Add a chart</DialogTitle>
          <p className="text-sm text-muted-foreground">Charts read a Project's Logs. Create a Project first.</p>
        </DialogContent>
      </Dialog>
    )
  }

  return (
    <Dialog open onOpenChange={open => !open && onClose()}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>{chart ? 'Edit chart' : 'Add a chart'}</DialogTitle>
        </DialogHeader>

        <div className={sections.length > 0 ? 'grid gap-3 sm:grid-cols-[1fr_auto_auto]' : 'grid gap-3 sm:grid-cols-[1fr_auto]'}>
          <div className="space-y-1">
            <Label htmlFor="chart-title">Title</Label>
            <Input id="chart-title" value={title} placeholder={sqlMode ? SQL_TITLE : titleOfQuery(query)} onChange={e => setTitle(e.target.value)} />
            {errors.title && <p className="text-xs text-destructive">Title {errors.title}</p>}
          </div>
          <div className="space-y-1">
            <Label>Project</Label>
            <Select value={String(project.id)} onValueChange={value => value && pickProject(Number(value))} items={projectItems}>
              <SelectTrigger aria-label="Project" className="min-w-44">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {projectItems.map(p => <SelectItem key={p.value} value={p.value}>{p.label}</SelectItem>)}
              </SelectContent>
            </Select>
            {errors.project && <p className="text-xs text-destructive">Project {errors.project}</p>}
          </div>
          {sections.length > 0 && <SectionSelect sections={sections} value={section} error={errors.section} onChange={setSection} />}
        </div>

        <div className="space-y-2">
          {modes.includes(mode) && (
            <Segmented
              label="Edit the Query in"
              size="sm"
              value={mode}
              options={modes.map(m => ({ value: m, label: MODE_LABELS[m] }))}
              onChange={switchMode}
            />
          )}
          {notice && <p className="text-xs text-warning">{notice}</p>}
          {sqlMode ? (
            <div data-chart-sql>
              <QueryEditor
                value={sql}
                onChange={setSql}
                onRun={() => setAgain(n => n + 1)}
                language="sql"
                label="SQL"
                placeholder={SQL_PLACEHOLDER}
                marks={preview.status === 'error' ? sqlErrorMarks(preview.message, sql) : []}
                maxLines={12}
                readOnly={sqlReadOnly}
                autoFocus
              />
              {sqlReadOnly ? (
                <p className="mt-0.5 text-[11px] text-warning" data-chart-sql-off>SQL queries are off on this install, so the SQL can't be changed.</p>
              ) : (
                <div className="mt-0.5 space-y-0.5 text-[11px] text-muted-foreground" data-chart-sql-help>
                  <p>
                    ClickHouse SQL over the Project's <code>logs</code>, <code>events</code> and <code>spans</code>. Each run sets the Dashboard's
                    range, so the SQL needs no time condition. A time column first draws a time series; a table with no time column draws bars.
                  </p>
                  <p>
                    Name a filter as a query parameter, and write its All case, as a select{' '}
                    <code className="break-all">{sqlFilterHelp(filters).select}</code> or a search box{' '}
                    <code className="break-all">{sqlFilterHelp(filters).search}</code>. Types: Array(String), String, Nullable(String).
                  </p>
                </div>
              )}
              {sqlUnknown.length > 0 && (
                <p className="mt-0.5 text-[11px] text-destructive" data-chart-sql-unknown>
                  {notItsFilters(sqlUnknown, '')} ({filters.map(f => f.name).join(', ') || 'it has none'}).
                </p>
              )}
            </div>
          ) : mode === 'builder' ? (
            <div className="border">
              {builder ? (
                <BuilderPanel
                  builder={builder}
                  project={project}
                  projects={projects}
                  onProject={slug => {
                    const next = projects.find(p => p.slug === slug)
                    if (next) pickProject(next.id)
                  }}
                  fields={NO_FIELDS}
                  valuesOf={noValues}
                  filters={filters}
                  onChange={changeBuilder}
                />
              ) : (
                <div className="p-3 text-xs text-muted-foreground">Reading the Query…</div>
              )}
            </div>
          ) : (
            <div>
              <QueryEditor
                value={query}
                onChange={setQuery}
                onRun={() => setAgain(n => n + 1)}
                language="query"
                label="Query"
                problems={problems}
                completions={{ fields: NO_FIELDS, valuesOf: noValues, source: queryOf(EMPTY_BUILDER, project.slug) }}
                maxLines={10}
                autoFocus
              />
              {problems.map((p, i) => (
                <div key={i} className="mt-0.5 font-mono text-[11px] text-destructive">Line {p.line}, column {p.column}: {p.message}</div>
              ))}
            </div>
          )}
          {errors.query && <p className="text-xs text-destructive">Query {errors.query}</p>}
        </div>

        <div className="flex flex-wrap items-end gap-4">
          <div className="space-y-1">
            <Label>Viz</Label>
            <Segmented label="Viz" value={viz} options={DASHBOARD_VIZES.map(v => ({ value: v, label: VIZ_LABELS[v] }))} onChange={setViz} />
          </div>
          <label className="flex items-center gap-2 text-xs">
            <Checkbox
              checked={options.stacked !== false}
              onCheckedChange={checked => setOptions(o => ({ ...o, stacked: checked === true ? undefined : false }))}
            />
            Stack where values add up
          </label>
          <div className="space-y-1">
            <Label htmlFor="chart-unit">Unit</Label>
            <Input id="chart-unit" className="h-7 w-24" value={options.unit ?? ''} placeholder="ms" maxLength={16}
              onChange={e => setOptions(o => ({ ...o, unit: e.target.value || undefined }))} />
          </div>
          <div className="space-y-1">
            <Label htmlFor="chart-decimals">Decimals</Label>
            <Input id="chart-decimals" className="h-7 w-20" type="number" min={0} max={6} value={options.decimals ?? ''} placeholder="auto"
              onChange={e => setOptions(o => ({ ...o, decimals: e.target.value === '' ? undefined : Number(e.target.value) }))} />
          </div>
          {errors.options && <p className="text-xs text-destructive">Options {errors.options}</p>}
        </div>

        {takesThresholds &&<ThresholdsField rows={thresholds} onChange={setThresholds} />}

        <div className="h-72 overflow-auto border" data-chart-preview>
          <ChartBody run={preview} viz={viz} options={previewOptions} sql={sqlMode} />
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button onClick={save} disabled={saving || (sqlMode ? sqlChecked?.sql !== sql || sqlUnknown.length > 0 : namesUnknown)}>{chart ? 'Save chart' : 'Add chart'}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
