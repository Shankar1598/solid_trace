import type { AutoRefresh } from '../autoRefresh'
import type { ChartForm } from '../charts/series'
import type { Severity, Threshold } from '../charts/thresholds'
import { searchOf, stateFromSearch, type Viz } from '../logs/explorerState'
import type { QueryProblem } from '../logs/api'
import { parametersOf, tokenize } from '../logs/queryLexer'
import type { LogTable } from '../logs/table'
import { isSpan, type TimeRange } from '../timeRange'

export type DashboardViz = 'line' | 'area' | 'bar' | 'stat' | 'table'
export const DASHBOARD_VIZES: DashboardViz[] = ['line', 'area', 'bar', 'stat', 'table']

export type { AutoRefresh } from '../autoRefresh'

export interface ChartOptions {
  stacked?: boolean
  unit?: string
  decimals?: number
  thresholds?: Threshold[]
}

export const MAX_THRESHOLDS = 5
export const MAX_LABEL = 40
export const THRESHOLD_VIZES: readonly DashboardViz[] = ['line', 'area']

export interface ThresholdRow {
  value: string
  label: string
  severity: Severity | ''
}

export type SavedThreshold = Omit<Threshold, 'value'> & { value: number | null }

export function thresholdRows(thresholds: Threshold[] | undefined): ThresholdRow[] {
  return (thresholds ?? []).map(t => ({ value: String(t.value), label: t.label ?? '', severity: t.severity ?? '' }))
}

export function savedThresholds(rows: ThresholdRow[]): SavedThreshold[] {
  return rows.map(row => {
    const value = row.value.trim() === '' ? NaN : Number(row.value)
    const label = row.label.trim()
    return {
      value: Number.isFinite(value) ? value : null,
      ...(label ? { label } : {}),
      ...(row.severity ? { severity: row.severity } : {}),
    }
  })
}

export function drawnThresholds(rows: ThresholdRow[]): Threshold[] {
  return savedThresholds(rows).filter((t): t is Threshold => t.value !== null)
}

interface GridItem {
  id: number
  dashboard_id: number
  section_id: number | null
  x: number
  y: number
  w: number
  h: number
  updated_at: string
}

export type ChartLanguage = 'query' | 'sql'

export interface DashboardChart extends GridItem {
  project_id: number
  title: string
  query: string
  language: ChartLanguage
  viz: DashboardViz
  options: ChartOptions
  text: null
}

export interface TextBlock extends GridItem {
  project_id: null
  title: string | null
  query: null
  language: null
  viz: 'text'
  options: Record<string, never>
  text: string
}

export type DashboardItem = DashboardChart | TextBlock

export const MAX_TEXT = 10_000

export function isTextBlock(item: DashboardItem): item is TextBlock {
  return item.viz === 'text'
}

export interface Dashboard {
  id: number
  name: string
  description: string | null
  default_range: string
  auto_refresh: AutoRefresh
  filters: DashboardFilter[]
  chart_count: number
  created_by: string | null
  created_at: string
  updated_at: string
  sections?: DashboardSection[]
  charts?: DashboardItem[]
}

export interface DashboardSection {
  id: number
  dashboard_id: number
  title: string
  position: number
}

export function chartGroups(sections: DashboardSection[], charts: DashboardItem[]): { section: DashboardSection | null; charts: DashboardItem[] }[] {
  const known = new Set(sections.map(s => s.id))
  return [
    { section: null, charts: charts.filter(c => c.section_id === null || !known.has(c.section_id)) },
    ...sections.map(section => ({ section, charts: charts.filter(c => c.section_id === section.id) })),
  ]
}

export type FilterOption = { label: string; value: string }

export type FilterOptions = { from: 'list'; items: FilterOption[] } | { from: 'field'; project_id: number; field: string }

export type FieldValue = { value: string; count: number | null }

export type DashboardFilter =
  | { name: string; label: string; kind: 'select'; multiple: boolean; options: FilterOptions; default?: string[] }
  | { name: string; label: string; kind: 'search'; default?: string[] }

export type FilterValues = Record<string, string[]>

export interface Place {
  id: number
  x: number
  y: number
  w: number
  h: number
}

export const GRID_COLUMNS = 12

export function rangeOfSearch(search: string, defaultRange: string): TimeRange {
  const params = new URLSearchParams(search)
  if (params.has('range') || (params.has('from') && params.has('to'))) return stateFromSearch(search).range
  return { kind: 'relative', span: isSpan(defaultRange) ? defaultRange : '1h' }
}

