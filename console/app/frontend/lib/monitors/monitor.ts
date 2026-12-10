import type { Builder } from '@/lib/logs/builder'
import type { Mode as ExplorerMode } from '@/lib/logs/explorerState'
import type { LogTable } from '@/lib/logs/table'
import { valueText } from '@/lib/charts/axis'
import { rangeMs, type TimeRange } from '@/lib/timeRange'

export type MonitorKind = 'threshold' | 'match'
export type MonitorLanguage = 'query' | 'sql'
export type MonitorCompare = 'value' | 'change'
export type MonitorBaseline = 'previous' | 'day' | 'week'
export type ValueOperator = '>' | '>=' | '<' | '<='
export type ChangeOperator = 'rises' | 'falls' | 'changes'
export type MonitorOperator = ValueOperator | ChangeOperator
export type MonitorStatus = 'firing' | 'ok' | 'disabled' | 'held' | 'error'

export const OPERATORS: ValueOperator[] = ['>', '>=', '<', '<=']
export const CHANGE_OPERATORS: ChangeOperator[] = ['rises', 'falls', 'changes']
export const BASELINES: { value: MonitorBaseline; label: string }[] = [
  { value: 'previous', label: 'The range just before' },
  { value: 'day', label: '1 day earlier' },
  { value: 'week', label: '1 week earlier' },
]
export const MAX_INTERVAL_MINUTES = 24 * 60
export const MAX_RANGE_MINUTES = 7 * 24 * 60

export interface MonitorSettings {
  name: string
  kind: MonitorKind
  project_id: number | null
  language: MonitorLanguage
  query: string
  interval_minutes: number
  range_minutes: number
  compare: MonitorCompare
  baseline: MonitorBaseline | null
  minimum: number | null
  operator: MonitorOperator | null
  threshold: number | null
  notify_by_group: boolean
  alert_on_no_data: boolean
  integration_ids: number[]
}

export interface MonitorGroupState {
  group_key: string
  group: Record<string, unknown>
  status: 'ok' | 'firing'
  since: string
  last_value: number | null
  last_baseline: number | null
}

export interface MonitorRun {
  id: number
  ran_at: string
  status: 'ok' | 'error' | 'held'
  error: string | null
  held_reason: string | null
  firing: number | null
  matched: number | null
  logs_skipped: boolean
  elapsed_ms: number | null
}

export interface IntegrationOption {
  id: number
  name: string
  provider: string
  enabled: boolean
}

export interface Monitor extends MonitorSettings {
  id: number
  project: { id: number; name: string; slug: string }
  enabled: boolean
  status: MonitorStatus
  firing_count: number
  last_run_at: string | null
  last_error: string | null
  held_since: string | null
  not_running_since: string | null
  logs_skipped_at: string | null
  created_at: string
  updated_at: string
  states?: MonitorGroupState[]
  runs?: MonitorRun[]
  integrations?: IntegrationOption[]
}

export const SQL_QUERIES_OFF = 'SQL queries are off on this install'

export const LANGUAGE_NAMES: Record<MonitorLanguage, string> = { query: 'Query', sql: 'SQL' }

export function textEditing(kind: MonitorKind, language: MonitorLanguage, sqlQueriesEnabled: boolean): {
  switch: boolean; label: string; readOnly: string | null
} {
  const offersSql = kind === 'threshold' && sqlQueriesEnabled
  return {
    switch: offersSql,
    label: offersSql ? 'Edit the Query in, or write SQL' : 'Edit the Query in',
    readOnly: language === 'sql' && !sqlQueriesEnabled ? SQL_QUERIES_OFF : null,
  }
}

export interface TextPlace { mode: ExplorerMode; leftSql: boolean }

export function kindPicked(next: MonitorKind, at: TextPlace, sqlQueriesEnabled: boolean): (TextPlace & { notice: string | null }) | null {
  if (!sqlQueriesEnabled) return null
  if (next === 'match' && at.mode === 'sql') {
    return { mode: 'query', leftSql: true, notice: 'A Match monitor runs a Query. Pick Threshold to go back to the SQL.' }
  }
  if (next === 'threshold' && at.leftSql) return { mode: 'sql', leftSql: false, notice: null }
  return null
}

export function breached(value: number, operator: ValueOperator, threshold: number): boolean {
  switch (operator) {
    case '>': return value > threshold
    case '>=': return value >= threshold
    case '<': return value < threshold
    case '<=': return value <= threshold
  }
}

export interface GroupNow {
  group: Record<string, unknown>
  value: number | null
  firing: boolean
}

type Rule = Pick<MonitorSettings, 'notify_by_group' | 'alert_on_no_data'> & {
  operator: ValueOperator | null
  threshold: number | null
}

