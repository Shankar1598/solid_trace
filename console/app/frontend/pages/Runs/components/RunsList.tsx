import type { ReactNode } from 'react'
import { Link } from '@inertiajs/react'
import { format } from 'date-fns'
import { GitPullRequest, UserRound, Workflow } from 'lucide-react'
import { DispatcherAlert } from '@/components/DispatcherAlert'
import { StateLabel, railClass } from '@/components/StateSignal'
import { TimeRangePicker } from '@/components/TimeRangePicker'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { agoText } from '@/lib/agentSessions'
import {
  isEnvironment,
  RUN_KINDS,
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
import type { TimeRange } from '@/lib/timeRange'
import { cn } from '@/lib/utils'
import { FilterSelect } from './FilterSelect'

export function RunsList({ projectFilter, range, filters, states, dispatcher, rows, more, projects, path, visit }: {
  projectFilter: ReactNode
  range: TimeRange
  filters: RunFilters
  states: RunState[]
  dispatcher: DispatcherNotice
  rows: RunRow[]
  more: boolean
  projects: { name: string; slug: string }[]
  path: string
  visit: (range: TimeRange, filters: RunFilters) => void
}) {
  const projectNames = Object.fromEntries(projects.map(p => [p.slug, p.name]))
  const waiting = filters.state === WAITING_ON_PERSON

  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <div className="flex flex-wrap items-center border">
          {projectFilter}
          <FilterSelect
            label="State"
            all="All states"
            value={filters.state}
            options={states.map(s => ({ value: s, label: stateText(s) }))}
            onChange={value => visit(range, { ...filters, state: value as RunState | null })}
          />
        </div>
        <Button
          variant={waiting ? 'default' : 'outline'}
          aria-pressed={waiting}
          onClick={() => visit(range, waitingOnPersonFilters(filters))}
        >
          <UserRound aria-hidden />
          Waiting on a person
        </Button>
        <TimeRangePicker range={range} onChange={next => visit(next, filters)} />
      </div>

      {dispatcher.state !== 'ok' ? (
        <DispatcherAlert notice={dispatcher} />
      ) : rows.length === 0 ? (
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
        <RunsTable rows={rows} more={more} projectNames={projectNames} path={path} />
      )}
    </>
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
