export type ChipValue = string | number | boolean

export type FilterOp =
  | '==' | '!=' | '>' | '>=' | '<' | '<='
  | 'contains' | '!contains' | 'startswith' | '!startswith'
  | 'in' | '!in' | 'exists' | 'missing'

export interface FilterReference {
  filter: string
}

export interface Chip {
  field: string
  op: FilterOp
  value: ChipValue | FilterReference | ChipValue[] | null
}

export function isFilterReference(value: Chip['value']): value is FilterReference {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

export type AggregateFn = 'count' | 'rate' | 'peak_rate' | 'dcount' | 'sum' | 'avg' | 'min' | 'max' | 'percentile'

export const WITHOUT_FIELD: ReadonlySet<AggregateFn> = new Set(['count', 'rate', 'peak_rate'])

export interface Aggregate {
  fn: AggregateFn
  field?: string
  percent?: number
}

export interface Group {
  field: string
  bin?: string
}

export interface Summarize {
  aggregates: Aggregate[]
  by: Group[]
}

export interface SortKey {
  column: string
  asc: boolean
}

export interface Chips {
  filters: Chip[]
  search: string | null
  search_filter?: string | null
  summarize?: Summarize | null
  sort?: SortKey[]
  take?: number | null
}

export interface Builder {
  filters: Chip[]
  search: string
  searchFilter?: string
  summarize?: Summarize
  sort?: SortKey[]
  take?: number
}

export const EMPTY_BUILDER: Builder = { filters: [], search: '' }

export function queryOf(builder: Builder, projectSlug: string): string {
  const stages = [sourceText(projectSlug), ...builder.filters.map(filterText)]
  if (builder.searchFilter) stages.push(`search $${builder.searchFilter}`)
  else if (builder.search.trim() !== '') stages.push(`search ${stringText(builder.search)}`)
  const summarize = builder.summarize && summarizeText(builder.summarize)
  if (summarize) stages.push(summarize)
  if (builder.sort && builder.sort.length > 0) {
    stages.push(`sort by ${builder.sort.map(k => `${nameText(k.column)} ${k.asc ? 'asc' : 'desc'}`).join(', ')}`)
  }
  if (builder.take !== undefined) stages.push(`take ${builder.take}`)
  return stages.join('\n| ')
}

function sourceText(slug: string): string {
  return `['${escape(slug).replaceAll("'", "\\'")}']`
}

export function filterText(chip: Chip): string {
  const field = nameText(chip.field)
  if (isFilterReference(chip.value)) return `where ${field} ${chip.op} $${chip.value.filter}`
  switch (chip.op) {
    case 'exists':
      return `where isnotnull(${field})`
    case 'missing':
      return `where isnull(${field})`
    case 'in':
    case '!in':
      return `where ${field} ${chip.op} (${listOf(chip.value).map(valueText).join(', ')})`
    case 'contains':
    case '!contains':
    case 'startswith':
    case '!startswith':
      return `where ${field} ${chip.op} ${stringText(String(listOf(chip.value)[0] ?? ''))}`
    default:
      return `where ${field} ${chip.op} ${valueText(listOf(chip.value)[0] ?? '')}`
  }
}

function summarizeText(summarize: Summarize): string | null {
  if (summarize.aggregates.length === 0 && summarize.by.length === 0) return null
  const aggregates = summarize.aggregates.map(aggregateText).join(', ')
  const by = summarize.by.map(groupText).join(', ')
  if (by === '') return `summarize ${aggregates}`
  return aggregates === '' ? `summarize by ${by}` : `summarize ${aggregates} by ${by}`
}

export function aggregateText(a: Aggregate): string {
  if (WITHOUT_FIELD.has(a.fn)) return `${a.fn}()`
  const field = nameText(a.field ?? '')
  return a.fn === 'percentile' ? `percentile(${field}, ${a.percent ?? 95})` : `${a.fn}(${field})`
}

export function groupText(g: Group): string {
  if (g.bin === 'auto') return 'bin_auto(time)'
  if (g.bin) return `bin(time, ${g.bin})`
  return nameText(g.field)
}

export function aggregateColumn(a: Aggregate): string {
  const name = `${a.fn}_${a.field ?? ''}`
  return a.fn === 'percentile' ? `${name}_${a.percent ?? 95}` : name
}

export function summarizeColumns(summarize: Summarize): string[] {
  return [...summarize.by.map(g => g.field), ...summarize.aggregates.map(aggregateColumn)]
}

export function builderOf(chips: Chips): Builder {
  const builder: Builder = { filters: chips.filters, search: chips.search ?? '' }
  if (chips.search_filter) builder.searchFilter = chips.search_filter
  if (chips.summarize) builder.summarize = chips.summarize
  if (chips.sort && chips.sort.length > 0) builder.sort = chips.sort
  if (chips.take !== undefined && chips.take !== null) builder.take = chips.take
  return builder
}

const OPPOSITE: Record<FilterOp, FilterOp> = {
  '==': '!=', '!=': '==', '>': '<=', '<=': '>', '<': '>=', '>=': '<',
  contains: '!contains', '!contains': 'contains', startswith: '!startswith', '!startswith': 'startswith',
  in: '!in', '!in': 'in', exists: 'missing', missing: 'exists',
}

export function flipFilter(builder: Builder, index: number): Builder {
  return {
    ...builder,
    filters: builder.filters.map((f, i) => (i === index ? { ...f, op: OPPOSITE[f.op] } : f)),
  }
}

export function setFilter(builder: Builder, index: number, chip: Chip): Builder {
  const filters = [...builder.filters]
  filters[index] = chip
  return { ...builder, filters }
}

export function setSummarize(builder: Builder, summarize: Summarize): Builder {
  const empty = summarize.aggregates.length === 0 && summarize.by.length === 0
  const { summarize: _old, sort, take, ...rest } = builder
  const next: Builder = empty ? rest : { ...rest, summarize }
  if (take !== undefined && empty === !builder.summarize) next.take = take
  const columns = empty ? null : summarizeColumns(summarize)
  const kept = (sort ?? []).filter(k => (columns === null ? !builder.summarize : columns.includes(k.column)))
  if (kept.length > 0) next.sort = kept
  return next
}

export function setSort(builder: Builder, sort: SortKey[]): Builder {
  const { sort: _old, ...rest } = builder
  return sort.length > 0 ? { ...rest, sort } : rest
}

export function setTake(builder: Builder, take: number | null): Builder {
  const { take: _old, ...rest } = builder
  return take === null ? rest : { ...rest, take }
}

export function removeFilter(builder: Builder, index: number): Builder {
  return { ...builder, filters: builder.filters.filter((_, i) => i !== index) }
}

export function search(builder: Builder, text: string): Builder {
  const { searchFilter: _old, ...rest } = builder
  return { ...rest, search: text }
}

export function searchByFilter(builder: Builder, name: string): Builder {
  return { ...builder, search: '', searchFilter: name }
}

export function showOnly(builder: Builder, field: string, value: ChipValue): Builder {
  const kept = builder.filters.filter(f => f.field !== field || (f.op === '!=' && f.value !== value))
  return { ...builder, filters: [...kept, { field, op: '==', value }] }
}

export function hide(builder: Builder, field: string, value: ChipValue): Builder {
  const kept = builder.filters.filter(f => f.field !== field || f.value !== value)
  return { ...builder, filters: [...kept, { field, op: '!=', value }] }
}

export function addFilter(builder: Builder, chip: Chip): Builder {
  if (chip.op === '==' && canFilter(chip.value)) return showOnly(builder, chip.field, chip.value)
  if (chip.op === '!=' && canFilter(chip.value)) return hide(builder, chip.field, chip.value)
  const same = (f: Chip) => f.field === chip.field && f.op === chip.op && JSON.stringify(f.value) === JSON.stringify(chip.value)
  return builder.filters.some(same) ? builder : { ...builder, filters: [...builder.filters, chip] }
}

const NEW_SUMMARIZE: Summarize = { aggregates: [], by: [{ field: 'time', bin: 'auto' }] }

export function addAggregate(builder: Builder, aggregate: Aggregate): Builder {
  const summarize = builder.summarize ?? NEW_SUMMARIZE
  return setSummarize(builder, { ...summarize, aggregates: [...summarize.aggregates, aggregate] })
}

export function removeAggregate(builder: Builder, index: number): Builder {
  const summarize = builder.summarize
  if (!summarize) return builder
  const aggregates = summarize.aggregates.filter((_, i) => i !== index)
  const by = aggregates.length === 0 ? summarize.by.filter(g => g.bin !== 'auto') : summarize.by
  return setSummarize(builder, { aggregates, by })
}

export function groupBy(builder: Builder, field: string): Builder {
  const summarize = builder.summarize ?? NEW_SUMMARIZE
  const by = summarize.by.some(g => g.field === field && !g.bin) ? summarize.by : [...summarize.by, { field }]
  const aggregates: Aggregate[] = summarize.aggregates.length > 0 ? summarize.aggregates : [{ fn: 'count' }]
  return setSummarize(builder, { aggregates, by })
}

export function chartField(builder: Builder, field: string, numeric: boolean): Builder {
  const time: Group = { field: 'time', bin: 'auto' }
  return setSummarize(setTake(builder, null), numeric
    ? { aggregates: [{ fn: 'avg', field }], by: [time] }
    : { aggregates: [{ fn: 'count' }], by: [{ field }, time] })
}

export function canFilter(value: unknown): value is ChipValue {
  return typeof value === 'string' || typeof value === 'boolean' || (typeof value === 'number' && Number.isFinite(value))
}

const RESERVED = new Set(['and', 'or', 'not', 'true', 'false'])
const PLAIN_PART = /^[A-Za-z_][A-Za-z0-9_$]*$/

export function nameText(name: string): string {
  const plain = name.split('.').every(part => PLAIN_PART.test(part) && !RESERVED.has(part))
  return plain ? name : `['${escape(name).replaceAll("'", "\\'")}']`
}

export function valueText(value: ChipValue): string {
  return typeof value === 'string' ? stringText(value) : String(value)
}

function listOf(value: ChipValue | ChipValue[] | null): ChipValue[] {
  if (value === null) return []
  return Array.isArray(value) ? value : [value]
}

export function parseValue(text: string): ChipValue {
  const trimmed = text.trim()
  const quoted = /^"(.*)"$/s.exec(trimmed) ?? /^'(.*)'$/s.exec(trimmed)
  if (quoted) return quoted[1]
  if (trimmed === 'true' || trimmed === 'false') return trimmed === 'true'
  if (trimmed !== '' && Number.isFinite(Number(trimmed))) return Number(trimmed)
  return text
}

export function editableText(value: ChipValue): string {
  if (typeof value !== 'string') return String(value)
  return parseValue(value) === value ? value : `"${value}"`
}

function stringText(text: string): string {
  return `"${escape(text).replaceAll('"', '\\"')}"`
}

function escape(text: string): string {
  return text.replaceAll('\\', '\\\\').replaceAll('\n', '\\n').replaceAll('\t', '\\t').replaceAll('\r', '\\r')
}