export function searchOfRangeAndValues(range: TimeRange, values: FilterValues = {}): string {
  const params = new URLSearchParams()
  if (range.kind === 'relative') {
    params.set('range', range.span)
  } else {
    params.set('from', range.from.toISOString())
    params.set('to', range.to.toISOString())
  }
  appendValues(params, values)
  return `?${params}`
}

export function searchOfRangeAndPicked(range: TimeRange, filters: DashboardFilter[], picked: FilterValues): string {
  const values = filterValues(filters, picked)
  const params = new URLSearchParams(searchOfRangeAndValues(range, values))
  for (const filter of filters) {
    const all = Object.hasOwn(picked, filter.name) && !Object.hasOwn(values, filter.name)
    if (all && (filter.default ?? []).length > 0) params.append(`v_${filter.name}`, '')
  }
  return `?${params}`
}

export function appendValues(params: URLSearchParams, values: FilterValues) {
  for (const [name, list] of Object.entries(values)) {
    for (const value of list) params.append(`v_${name}`, value)
  }
}

export function filterValues(filters: DashboardFilter[], given: Record<string, readonly string[] | undefined>): FilterValues {
  const values: FilterValues = {}
  for (const filter of filters) {
    const list = (given[filter.name] ?? []).filter(value => value !== '')
    const kept = filter.kind === 'select' && filter.multiple ? list : list.slice(0, 1)
    if (kept.length > 0) values[filter.name] = kept
  }
  return values
}

export function pickedOfSearch(search: string, filters: DashboardFilter[]): FilterValues {
  const params = new URLSearchParams(search)
  const picked: FilterValues = {}
  for (const filter of filters) {
    const key = `v_${filter.name}`
    if (params.has(key)) picked[filter.name] = params.getAll(key).filter(value => value !== '')
  }
  return picked
}

export function valuesWithDefaults(filters: DashboardFilter[], picked: FilterValues): FilterValues {
  return filterValues(filters, Object.fromEntries(filters.map(f => [f.name, Object.hasOwn(picked, f.name) ? picked[f.name] : f.default])))
}

export function filterValuesOfSearch(search: string, filters: DashboardFilter[]): FilterValues {
  return valuesWithDefaults(filters, pickedOfSearch(search, filters))
}

export function parametersOfChart(query: string, filters: DashboardFilter[], values: FilterValues): FilterValues {
  const named = new Set(parametersOf(query))
  return filterValues(filters.filter(f => named.has(f.name)), values)
}

export function unknownFilterProblems(query: string, parameters: string[], filters: DashboardFilter[]): QueryProblem[] {
  const known = new Set(filters.map(f => f.name))
  const unknown = new Set(parameters.filter(name => !known.has(name)))
  const names = filters.map(f => f.name).join(', ')
  const messageOf = (name: string) => `${notItsFilters([name])}${names === '' ? '; it has none' : ` (${names})`}.`
  const problems: QueryProblem[] = []
  const placed = new Set<string>()
  for (const token of tokenize(query)) {
    const name = token.text.slice(1)
    if (token.kind !== 'parameter' || !unknown.has(name)) continue
    const from = placeOf(query, token.from)
    const to = placeOf(query, token.to)
    problems.push({ message: messageOf(name), line: from.line, column: from.column, end_line: to.line, end_column: to.column })
    placed.add(name)
  }
  for (const name of unknown) {
    if (!placed.has(name)) problems.push({ message: messageOf(name), line: 1, column: 1, end_line: 1, end_column: 1 })
  }
  return problems
}

function placeOf(text: string, offset: number): { line: number; column: number } {
  const lines = text.slice(0, offset).split('\n')
  return { line: lines.length, column: [...lines[lines.length - 1]].length + 1 }
}

export function unknownFilters(query: string, filters: DashboardFilter[]): string[] {
  const known = new Set(filters.map(f => f.name))
  return parametersOf(query).filter(name => !known.has(name))
}

export function notItsFilters(names: string[], mark = '$'): string {
  const listed = names.map(name => `${mark}${name}`).join(', ')
  return names.length === 1 ? `${listed} isn't one of this Dashboard's filters` : `${listed} aren't this Dashboard's filters`
}

export function chosenText(filter: DashboardFilter, values: readonly string[]): string {
  if (values.length === 0) return 'All'
  if (values.length > 2) return `${values.length} values`
  const labels = new Map(filter.kind === 'select' && filter.options.from === 'list' ? filter.options.items.map(o => [o.value, o.label]) : [])
  return values.map(value => labels.get(value) ?? value).join(', ')
}

export function fieldSelectValues(loaded: FieldValue[], chosen: readonly string[]): FieldValue[] {
  const known = new Set(loaded.map(v => v.value))
  const missing = chosen.filter(value => !known.has(value)).map(value => ({ value, count: null }))
  return [...missing, ...loaded.filter(v => v.value !== '')]
}

