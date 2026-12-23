import { formatDistanceStrict } from 'date-fns'
import { EMPTY_BUILDER, queryOf } from './logs/builder'
import { searchOf } from './logs/explorerState'
import type { TimeRange } from './timeRange'

export type RunFilter = 'run' | 'none'

export const agentSessionPath = (slug: string, id: string) => `/${slug}/agent_sessions/${id}`

export interface AgentSessionFilters {
  person: number | null
  repository: string | null
  project: string | null
  run: RunFilter | null
}

export type AgentSort = 'last' | 'start' | 'tokens' | 'cost'
export type SortDirection = 'desc' | 'asc'

export interface AgentSessionOrder {
  sort: AgentSort | null
  direction: SortDirection | null
}

export const DEFAULT_ORDER = { sort: 'last', direction: 'desc' } as const satisfies { sort: AgentSort; direction: SortDirection }

export function orderOf(order: AgentSessionOrder): { sort: AgentSort; direction: SortDirection } {
  return { sort: order.sort ?? DEFAULT_ORDER.sort, direction: order.direction ?? DEFAULT_ORDER.direction }
}

export function nextOrder(order: AgentSessionOrder, sort: AgentSort): { sort: AgentSort; direction: SortDirection } {
  const now = orderOf(order)
  if (now.sort === sort) return { sort, direction: now.direction === 'desc' ? 'asc' : 'desc' }
  return { sort, direction: 'desc' }
}

const ORDER_TEXT: Record<AgentSort, Record<SortDirection, string>> = {
  last: { desc: 'latest activity first', asc: 'earliest activity first' },
  start: { desc: 'latest start first', asc: 'earliest start first' },
  tokens: { desc: 'most tokens first', asc: 'fewest tokens first' },
  cost: { desc: 'highest cost first', asc: 'lowest cost first' },
}

export function orderText(order: AgentSessionOrder): string {
  const { sort, direction } = orderOf(order)
  return ORDER_TEXT[sort][direction]
}

export interface AgentSessionRow {
  id: string
  first: string
  last: string
  person: { id: number; name: string } | null
  run: { id: string; project: string | null } | null
  harness: string
  repository: string
  folder: string
  parent_session_id: string
  model: string
  effort: string
  title: string
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  cost_usd: number | null
  person_messages: number
  turns: number
  tool_calls: number
  subagents: number
  flags: string[]
}

export interface AgentSessionTotals {
  agent_sessions: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  cost_usd: number | null
  no_cost: number
}

export function agentSessionsSearch(range: TimeRange, filters: AgentSessionFilters, order: AgentSessionOrder = { sort: null, direction: null }): string {
  const params = new URLSearchParams()
  if (range.kind === 'relative') {
    params.set('range', range.span)
  } else {
    params.set('from', range.from.toISOString())
    params.set('to', range.to.toISOString())
  }
  for (const name of ['person', 'repository', 'project', 'run'] as const) {
    const value = filters[name]
    if (value !== null && value !== '') params.set(name, String(value))
  }
  const { sort, direction } = orderOf(order)
  if (sort !== DEFAULT_ORDER.sort || direction !== DEFAULT_ORDER.direction) {
    params.set('sort', sort)
    params.set('direction', direction)
  }
  return `?${params}`
}

export interface SearchAcross {
  logs_path: string
  project: string
  range: string
}

export function searchAcrossHref(search: SearchAcross, text: string): string {
  const query = queryOf({ ...EMPTY_BUILDER, search: text }, search.project)
  return search.logs_path + searchOf({ range: { kind: 'relative', span: search.range }, mode: 'builder', query, sql: '', viz: 'auto' })
}

const shortNumber =new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 })
const dollars = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', minimumFractionDigits: 2, maximumFractionDigits: 2 })

export function tokensText(tokens: number): string {
  return shortNumber.format(tokens)
}

export function modelText(model: string | undefined, effort: string | undefined): string {
  if (model === '<synthetic>') return ''
  return [model, effort].filter(Boolean).join(' · ')
}

export function costText(usd: number | null): string {
  if (usd === null) return 'No cost'
  if (usd > 0 && usd < 0.005) return '<$0.01'
  return dollars.format(usd)
}

export const QUIET_AFTER_MS = 10 * 60_000

export function agoText(time: string, now: Date = new Date()): string {
  return `${ageText(time, now)} ago`
}

function ageText(time: string, now: Date): string {
  const seconds = Math.max(0, (now.getTime() - Date.parse(time)) / 1000)
  if (seconds < 60) return 'a few seconds'
  return formatDistanceStrict(new Date(time), now, { roundingMethod: 'floor' })
}

export function totalTokens(t: Pick<AgentSessionRow, 'input_tokens' | 'output_tokens' | 'cache_read_tokens' | 'cache_write_tokens'>): number {
  return t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens
}

export function titleOf({ id, title }: Pick<AgentSessionRow, 'id' | 'title'>): { text: string; untitled: boolean } {
  const text = title?.trim() ?? ''
  return text ? { text, untitled: false } : { text: id.slice(0, 8), untitled: true }
}

export function resumeCommand(id: string): string {
  return `solidtrace resume ${id}`
}

export const resumeText = 'Run this command in a checkout of the repository of this Agent session. On the machine ' +
  'where this Agent session started, it continues it. On another machine, it starts a new Agent session from its ' +
  'history, and this Agent session does not change.'

export function whoText({ person, run }: Pick<AgentSessionRow, 'person' | 'run'>): string {
  if (run) return run.project ? `Run ${run.id} (${run.project})` : `Run ${run.id}`
  return person?.name ?? 'Unknown'
}
