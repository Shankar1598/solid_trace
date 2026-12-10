import { Link, router, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import { useEffect, useState } from 'react'
import { AlertTriangle, ArrowDown, ArrowUp, ArrowUpDown, Bot, ClipboardCheck, User } from 'lucide-react'
import { AgentSessionSearch } from '@/components/AgentSessionSearch'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { StateDot } from '@/components/StateSignal'
import { TimeRangePicker } from '@/components/TimeRangePicker'
import { TurnOnAgentSessions } from '@/components/TurnOnAgentSessions'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import {
  agentSessionsSearch,
  agoText,
  costText,
  modelText,
  nextOrder,
  orderOf,
  orderText,
  searchAcrossHref,
  titleOf,
  tokensText,
  totalTokens,
  whoText,
  type SearchAcross,
  type AgentSessionFilters,
  type AgentSessionOrder,
  type AgentSessionRow,
  type AgentSort,
  type AgentSessionTotals,
  type RunFilter,
} from '@/lib/agentSessions'
import { QUIET_AFTER_MS } from '@/lib/fleet'
import { rangeOfAnswer, type AnsweredRange } from '@/lib/performance'
import { sessionRecordPath, type SessionReviewRecord } from '@/lib/reviewRecords'
import type { TimeRange } from '@/lib/timeRange'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'

type AgentSessionsProps =
  | { on: false; can_turn_on: boolean; settings_path: string }
  | {
      on: true
      settings_path: string
      range: AnsweredRange
      filters: AgentSessionFilters
      order: AgentSessionOrder
      event_store: { available: boolean; error?: string }
      rows: AgentSessionRow[]
      totals: AgentSessionTotals
      more: boolean
      cost_label: string
      people: { id: number; name: string }[]
      projects: { name: string; slug: string }[]
      repositories: string[]
      search: SearchAcross
      review_records: Record<string, SessionReviewRecord>
    }

const ALL = '__all'

const DESCRIPTION = 'Each Agent session of this Organization: the engineers\' in the captured repositories, and each Run\'s.'

export default function AgentSessionsIndex({ agent_sessions: view }: { agent_sessions: AgentSessionsProps }) {
  return (
    <DashboardLayout>
      <PageHeader title="Agent sessions" description={DESCRIPTION} />
      {view.on ? <SessionsList view={view} /> : <TurnOnAgentSessions canTurnOn={view.can_turn_on} settingsPath={view.settings_path} />}
    </DashboardLayout>
  )
}

function SessionsList({ view }: { view: Extract<AgentSessionsProps, { on: true }> }) {
  const { current_org, factory_on } = usePage<SharedProps>().props
  const range = rangeOfAnswer(view.range)
  const path = `/${current_org?.slug ?? ''}/agent_sessions`
  const visit = (nextRange: TimeRange, filters: AgentSessionFilters, order: AgentSessionOrder = view.order) =>
    router.visit(`${path}${agentSessionsSearch(nextRange, filters, order)}`)
  const filter = (change: Partial<AgentSessionFilters>) => visit(range, { ...view.filters, ...change })
  const sortBy = (order: AgentSessionOrder) => visit(range, view.filters, order)

  return (
    <div className="space-y-4">
      <div className="space-y-1">
        <AgentSessionSearch
          label="Search across Agent sessions"
          placeholder="Search the text of all Agent sessions…"
          onSearch={text => router.visit(searchAcrossHref(view.search, text))}
        />
        <p className="text-xs text-muted-foreground">
          Opens the Logs explorer on the Agent Project, over the last 7 days. Choose a longer range there; it takes longer.
        </p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <div className="flex flex-wrap items-center border">
          <FilterSelect
            label="Person"
            all="All people"
            value={view.filters.person === null ? null : String(view.filters.person)}
            options={view.people.map(p => ({ value: String(p.id), label: p.name }))}
            onChange={value => filter({ person: value === null ? null : Number(value) })}
          />
          <FilterSelect
            label="Repository"
            all="All repositories"
            value={view.filters.repository}
            options={view.repositories.map(r => ({ value: r, label: r }))}
            onChange={value => filter({ repository: value })}
            last={!factory_on}
          />
          {factory_on && (
            <>
              {view.projects.length > 0 && (
                <FilterSelect
                  label="Project (Runs)"
                  all="All Projects (Runs)"
                  value={view.filters.project}
                  options={view.projects.map(p => ({ value: p.slug, label: p.name }))}
                  onChange={value => filter({ project: value })}
                />
              )}
              <FilterSelect
                label="Run or no Run"
                all="Runs and no Run"
                value={view.filters.run}
                options={[{ value: 'run', label: 'Runs only' }, { value: 'none', label: 'No Run' }]}
                onChange={value => filter({ run: value as RunFilter | null })}
                last
              />
            </>
          )}
        </div>
        <TimeRangePicker range={range} onChange={next => visit(next, view.filters)} />
      </div>

      {!view.event_store.available && (
        <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
          <span>{view.event_store.error}</span>
        </div>
      )}

      {view.event_store.available && <Totals totals={view.totals} costLabel={view.cost_label} />}

      {view.event_store.available && view.rows.length === 0 ? (
        <Card className="border-dashed" data-notice="no-agent-sessions">
          <CardContent className="flex flex-col items-center justify-center py-12 text-center">
            <Bot className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
            <h2 className="text-lg font-medium">No Agent sessions in this range</h2>
            <p className="max-w-md text-sm text-muted-foreground">
              Change the range or the filters. To upload Agent sessions, engineers set up capture from Settings → Agent sessions.
            </p>
          </CardContent>
        </Card>
      ) : (
        view.rows.length > 0 && (
          <SessionsTable rows={view.rows} records={view.review_records} more={view.more} total={view.totals.agent_sessions} path={path} order={view.order} onSort={sortBy} />
        )
      )}
    </div>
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
      <SelectContent className="w-max max-w-(--available-width) min-w-(--anchor-width)">
        {Object.entries(items).map(([v, text]) => <SelectItem key={v} value={v}>{text}</SelectItem>)}
      </SelectContent>
    </Select>
  )
}

const PART_SWATCH = {
  input: 'before:bg-[var(--chart-1)]',
  output: 'before:bg-[var(--chart-3)]',
  cache_read: 'before:bg-[var(--chart-7)]',
  cache_write: 'before:bg-[var(--chart-4)]',
} as const

const PART_BAR = {
  input: 'bg-[var(--chart-1)]',
  output: 'bg-[var(--chart-3)]',
  cache_read: 'bg-[var(--chart-7)]',
  cache_write: 'bg-[var(--chart-4)]',
} as const

function Totals({ totals, costLabel }: { totals: AgentSessionTotals; costLabel: string }) {
  const all = totalTokens(totals)
  const parts = [
    { key: 'input', label: 'Input', value: totals.input_tokens },
    { key: 'output', label: 'Output', value: totals.output_tokens },
    { key: 'cache_read', label: 'Cache read', value: totals.cache_read_tokens },
    { key: 'cache_write', label: 'Cache write', value: totals.cache_write_tokens },
  ] as const
  const big = 'font-mono text-xl font-semibold tabular-nums leading-tight'
  return (
    <section aria-label="Totals of the rows" className="grid grid-cols-2 gap-px border bg-border sm:grid-cols-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.4fr)_repeat(4,minmax(0,0.8fr))_minmax(0,1.3fr)]">
      <div className="bg-card px-4 py-3">
        <div className="text-xs text-muted-foreground">Agent sessions</div>
        <div className={big}>{totals.agent_sessions.toLocaleString()}</div>
      </div>
      <div className="bg-card px-4 py-3" title={`${totals.input_tokens.toLocaleString()} input, ${totals.output_tokens.toLocaleString()} output, ${totals.cache_read_tokens.toLocaleString()} cache read, ${totals.cache_write_tokens.toLocaleString()} cache write`}>
        <div className="text-xs text-muted-foreground">Tokens</div>
        <div className={big}>{tokensText(all)}</div>
        {all > 0 && (
          <div aria-hidden className="mt-2 flex h-1.5 w-full gap-px overflow-hidden">
            {parts.map(p => p.value > 0 && <span key={p.key} className={PART_BAR[p.key]} style={{ flexGrow: p.value }} />)}
          </div>
        )}
      </div>
      {parts.map(p => (
        <div key={p.key} className="bg-card px-4 py-3 max-sm:hidden">
          <div className={cn('flex items-center gap-1.5 text-xs text-muted-foreground before:size-2 before:shrink-0', PART_SWATCH[p.key])}>{p.label}</div>
          <div className="mt-1 font-mono text-sm tabular-nums">{tokensText(p.value)}</div>
        </div>
      ))}
      <div className="col-span-2 bg-card px-4 py-3 lg:col-span-1">
        <div className="text-xs text-muted-foreground">Cost, {costLabel}</div>
        <div className={big}>{costText(totals.cost_usd)}</div>
        {totals.no_cost > 0 && (
          <div className="mt-1 text-xs text-muted-foreground">{totals.no_cost.toLocaleString()} with no cost not included</div>
        )}
      </div>
    </section>
  )
}

function SessionsTable({ rows, records, more, total, path, order, onSort }: {
  rows: AgentSessionRow[]
  records: Record<string, SessionReviewRecord>
  more: boolean
  total: number
  path: string
  order: AgentSessionOrder
  onSort: (order: AgentSessionOrder) => void
}) {
  const sortHead = { order, onSort }
  const now = useNow()
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  return (
    <div className="space-y-2">
      <div className="overflow-x-auto border">
        <Table aria-label="Agent sessions" className="table-fixed">
          <TableHeader>
            <TableRow>
              <TableHead>Agent session</TableHead>
              <TableHead className="w-44 max-xl:hidden">Model</TableHead>
              <SortHead sort="tokens" className="w-24 text-right" numeric {...sortHead}>Tokens</SortHead>
              <SortHead sort="cost" className="w-28 text-right max-md:hidden" numeric {...sortHead}>Estimated cost</SortHead>
              <SortHead sort="start" className="w-28 max-lg:hidden" {...sortHead}>Start</SortHead>
              <SortHead sort="last" className="w-36 max-md:hidden" {...sortHead}>Last activity</SortHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map(row => {
              const title = titleOf(row)
              const record = records[row.id]
              const live = now.getTime() - Date.parse(row.last) < QUIET_AFTER_MS
              const Who = row.run ? Bot : User
              return (
              <TableRow key={row.id} data-session={row.id} className="cursor-pointer" onClick={e => openRow(e, `${path}/${row.id}`)}>
                <TableCell className="py-3 align-top whitespace-normal" data-cell="title">
                  <div className="flex min-w-0 items-start gap-2.5">
                    <Who className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-label={row.run ? 'Run' : 'Person'} />
                    <div className="min-w-0 flex-1">
                      <Link href={`${path}/${row.id}`} title={title.untitled ? row.id : title.text} className="block truncate font-medium underline-offset-2 hover:underline">
                        {title.untitled ? <span className="font-mono text-xs font-normal text-muted-foreground">{title.text}</span> : title.text}
                      </Link>
                      <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                        <span className={cn('text-foreground/80', row.run && 'font-mono')} data-cell="who">{whoText(row)}</span>
                        <span className="min-w-0 truncate font-mono" title={`${row.repository}${row.folder && `/${row.folder}`}`}>
                          <span className="text-muted-foreground/70">{repositoryHost(row.repository)}</span>{repositoryPath(row.repository)}
                          {row.folder && <span className="text-muted-foreground/70">/{row.folder}</span>}
                        </span>
                        <span className="tabular-nums">{countText(row.person_messages, 'message')}, {countText(row.tool_calls, 'tool call')}</span>
                        <span className="font-mono xl:hidden">{modelText(row.model, row.effort)}</span>
                        {row.flags.map(flag => <Badge key={flag} variant="warn">{flag}</Badge>)}
                        <span className="md:hidden"><time dateTime={row.last}>{agoText(row.last, now)}</time></span>
                      </div>
                      {record && (
                        <Link
                          href={sessionRecordPath(slug, record)}
                          className="mt-1.5 inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
                          data-review-record-link
                        >
                          <ClipboardCheck className="h-3 w-3" aria-hidden />
                          Review record, round {record.round}
                        </Link>
                      )}
                    </div>
                  </div>
                </TableCell>
                <TableCell className="py-3 align-top font-mono text-xs break-words whitespace-normal max-xl:hidden">
                  {modelText(row.model, row.effort) || <span className="font-sans text-muted-foreground">Not known</span>}
                </TableCell>
                <TableCell
                  className="py-3 text-right align-top font-mono text-sm tabular-nums"
                  data-cell="tokens"
                  title={`${row.input_tokens.toLocaleString()} input, ${row.output_tokens.toLocaleString()} output, ${row.cache_read_tokens.toLocaleString()} cache read, ${row.cache_write_tokens.toLocaleString()} cache write`}
                >
                  {tokensText(totalTokens(row))}
                </TableCell>
                <TableCell className="py-3 text-right align-top font-mono text-sm tabular-nums max-md:hidden">
                  {row.cost_usd === null ? <span className="font-sans text-xs text-muted-foreground">No cost</span> : costText(row.cost_usd)}
                </TableCell>
                <TableCell className="py-3 align-top font-mono text-xs whitespace-nowrap text-muted-foreground max-lg:hidden">{timeText(row.first)}</TableCell>
                <TableCell className="py-3 align-top text-xs whitespace-nowrap max-md:hidden" data-cell="last">
                  <span className="inline-flex items-center gap-2">
                    {live && <StateDot tone="info" live />}
                    <time dateTime={row.last} title={format(new Date(row.last), 'MMM d, HH:mm:ss')} className={live ? 'text-info' : 'text-muted-foreground'}>{agoText(row.last, now)}</time>
                  </span>
                </TableCell>
              </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
      {more && (
        <p className="text-xs text-muted-foreground">
          The first {rows.length.toLocaleString()} of {total.toLocaleString()} Agent sessions, {orderText(order)}. The totals are of all {total.toLocaleString()}. Narrow the range or the filters to see the others.
        </p>
      )}
    </div>
  )
}

function repositoryHost(repository: string): string {
  const slash = repository.indexOf('/')
  return slash > 0 && repository.slice(0, slash).includes('.') ? repository.slice(0, slash + 1) : ''
}

function repositoryPath(repository: string): string {
  return repository.slice(repositoryHost(repository).length)
}

function countText(n: number, word: string): string {
  return `${n.toLocaleString()} ${word}${n === 1 ? '' : 's'}`
}

function SortHead({ sort, order, onSort, numeric, className, children }: {
  sort: AgentSort
  order: AgentSessionOrder
  onSort: (order: AgentSessionOrder) => void
  numeric?: boolean
  className?: string
  children: string
}) {
  const now = orderOf(order)
  const sorted = now.sort === sort
  const Arrow = now.direction === 'desc' ? ArrowDown : ArrowUp
  return (
    <TableHead className={className} aria-sort={sorted ? (now.direction === 'desc' ? 'descending' : 'ascending') : undefined}>
      <button
        type="button"
        onClick={() => onSort(nextOrder(order, sort))}
        className={cn('group inline-flex items-center gap-1 hover:text-foreground focus-visible:text-foreground', numeric && 'flex-row-reverse')}
      >
        {children}
        {sorted
          ? <Arrow className="h-3 w-3" aria-hidden />
          : <ArrowUpDown className="h-3 w-3 opacity-0 group-hover:opacity-60 group-focus-visible:opacity-60" aria-hidden />}
      </button>
    </TableHead>
  )
}

function openRow(e: React.MouseEvent<HTMLTableRowElement>, href: string) {
  if ((e.target as HTMLElement).closest('a')) return
  if (window.getSelection()?.toString()) return
  if (e.metaKey || e.ctrlKey) {
    window.open(href, '_blank')
    return
  }
  router.visit(href)
}

function useNow(): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 30_000)
    return () => clearInterval(timer)
  }, [])
  return now
}

function timeText(time: string): string {
  return format(new Date(time), 'MMM d, HH:mm')
}