export function groupsNow(table: LogTable, rule: Rule): { groups: GroupNow[]; error?: string } {
  const numbers = table.columns.flatMap((c, i) => (c.type === 'number' ? [i] : []))
  if (numbers.length !== 1) {
    return { groups: [], error: `The Query gives ${numbers.length} numbers per group, not one to compare with the threshold.` }
  }
  const at = numbers[0]
  const fires = (value: number | null) =>
    value === null || (rule.operator !== null && rule.threshold !== null && breached(value, rule.operator, rule.threshold))
  const worse = (a: number, b: number) => (rule.operator?.startsWith('<') ? Math.min(a, b) : Math.max(a, b))

  const groups = new Map<string, GroupNow>()
  for (const row of table.rows) {
    const value = row[at]
    if (typeof value !== 'number') continue
    const group = rule.notify_by_group
      ? Object.fromEntries(table.columns.flatMap((c, i) => (i === at ? [] : [[c.name, row[i]]])))
      : {}
    const key = JSON.stringify(group)
    const kept = groups.get(key)
    groups.set(key, { group, value: kept ? worse(kept.value as number, value) : value, firing: false })
  }
  if (groups.size === 0 && rule.alert_on_no_data) return { groups: [{ group: {}, value: null, firing: true }] }
  return { groups: [...groups.values()].map(g => ({ ...g, firing: fires(g.value) })) }
}

export function withRangeBins(builder: Builder, rangeMinutes: number): Builder | null {
  const summarize = builder.summarize
  if (!summarize || summarize.aggregates.length === 0) return null
  const { sort: _sort, take: _take, ...rest } = builder
  const by = [{ field: 'time', bin: `${rangeMinutes}m` }, ...summarize.by.filter(g => !isTimeBin(g))]
  return { ...rest, summarize: { ...summarize, by } }
}

const BASELINE_OFFSETS: Record<MonitorBaseline, (rangeMinutes: number) => number> = {
  previous: rangeMinutes => rangeMinutes,
  day: () => 24 * 60,
  week: () => 7 * 24 * 60,
}

export function baselineOffsetMinutes(baseline: MonitorBaseline, rangeMinutes: number): number {
  return BASELINE_OFFSETS[baseline](rangeMinutes)
}

export function withBaselineSeries(now: LogTable, before: LogTable, offsetMs: number): LogTable {
  const at = now.columns.findIndex(c => c.type === 'datetime' && c.bin_seconds)
  const step = at >= 0 ? now.columns[at].bin_seconds! * 1000 : 0
  const moved = (time: unknown) => {
    if (typeof time !== 'string' || step === 0) return time
    return new Date(Math.floor((Date.parse(time) + offsetMs) / step) * step).toISOString()
  }
  return {
    columns: [{ name: 'series', type: 'string' }, ...now.columns],
    rows: [
      ...now.rows.map(row => ['Now', ...row]),
      ...before.rows.map(row => ['Baseline', ...row.map((cell, i) => (i === at ? moved(cell) : cell))]),
    ],
    truncated: now.truncated || before.truncated,
    fill_gaps: now.fill_gaps === true && before.fill_gaps === true,
    from: now.from,
    to: now.to,
  }
}

export function withoutTimeBins(builder: Builder): Builder {
  const summarize = builder.summarize
  if (!summarize || !summarize.by.some(isTimeBin)) return builder
  const next: Builder = { ...builder, summarize: { ...summarize, by: summarize.by.filter(g => !isTimeBin(g)) } }
  const sort = builder.sort?.filter(k => k.column !== 'time')
  if (sort && sort.length > 0) next.sort = sort
  else delete next.sort
  return next
}

function isTimeBin(g: { field: string; bin?: string }): boolean {
  return g.field === 'time' && g.bin !== undefined
}

export function rangeMinutesOf(range: TimeRange): number {
  return Math.min(MAX_RANGE_MINUTES, Math.max(1, Math.round(rangeMs(range) / 60_000)))
}

export function newMonitorHref(orgSlug: string, projectId: number, query: string, range: TimeRange): string {
  const search = new URLSearchParams({ project_id: String(projectId), query, range_minutes: String(rangeMinutesOf(range)) })
  return `/${orgSlug}/monitors/new?${search}`
}

export function groupLabel(group: Record<string, unknown>): string {
  const entries = Object.entries(group)
  if (entries.length === 0) return 'All Logs'
  return entries.map(([name, value]) => `${name}: ${typeof value === 'string' ? value : JSON.stringify(value)}`).join(', ')
}

function heldReason(run: Pick<MonitorRun, 'status' | 'held_reason'> | undefined): string {
  return (run?.status === 'held' && run.held_reason) || 'the Logs are not complete.'
}

