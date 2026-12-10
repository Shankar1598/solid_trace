import { isSpan, type RelativeRange, type TimeRange } from '../timeRange'

export { resolveRange, type AbsoluteRange, type RelativeRange, type TimeRange } from '../timeRange'

export type Mode = 'builder' | 'query' | 'sql'

export type Viz = 'auto' | 'line' | 'area' | 'bars' | 'table'
const VIZES: Viz[] = ['auto', 'line', 'area', 'bars', 'table']

export interface ExplorerState {
  range: TimeRange
  mode: Mode
  query: string
  sql: string
  viz: Viz
}

export interface Explorer {
  current: ExplorerState
  draft: ExplorerState
}

export const MODES: Mode[] = ['builder', 'query', 'sql']

export function modesFor(sqlQueriesEnabled: boolean): Mode[] {
  return sqlQueriesEnabled ? MODES : MODES.filter(m => m !== 'sql')
}

export const DEFAULT_RANGE: RelativeRange = { kind: 'relative', span: '1h' }

export function stateFromSearch(search: string, modes: Mode[] = MODES): ExplorerState {
  const params = new URLSearchParams(search)
  const given = params.get('mode') as Mode | null
  const mode = given && modes.includes(given) ? given : 'builder'
  const viz = params.get('viz') as Viz | null
  return {
    range: rangeFromParams(params),
    mode,
    query: params.get('q') ?? '',
    sql: mode === 'sql' ? params.get('sql') ?? '' : '',
    viz: viz && VIZES.includes(viz) ? viz : 'auto',
  }
}

export function searchOf(state: ExplorerState): string {
  const params = new URLSearchParams()
  if (state.range.kind === 'relative') {
    params.set('range', state.range.span)
  } else {
    params.set('from', state.range.from.toISOString())
    params.set('to', state.range.to.toISOString())
  }
  params.set('mode', state.mode)
  if (state.query !== '') params.set('q', state.query)
  if (state.sql !== '') params.set('sql', state.sql)
  if (state.viz !== 'auto') params.set('viz', state.viz)
  return `?${params}`
}

export function openExplorer(search: string, modes: Mode[] = MODES): Explorer {
  const state = stateFromSearch(search, modes)
  return { current: state, draft: state }
}

export function runsOnOpen(explorer: Explorer): boolean {
  return explorer.current.mode !== 'sql'
}

export function typeQuery(explorer: Explorer, query: string): Explorer {
  return { ...explorer, draft: { ...explorer.draft, query } }
}

export function typeSql(explorer: Explorer, sql: string): Explorer {
  return { ...explorer, draft: { ...explorer.draft, sql } }
}

export function pickRange(explorer: Explorer, range: TimeRange): Explorer {
  return { ...explorer, draft: { ...explorer.draft, range } }
}

export function switchMode(explorer: Explorer, mode: Mode): { explorer: Explorer; replace: string } {
  const current = { ...explorer.current, mode }
  return { explorer: { current, draft: draftIn(explorer.draft, current) }, replace: searchOf(current) }
}

export function draftIn(draft: ExplorerState, current: ExplorerState): ExplorerState {
  const { mode } = current
  return mode === 'builder' ? { ...draft, mode, query: current.query } : { ...draft, mode }
}

export function allLogsNow(explorer: Explorer, projectQuery: string): Explorer {
  return inBuilder(explorer, projectQuery, explorer.current.range.kind === 'relative' ? explorer.current.range : DEFAULT_RANGE)
}

export function inBuilder(explorer: Explorer, query: string, range: TimeRange): Explorer {
  const { explorer: next } = switchMode(explorer, 'builder')
  return { ...next, draft: { ...next.draft, query, range } }
}

export function chooseViz(explorer: Explorer, viz: Viz): { explorer: Explorer; replace: string } {
  const current = { ...explorer.current, viz }
  return { explorer: { current, draft: { ...explorer.draft, viz } }, replace: searchOf(current) }
}

export function fillEmptyQuery(explorer: Explorer, projectQuery: string): Explorer {
  const fill = (state: ExplorerState) => (state.mode === 'query' && state.query === '' ? { ...state, query: projectQuery } : state)
  return { current: fill(explorer.current), draft: fill(explorer.draft) }
}

export function runExplorer(explorer: Explorer): { explorer: Explorer; push: string | null } {
  const search = searchOf(explorer.draft)
  const push = search === searchOf(explorer.current) ? null : search
  return { explorer: { current: explorer.draft, draft: explorer.draft }, push }
}

export type LinkKind = 'shown' | 'live'

export function linkSearch(state: ExplorerState, kind: LinkKind, ran: { from: Date; to: Date }): string {
  if (kind === 'live' || state.range.kind === 'absolute') return searchOf(state)
  return searchOf({ ...state, range: { kind: 'absolute', from: ran.from, to: ran.to } })
}

function rangeFromParams(params: URLSearchParams): TimeRange {
  const span = params.get('range')
  if (span !== null) return isSpan(span) ? { kind: 'relative', span } : DEFAULT_RANGE

  const from = new Date(params.get('from') ?? NaN)
  const to = new Date(params.get('to') ?? NaN)
  if (isNaN(from.getTime()) || isNaN(to.getTime()) || from > to) return DEFAULT_RANGE
  return { kind: 'absolute', from, to }
}