const LABELLED_OPTION = /^(.*?)\s+=\s+(.*)$/

export function optionsOfText(text: string): FilterOption[] {
  return text.split('\n').map(line => line.trim()).filter(line => line !== '').map(line => {
    const labelled = LABELLED_OPTION.exec(line)
    return labelled ? { label: labelled[1], value: labelled[2] } : { label: line, value: line }
  })
}

export function textOfOptions(items: FilterOption[]): string {
  return items.map(o => (o.label === o.value ? o.value : `${o.label} = ${o.value}`)).join('\n')
}

export function formOfViz(viz: DashboardViz): ChartForm | 'table' {
  return viz === 'bar' ? 'bars' : viz
}

export function vizOfForm(form: ChartForm | 'table'): DashboardViz {
  return form === 'bars' ? 'bar' : form
}

const EXPLORER_VIZ: Record<DashboardViz, Viz> = { line: 'line', area: 'area', bar: 'bars', stat: 'auto', table: 'table' }

export function explorerHref(
  orgSlug: string, projectSlug: string, chart: Pick<DashboardChart, 'query' | 'viz'> & { language?: ChartLanguage }, range: TimeRange,
): string {
  const search = chart.language === 'sql'
    ? searchOf({ range, mode: 'sql', query: '', sql: chart.query, viz: EXPLORER_VIZ[chart.viz] })
    : searchOf({ range, mode: 'builder', query: chart.query, sql: '', viz: EXPLORER_VIZ[chart.viz] })
  return `/${orgSlug}/projects/${projectSlug}/logs${search}`
}

const SOURCE = /^\s*\[\s*'(?:[^'\\]|\\.)*'\s*\]/

export function withSource(query: string, slug: string): string {
  return SOURCE.test(query) ? query.replace(SOURCE, `['${slug.replaceAll('\\', '\\\\').replaceAll("'", "\\'")}']`) : query
}

export function newChartQuery(slug: string): string {
  return withSource(`['']\n| summarize count() by bin_auto(time)`, slug)
}

export function titleOfQuery(query: string): string {
  const stages = query.split('|').map(s => s.replace(/\s+/g, ' ').trim()).filter(s => s !== '' && !SOURCE.test(s))
  const last = stages.at(-1) ?? ''
  if (last === '') return 'Logs'
  return last.length > 80 ? `${last.slice(0, 79)}…` : last
}

export function movedPlaces(charts: Place[], layout: { i: string; x: number; y: number; w: number; h: number }[]): Place[] {
  const byId = new Map(charts.map(c => [String(c.id), c]))
  return layout.flatMap(item => {
    const chart = byId.get(item.i)
    if (!chart || (chart.x === item.x && chart.y === item.y && chart.w === item.w && chart.h === item.h)) return []
    return [{ id: chart.id, x: item.x, y: item.y, w: item.w, h: item.h }]
  })
}

export function stackedPlaces<T extends { x: number; y: number; w: number; h: number }>(places: T[]): T[] {
  let y = 0
  return [...places]
    .sort((a, b) => a.y - b.y || a.x - b.x)
    .map(p => {
      const stacked = { ...p, x: 0, y, w: GRID_COLUMNS }
      y += p.h
      return stacked
    })
}

export function sqlChartTable(table: LogTable): LogTable {
  const { columns, rows } = table
  if (columns[0]?.type === 'datetime') {
    const times = [...new Set(rows.map(row => (typeof row[0] === 'string' ? Date.parse(row[0]) : NaN)))]
      .filter(t => !Number.isNaN(t))
      .sort((a, b) => a - b)
    let step = Infinity
    for (let i = 1; i < times.length; i++) step = Math.min(step, times[i] - times[i - 1])
    const binSeconds = Number.isFinite(step) ? step / 1000 : 60
    return { ...table, columns: [{ ...columns[0], bin_seconds: binSeconds }, ...columns.slice(1)] }
  }
  if (columns.some(c => c.type === 'datetime')) return table
  return { ...table, columns: columns.map(c => (c.type === 'number' ? { ...c, agg: 'max' as const } : c)) }
}

export function sqlFilterHelp(filters: DashboardFilter[]): { select: string; search: string } {
  const select = filters.find(f => f.kind === 'select')?.name ?? 'region'
  const search = filters.find(f => f.kind === 'search')?.name ?? 'q'
  return {
    select: `(empty({${select}:Array(String)}) OR service IN {${select}:Array(String)})`,
    search: `({${search}:String} = '' OR positionCaseInsensitive(message, {${search}:String}) > 0)`,
  }
}
