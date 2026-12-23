import { Link, router, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import { GitPullRequest, UserRound, Workflow } from 'lucide-react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { StateLabel, railClass } from '@/components/StateSignal'
import { TimeRangePicker } from '@/components/TimeRangePicker'
import { Badge } from '@/components/ui/badge'
import { Button, buttonVariants } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Segmented, type SegmentedOption } from '@/components/ui/segmented'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { agoText } from '@/lib/agentSessions'
import { rangeOfAnswer, type AnsweredRange } from '@/lib/performance'
import {
  isEnvironment,
  RUN_KINDS,
  runsSearch,
  startedText,
  stateText,
  stateTone,
  waitingOnPersonFilters,
  WAITING_ON_PERSON,
  type DispatcherNotice,
  type RunFilters,
  type RunRow,
  type RunState,
} from '@/lib/runs'
import type { RunsViewName } from '@/lib/runsBoard'
import type { TimeRange } from '@/lib/timeRange'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'
import { DispatcherAlert } from './components/DispatcherAlert'
import { RunsBoard } from './components/RunsBoard'

type RunsProps =
  | { on: false; settings_path: string }
  | {
      on: true
      settings_path: string
      view: RunsViewName
      range: AnsweredRange
      filters: RunFilters
      dispatcher: DispatcherNotice
      rows: RunRow[]
      more: boolean
      projects: { name: string; slug: string }[]
      states: RunState[]
    }

const ALL = '__all'

const DESCRIPTION: Record<RunsViewName, string> = {
  board: 'The Active Runs of the factory in this Organization, by stage.',
  list: 'Each Run of the factory in this Organization. Active Runs come first.',
}

const VIEWS: SegmentedOption<RunsViewName>[] = [{ value: 'board', label: 'Board' }, { value: 'list', label: 'List' }]

export default function RunsIndex({ runs: view }: { runs: RunsProps }) {
  return (
    <DashboardLayout>
      {view.on ? <Runs view={view} /> : (
        <>
          <PageHeader title="Runs" description={DESCRIPTION.list} />
          <Off settingsPath={view.settings_path} />
        </>
      )}
    </DashboardLayout>
  )
}

function Off({ settingsPath }: { settingsPath: string }) {
  return (
    <Card className="border-dashed" data-notice="runs-off">
      <CardContent className="flex flex-col items-center justify-center py-12 text-center">
        <Workflow className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
        <h2 className="text-lg font-medium">No Agent Project</h2>
        <p className="mb-4 max-w-md text-sm text-muted-foreground">
          The factory records each Run in the Agent Project. An Admin makes it when they turn on Agent sessions in Settings → Agent sessions.
        </p>
        <Link href={settingsPath} className={buttonVariants({ variant: 'outline' })}>Open the settings</Link>
      </CardContent>
    </Card>
  )
}

function Runs({ view }: { view: Extract<RunsProps, { on: true }> }) {
  const { current_org } = usePage<SharedProps>().props
  const range = rangeOfAnswer(view.range)
  const path = `/${current_org?.slug ?? ''}/runs`
  const visit = (nextRange: TimeRange, filters: RunFilters, nextView = view.view) =>
    router.visit(`${path}${runsSearch(nextRange, filters, nextView)}`)
  const filter = (change: Partial<RunFilters>) => visit(range, { ...view.filters, ...change })
  const projectNames = Object.fromEntries(view.projects.map(p => [p.slug, p.name]))
  const waiting = view.filters.state === WAITING_ON_PERSON
  const list = view.view === 'list'

  return (
    <>
      <PageHeader
        title="Runs"
        description={DESCRIPTION[view.view]}
        actions={<Segmented label="View" value={view.view} options={VIEWS} onChange={next => visit(range, view.filters, next)} />}
      />
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex flex-wrap items-center border">
            <FilterSelect
              label="Project"
              all="All Projects"
              value={view.filters.project}
              options={view.projects.map(p => ({ value: p.slug, label: p.name }))}
              onChange={value => filter({ project: value })}
              last={!list}
            />
            {list && (
              <FilterSelect
                label="State"
                all="All states"
                value={view.filters.state}
                options={view.states.map(s => ({ value: s, label: stateText(s) }))}
                onChange={value => filter({ state: value as RunState | null })}
                last
              />
            )}
          </div>
          {list && (
            <>
              <Button
                variant={waiting ? 'default' : 'outline'}
                aria-pressed={waiting}
                onClick={() => visit(range, waitingOnPersonFilters(view.filters))}
              >
                <UserRound aria-hidden />
                Waiting on a person
              </Button>
              <TimeRangePicker range={range} onChange={next => visit(next, view.filters)} />
            </>
          )}
        </div>

        {!list ? (
          <RunsBoard rows={view.rows} more={view.more} dispatcher={view.dispatcher} path={path} />
        ) : view.dispatcher.state !== 'ok' ? (
          <DispatcherAlert notice={view.dispatcher} />
        ) : view.rows.length === 0 ? (
          <Card className="border-dashed" data-notice="no-runs">
            <CardContent className="flex flex-col items-center justify-center py-12 text-center">
              <Workflow className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
              <h2 className="text-lg font-medium">No Runs in this range</h2>
              <p className="max-w-md text-sm text-muted-foreground">
                Change the range or the filters. A Run starts from a trigger in a Project's Factory settings, or from the CLI.
              </p>
            </CardContent>
          </Card>
        ) : (
          <RunsTable rows={view.rows} more={view.more} projectNames={projectNames} path={path} />
        )}
      </div>
    </>
  )
}