export function holdOf(
  monitor: Pick<Monitor, 'enabled' | 'held_since'> & { runs?: Pick<MonitorRun, 'status' | 'held_reason'>[] },
): { since: string; reason: string } | null {
  if (!monitor.enabled || !monitor.held_since) return null
  return { since: monitor.held_since, reason: heldReason(monitor.runs?.[0]) }
}

export function firingNote(monitor: Pick<Monitor, 'status' | 'last_error' | 'held_since'>): string | null {
  if (monitor.status !== 'firing') return null
  if (monitor.last_error) return 'Last run failed'
  if (monitor.held_since) return 'Runs held'
  return null
}

export function runText(run: Pick<MonitorRun, 'status' | 'error' | 'held_reason' | 'firing' | 'matched' | 'logs_skipped'>, kind: MonitorKind): string {
  if (run.status === 'error') return run.error ?? 'The run failed.'
  if (run.status === 'held') return `Held: ${heldReason(run)}`
  let text: string
  if (kind === 'match') {
    const matched = run.matched ?? 0
    text = `${matched} ${matched === 1 ? 'Log' : 'Logs'} matched`
  } else {
    const firing = run.firing ?? 0
    text = firing === 0 ? 'Nothing firing' : `${firing} ${firing === 1 ? 'group' : 'groups'} firing`
  }
  return run.logs_skipped ? `${text}. Started again from the newest Logs, skipping those ingested since the last run.` : text
}

export function changeOf(value: number, baseline: number): number {
  if (baseline === 0) return value === 0 ? 0 : Math.sign(value) * Infinity
  return ((value - baseline) / Math.abs(baseline)) * 100
}

export function changeText(value: number, baseline: number): string {
  const change = changeOf(value, baseline)
  if (!Number.isFinite(change)) return `${change > 0 ? 'up' : 'down'} from 0`
  const rounded = Math.round(change * 10) / 10
  if (rounded === 0) return '0%'
  return `${rounded > 0 ? '+' : '−'}${Math.abs(rounded)}%`
}

export const CHANGE_WORDS: Record<ChangeOperator, string> = { rises: 'rises by', falls: 'falls by', changes: 'changes by' }

type RuleOf = Pick<MonitorSettings,
  'kind' | 'compare' | 'baseline' | 'interval_minutes' | 'range_minutes' | 'operator' | 'threshold' | 'notify_by_group' | 'alert_on_no_data'>
  & Partial<Pick<MonitorSettings, 'minimum'>>

export function ruleText(monitor: RuleOf, byColumns: boolean | null = null): string {
  const every = `Runs every ${minutesText(monitor.interval_minutes)}`
  if (monitor.kind === 'match') return `${every} and sends one message when Logs ingested since its last run match.`
  const subject = byColumns === false ? 'the number' : monitor.notify_by_group ? "each group's number" : "the worst group's number"
  const noData = monitor.alert_on_no_data ? ' No rows at all fire too.' : ''
  const over = `${every} over the last ${minutesText(monitor.range_minutes)}`
  if (monitor.compare === 'change') {
    const how = CHANGE_WORDS[monitor.operator as ChangeOperator] ?? 'changes by'
    const either = monitor.operator === 'changes' ? ' either way' : ''
    const from = baselineRangeText(monitor.baseline, monitor.range_minutes)
    const small = monitor.minimum != null ? ` ${minimumText(monitor.minimum)}` : ''
    return `${over}, and fires when ${subject} ${how} ${monitor.threshold}% or more${either} from ${from}.${small}${noData}`
  }
  return `${over}, and fires when ${subject} is ${monitor.operator} ${monitor.threshold}.${noData}`
}

export function minimumText(minimum: number): string {
  return `A group whose number and Baseline are both under ${valueText(minimum)} stays ok.`
}

export function previewCaption(rangeMinutes: number, comparesChange: boolean): string {
  const bins = `The last 24 hours, in bins of ${rangeMinutes === 1 ? '1 minute' : minutesText(rangeMinutes)}`
  const series = comparesChange ? ': Now, and its Baseline moved forward onto the same hours' : ''
  const long = rangeMinutes >= 1440 ? ' A bin that long charts as a point or two, not a line.' : ''
  return `${bins}${series}.${long}`
}

export function baselineRangeText(baseline: MonitorBaseline | null, rangeMinutes: number): string {
  if (baseline === 'day' || baseline === 'week') return `the same ${minutesText(rangeMinutes)} 1 ${baseline} earlier`
  return `the ${minutesText(rangeMinutes)} before`
}

export function minutesText(n: number): string {
  if (n === 1) return 'minute'
  if (n % 1440 === 0) return n === 1440 ? '1 day' : `${n / 1440} days`
  if (n % 60 === 0) return n === 60 ? '1 hour' : `${n / 60} hours`
  return `${n} minutes`
}