function FilterSelect({ label, all, value, options, onChange, last }: {
  label: string
  all: string
  value: string | null
  options: { value: string; label: string }[]
  onChange: (value: string | null) => void
  last?: boolean
}) {
  const listed = value !== null && !options.some(o => o.value === value) ? [...options, { value, label: value }] : options
  const items: Record<string, string> = Object.fromEntries([[ALL, all], ...listed.map(o => [o.value, o.label])])
  return (
    <Select value={value ?? ALL} items={items} onValueChange={next => next && onChange(next === ALL ? null : next)}>
      <SelectTrigger aria-label={label} className={last ? 'border-0' : 'border-0 border-r'}><SelectValue /></SelectTrigger>
      <SelectContent>
        {Object.entries(items).map(([v, text]) => <SelectItem key={v} value={v}>{text}</SelectItem>)}
      </SelectContent>
    </Select>
  )
}

function RunsTable({ rows, more, projectNames, path }: { rows: RunRow[]; more: boolean; projectNames: Record<string, string>; path: string }) {
  const now = new Date()
  const groups = [
    { name: 'active', title: 'Active', rows: rows.filter(row => row.active) },
    { name: 'other', title: 'Other Runs', rows: rows.filter(row => !row.active) },
  ].filter(group => group.rows.length > 0)
  return (
    <div className="space-y-2">
      <div className="overflow-x-auto border">
        <Table aria-label="Runs" className="table-fixed max-sm:block">
          <colgroup>
            <col className="w-52 max-sm:w-0" />
            <col />
            <col className="w-36 max-lg:w-0" />
            <col className="w-36 max-sm:w-0" />
          </colgroup>
          <TableHeader className="max-sm:hidden">
            <TableRow>
              <TableHead className="pl-5">State</TableHead>
              <TableHead>Run</TableHead>
              <TableHead className="max-lg:hidden">PR</TableHead>
              <TableHead className="pr-4 text-right">Last event</TableHead>
            </TableRow>
          </TableHeader>
          {groups.map(group => (
            <TableBody key={group.name} data-group={group.name} className="border-b last:border-0 max-sm:block">
              {groups.length > 1 && (
                <TableRow className="border-0 bg-muted/40 hover:bg-muted/40 max-sm:block">
                  <th scope="rowgroup" colSpan={4} className="px-4 py-2 text-left text-sm font-semibold max-sm:block">
                    <span className="mr-2">{group.title}</span>
                    <Badge variant="count">{group.rows.length}</Badge>
                  </th>
                </TableRow>
              )}
              {group.rows.map(row => <RunRowView key={row.id} row={row} path={path} project={row.project ? (projectNames[row.project] ?? row.project) : 'No Project'} now={now} />)}
            </TableBody>
          ))}
        </Table>
      </div>
      {more && (
        <p className="text-xs text-muted-foreground">
          The first {rows.length.toLocaleString()} Runs, Active Runs first. Narrow the range or the filters to see the others.
        </p>
      )}
    </div>
  )
}

function RunRowView({ row, path, project, now }: { row: RunRow; path: string; project: string; now: Date }) {
  const tone = stateTone(row.state)
  const repository = `${row.repository}${row.folder ? `/${row.folder}` : ''}`
  return (
    <TableRow data-run={row.id} data-active={row.active || undefined} className={cn('max-sm:block sm:[&>td]:py-3', railClass(tone))}>
      <TableCell className="pl-5 align-top whitespace-normal max-sm:block max-sm:pt-3 max-sm:pb-1">
        <StateLabel tone={tone} live={row.state === 'running'}>{stateText(row.state)}</StateLabel>
        {row.reason && <div className="mt-1 pl-4 text-xs break-words text-muted-foreground">{row.reason}</div>}
      </TableCell>
      <TableCell className="align-top whitespace-normal max-sm:block max-sm:py-1 max-sm:pl-9">
        <Link href={`${path}/${row.id}`} className="block leading-snug font-medium underline-offset-2 hover:underline">
          {row.title || <span className="font-normal text-muted-foreground">No title</span>}
        </Link>
        <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
          <span>{project}</span>
          <span className="break-all text-muted-foreground/80" title={repository}>{repository.split('/').slice(1).join('/') || repository}</span>
          <span>{startedText(row)}</span>
          {row.closed && <span className="border px-1">Closed</span>}
        </div>
        {isEnvironment(row) && (
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5" data-run-kind={RUN_KINDS.environment}>
            <Badge variant="info">Dev environment</Badge>
            {row.machine_kind && <span className="font-mono text-xs text-muted-foreground">{row.machine_kind}</span>}
          </div>
        )}
        {row.pr.url && <div className="mt-1.5 lg:hidden"><Pr pr={row.pr} /></div>}
      </TableCell>
      <TableCell className="align-top max-lg:hidden"><Pr pr={row.pr} /></TableCell>
      <TableCell className="pr-4 text-right align-top text-xs whitespace-nowrap max-sm:block max-sm:pt-0 max-sm:pb-3 max-sm:pl-9 max-sm:text-left">
        <time dateTime={row.time} title={row.time_estimated ? 'The exact time is not recorded' : format(new Date(row.time), 'MMM d, HH:mm:ss')} className="text-muted-foreground tabular-nums">
          {row.time_estimated && 'about '}{agoText(row.time, now)}
        </time>
      </TableCell>
    </TableRow>
  )
}

function Pr({ pr }: { pr: RunRow['pr'] }) {
  if (!pr.url) return null
  const outcome = pr.outcome || 'open'
  const tone = outcome === 'merged' ? 'text-success' : outcome === 'open' ? 'text-info' : 'text-muted-foreground'
  return (
    <a href={pr.url} target="_blank" rel="noreferrer" className="inline-flex items-center gap-1.5 text-xs underline-offset-2 hover:underline" title={pr.url}>
      <GitPullRequest className={cn('size-3.5', tone)} aria-hidden />
      <span>PR {outcome}</span>
    </a>
  )
}
