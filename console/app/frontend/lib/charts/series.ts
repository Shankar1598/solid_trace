import type { Agg, LogTable, LogTotals } from '@/lib/logs/table'

export const MAX_SERIES = 8
export const MAX_BARS = 50
const MAX_FILLED_BINS = 10_000

const ZERO_WHEN_EMPTY: ReadonlySet<Agg> = new Set(['count', 'countif', 'dcount', 'sum', 'rate', 'peak_rate'])
const ADDS_UP: ReadonlySet<Agg> = new Set(['count', 'countif', 'sum', 'rate'])

const LEVEL_ORDER = ['fatal', 'error', 'warn', 'info', 'debug', 'trace'] as const

export type SplitValue = string | number | boolean | null

export interface Series {
  key: string
  name: string
  label: string
  column: string
  split: { field: string; value: SplitValue }[]
  agg: Agg | null
  id: string
  slot: number | null
  shade: number | null
  color: string
  total: number
}

export interface LegendEntry {
  id: string
  name: string
  color: string
}

export interface Panel {
  columns: string[]
  keys: string[]
  stacked: boolean
}

export type ChartPoint = { x: number | string } & { [key: string]: number | string | null }

interface SeriesSet {
  series: Series[]
  points: ChartPoint[]
  omitted: number
  omittedColumns: number
  byPeak: boolean
  empty: string[]
  panels: Panel[]
  legend: LegendEntry[]
  cutAt: number | null
}

export type ChartModel =
  | { kind: 'none' }
  | { kind: 'stat'; name: string; value: number | null }
  | ({
    kind: 'time'
    binSeconds: number
    from: Date
    to: Date
    partial: number[]
  } & SeriesSet)
  | ({ kind: 'bars'; category: string; omittedCategories: number } & SeriesSet)

export type SeriesChartModel = Extract<ChartModel, { kind: 'time' | 'bars' }>
type TimeChartModel = Extract<ChartModel, { kind: 'time' }>

export type ChartForm = 'line' | 'area' | 'bars' | 'stat'

export function formsOf(model: ChartModel): ChartForm[] {
  switch (model.kind) {
    case 'time': return ['line', 'area', 'bars']
    case 'bars': return ['bars']
    case 'stat': return ['stat']
    case 'none': return []
  }
}

export function formFor(model: ChartModel, wanted: ChartForm | 'auto' | 'table'): ChartForm | null {
  const forms = formsOf(model)
  if (wanted === 'table' || forms.length === 0) return null
  return forms.includes(wanted as ChartForm) ? (wanted as ChartForm) : forms[0]
}

export function binsTime(query: string): boolean {
  const at = query.lastIndexOf('summarize')
  return at >= 0 && /\bbin(_auto)?\s*\(\s*time\b/.test(query.slice(at))
}

export function chartOf(table: LogTable, { unit }: { unit?: string } = {}): ChartModel {
  const { columns, rows } = table
  if (rows.length === 1 && columns.length === 1 && columns[0].type === 'number') {
    return { kind: 'stat', name: columns[0].name, value: numberOf(rows[0][0]) }
  }

  const binAt = columns.findIndex(c => c.type === 'datetime' && c.bin_seconds)
  const roles = rolesOf(table, binAt)
  if (!roles) return { kind: 'none' }
  const { measures, splits } = roles
  if (measures.length === 0) return { kind: 'none' }
  if (rows.length === 0 && !(binAt >= 0 && zeroWhenEmpty(table, measures, splits))) return { kind: 'none' }

  if (binAt >= 0) {
    const binSeconds = columns[binAt].bin_seconds!
    const step = binSeconds * 1000
    const filled = table.fill_gaps === true
    const pivot = pivotRows(table, i => {
      const time = rows[i][binAt]
      return typeof time === 'string' ? new Date(time).getTime() : null
    }, measures, splits)
    if (!pivot) return { kind: 'none' }
    const { reported, ...drawn } = keepSeries(pivot, table, measures, splits, filled, unit)
    if (drawn.series.length === 0) return { kind: 'none' }
    const times = [...pivot.xs.keys()].map(Number).sort((a, b) => a - b)
    const from = table.from ? new Date(table.from) : new Date(times[0])
    const end = times.length > 0 ? times[times.length - 1] + step : 0
    const to = new Date(Math.min(table.to ? Date.parse(table.to) : end, table.truncated ? end : Infinity))
    if (filled) layBins(drawn, step, Math.floor(from.getTime() / step) * step, Math.ceil(to.getTime() / step) * step - step, true)
    else if (times.length > 0) layBins(drawn, step, times[0], times[times.length - 1], false)
    drawn.points.sort((a, b) => (a.x as number) - (b.x as number))
    if (filled) joinRhythms(drawn, reported, step)
    const edges = [drawn.points[0]?.x as number, drawn.points[drawn.points.length - 1]?.x as number]
    const partial = [...new Set(edges)].filter(x => x !== undefined && (x < from.getTime() || x + step > to.getTime()))
    return { kind: 'time', binSeconds, from, to, partial, ...drawn }
  }

  if (!columns.some(c => c.agg) || splits.length === 0) return { kind: 'none' }
  const [category, ...rest] = splits
  const pivot = pivotRows(table, i => splitName(columns[category].name, cell(rows[i][category])), measures, rest)
  if (!pivot) return { kind: 'none' }
  const { reported: _, ...drawn } = keepSeries(pivot, table, measures, rest, false, unit)
  if (drawn.series.length === 0) return { kind: 'none' }
  const omittedCategories = Math.max(0, drawn.points.length - MAX_BARS)
  const sum = (p: ChartPoint) => drawn.series.reduce((s, series) => s + (typeof p[series.key] === 'number' ? (p[series.key] as number) : 0), 0)
  const byTotal = [...drawn.points].sort((a, b) => sum(b) - sum(a)).slice(0, MAX_BARS)
  const natural = naturalOrder(table, category)
  drawn.points = natural ? byTotal.sort((a, b) => natural(a.x as string) - natural(b.x as string)) : byTotal
  return { kind: 'bars', category: columns[category].name, omittedCategories, ...drawn }
}

function naturalOrder({ columns, rows }: LogTable, category: number): ((name: string) => number) | null {
  const field = columns[category].name
  const values = rows.map(row => cell(row[category]))
  const place = new Map<string, number>()
  if (field === 'level' && values.every(v => v === null || LEVEL_ORDER.includes(v as never))) {
    for (const v of values) place.set(splitName(field, v), v === null ? LEVEL_ORDER.length : LEVEL_ORDER.indexOf(v as never))
  } else if (values.every(v => v === null || typeof v === 'number')) {
    for (const v of values) place.set(splitName(field, v), v === null ? Infinity : (v as number))
  } else {
    return null
  }
  return name => place.get(name) ?? Infinity
}

function rolesOf({ columns, rows }: LogTable, binAt: number): { measures: number[]; splits: number[] } | null {
  const firstAgg = columns.findIndex(c => c.agg)
  const measures: number[] = []
  const splits: number[] = []
  for (let i = 0; i < columns.length; i++) {
    if (i === binAt) continue
    const { type, agg } = columns[i]
    if (type === 'number' && (firstAgg === -1 || agg || i > firstAgg)) measures.push(i)
    else if (type === 'number' || type === 'string' || type === 'bool') splits.push(i)
    else if (type === 'dynamic' && rows.every(row => row[i] === null || row[i] === undefined || cell(row[i]) !== null)) splits.push(i)
    else return null
  }
  return { measures, splits }
}

interface Pivot {
  xs: Map<number | string, Map<string, number | null>>
  combos: Map<string, SplitValue[]>
}

function pivotRows(
  table: LogTable, xOf: (row: number) => number | string | null, measures: number[], splits: number[],
): Pivot | null {
  const xs: Pivot['xs'] = new Map()
  const combos: Pivot['combos'] = new Map(splits.length === 0 ? [['[]', []]] : [])
  for (let i = 0; i < table.rows.length; i++) {
    const x = xOf(i)
    if (x === null || (typeof x === 'number' && isNaN(x))) continue
    const values = splits.map(s => cell(table.rows[i][s]))
    const combo = JSON.stringify(values)
    if (!combos.has(combo)) combos.set(combo, values)
    let at = xs.get(x)
    if (!at) xs.set(x, (at = new Map()))
    for (const m of measures) {
      const key = `${combo}\u0000${m}`
      if (at.has(key)) return null
      at.set(key, numberOf(table.rows[i][m]))
    }
  }
  return { xs, combos }
}

function keepSeries(
  pivot: Pivot, { columns, rows, truncated }: LogTable, measures: number[], splits: number[], filled: boolean, unit: string | undefined,
): SeriesSet & { reported: Map<string, Set<number | string>> } {
  const drawn = measures.slice(0, MAX_SERIES)
  const source = (combo: string, m: number) => `${combo}\u0000${m}`
  const totals = new Map<string, number>()
  const peaks = new Map<string, number>()
  const valued = new Set<string>()
  for (const at of pivot.xs.values()) {
    for (const [key, value] of at) {
      totals.set(key, (totals.get(key) ?? 0) + (value ?? 0))
      if (value === null) continue
      valued.add(key)
      peaks.set(key, Math.max(peaks.get(key) ?? value, value))
    }
  }
  const hasValues = (combo: string, m: number) => rows.length === 0 || valued.has(source(combo, m))
  const nameOf = (combo: string, m: number) => {
    const parts = splits.map((s, k) => splitName(columns[s].name, pivot.combos.get(combo)![k]))
    if (drawn.length > 1 || parts.length === 0) parts.push(columns[m].name)
    return parts.join(' · ')
  }

  const order = [...pivot.combos.keys()]
  const levelOf = (combo: string) => pivot.combos.get(combo)![0]
  const levels = splits.length === 1 && columns[splits[0]].name === 'level' && drawn.length === 1 &&
    order.every(combo => levelOf(combo) === null || LEVEL_ORDER.includes(levelOf(combo) as never))
  const agg = columns[drawn[0]].agg
  const byPeak = !levels && !(agg && ADDS_UP.has(agg))
  const rank = (combo: string) => {
    if (!levels) return -((byPeak ? peaks : totals).get(source(combo, drawn[0])) ?? 0)
    const level = levelOf(combo)
    return level === null ? LEVEL_ORDER.length : LEVEL_ORDER.indexOf(level as never)
  }

  const units = unit ? [drawn] : groupBy(drawn, m => unitOf(columns[m].name, columns[m].agg))
  const byCombo = splits.length > 0 && units.every(group => group.length === 1)
  const shaded = !byCombo && splits.length > 0 && drawn.length > 1
  const empty = order.flatMap(combo => drawn.filter(m => !hasValues(combo, m)).map(m => nameOf(combo, m)))
  const ranks = new Map(order.map(combo => [combo, rank(combo)]))
  const kept = order
    .filter(combo => drawn.some(m => hasValues(combo, m)))
    .sort((a, b) => ranks.get(a)! - ranks.get(b)!)
    .slice(0, byCombo ? MAX_SERIES : Math.max(1, Math.floor(MAX_SERIES / drawn.length)))

  const series: (Series & { source: string })[] = []
  const slots = new Map<string, number>()
  for (const [place, combo] of kept.entries()) {
    const values = pivot.combos.get(combo)!
    const split = splits.map((s, k) => ({ field: columns[s].name, value: values[k] }))
    for (const m of drawn.filter(m => hasValues(combo, m))) {
      const id = JSON.stringify(byCombo ? split : [split, columns[m].name])
      if (!slots.has(id)) slots.set(id, slots.size + 1)
      const slot = levels ? null : shaded ? drawn.indexOf(m) + 1 : slots.get(id)!
      const shade = shaded ? place + 1 : null
      series.push({
        key: `s${series.length}`,
        name: byCombo ? split.map(({ field, value }) => splitName(field, value)).join(' · ') : nameOf(combo, m),
        label: nameOf(combo, m),
        column: columns[m].name,
        split,
        agg: columns[m].agg ?? null,
        id,
        slot,
        shade,
        color: slot === null ? `var(--chart-level-${levelOf(combo) ?? 'none'})` : colorOf(slot, shade),
        total: totals.get(source(combo, m)) ?? 0,
        source: source(combo, m),
      })
    }
  }

  const points: ChartPoint[] = [...pivot.xs].map(([x, at]) => {
    const point: ChartPoint = { x }
    for (const s of series) point[s.key] = at.has(s.source) ? at.get(s.source)! : emptyValue(s, filled)
    return point
  })
  const reported = new Map(series.map(s => [s.key, new Set([...pivot.xs].filter(([, at]) => at.has(s.source)).map(([x]) => x))]))

  const panels = units.map((group): Panel => {
    const agg = group.length === 1 ? columns[group[0]].agg : undefined
    const names = group.map(m => columns[m].name)
    return {
      columns: names,
      keys: series.filter(s => names.includes(s.column)).map(s => s.key),
      stacked: agg !== undefined && ADDS_UP.has(agg),
    }
  }).filter(panel => panel.keys.length > 0)

  const drawnSeries = series.map(({ source: _, ...s }) => s)
  return {
    series: drawnSeries,
    points,
    omitted: pivot.combos.size * measures.length - series.length - empty.length,
    omittedColumns: measures.length - drawn.length,
    byPeak,
    empty,
    panels,
    legend: legendOf(drawnSeries),
    cutAt: truncated ? rows.length : null,
    reported,
  }
}

function legendOf(series: Series[]): LegendEntry[] {
  const entries = new Map<string, LegendEntry>()
  for (const s of series) if (!entries.has(s.id)) entries.set(s.id, { id: s.id, name: s.name, color: s.color })
  return [...entries.values()]
}

function colorOf(slot: number, shade: number | null): string {
  return shade === null || shade === 1 ? `var(--chart-${slot})` : `var(--chart-${slot}-${shade})`
}

function unitOf(name: string, agg: Agg | undefined): string {
  if (agg === 'count' || agg === 'countif') return 'count'
  if (agg === 'rate' || agg === 'peak_rate') return 'per second'
  const named = /^(avg|min|max|percentile)_(.+?)(_\d+(?:\.\d+)?)?$/.exec(name)
  return named && named[1] === agg ? `field ${named[2]}` : `column ${name}`
}

function groupBy<T>(items: T[], keyOf: (item: T) => string): T[][] {
  const groups = new Map<string, T[]>()
  for (const item of items) {
    const key = keyOf(item)
    groups.set(key, [...(groups.get(key) ?? []), item])
  }
  return [...groups.values()]
}

export function keepColors(model: ChartModel, slots: ReadonlyMap<string, number>): { model: ChartModel; slots: Map<string, number> } {
  if (model.kind !== 'time' && model.kind !== 'bars') return { model, slots: new Map(slots) }
  const coloured = model.series.filter(s => s.slot !== null)
  if (coloured.length === 0) return { model, slots: new Map(slots) }
  const hueOf = (s: Series) => (s.shade === null ? s.id : JSON.stringify([[], s.column]))
  const next = keepSlots(coloured.map(hueOf), slots)
  const shaded = coloured.filter(s => s.shade !== null)
  for (const column of new Set(shaded.map(s => s.column))) {
    for (const [id, shade] of keepSlots(shaded.filter(s => s.column === column).map(s => s.id), slots)) next.set(id, shade)
  }
  const series = model.series.map(s => {
    if (s.slot === null) return s
    const slot = next.get(hueOf(s))!
    const shade = s.shade === null ? null : next.get(s.id)!
    return { ...s, slot, shade, color: colorOf(slot, shade) }
  })
  return { model: { ...model, series, legend: legendOf(series) }, slots: next }
}

function keepSlots(keys: string[], slots: ReadonlyMap<string, number>): Map<string, number> {
  const kept = new Map<string, number>()
  for (const key of keys) if (slots.has(key)) kept.set(key, slots.get(key)!)
  const taken = new Set(kept.values())
  for (const key of keys) {
    if (kept.has(key)) continue
    let slot = 1
    while (taken.has(slot)) slot++
    kept.set(key, slot)
    taken.add(slot)
  }
  return kept
}

export function totalsColors(model: ChartModel, totals: LogTotals): (string | null)[] {
  const none = totals.rows.map(() => null)
  if (model.kind !== 'time' || model.series.length === 0) return none
  const fields = model.series[0].split.map(({ field }) => field)
  if (fields.length === 0 || model.series.some(s => s.id !== JSON.stringify(s.split))) return none
  const at = fields.map(field => totals.columns.findIndex(c => c.name === field))
  if (at.includes(-1)) return none
  const colors = new Map(model.series.map(s => [s.id, s.color]))
  return totals.rows.map(row => colors.get(JSON.stringify(fields.map((field, k) => ({ field, value: cell(row[at[k]]) })))) ?? null)
}

export function keepHidden(model: ChartModel, hidden: ReadonlySet<string>): Set<string> {
  if (model.kind !== 'time' && model.kind !== 'bars') return new Set()
  const ids = model.legend.map(e => e.id)
  const kept = new Set(ids.filter(id => hidden.has(id)))
  return kept.size < ids.length ? kept : new Set()
}

function fadesPartial(model: TimeChartModel): boolean {
  return model.partial.length > 0 && model.partial.length * 3 <= model.points.length
}

export function fadedSpans(model: SeriesChartModel, form: ChartForm): [number, number][] {
  if (model.kind !== 'time' || !fadesPartial(model)) return []
  const step = model.binSeconds * 1000
  const from = model.from.getTime()
  return model.partial.map(x => {
    if (form === 'bars') return [x, x + step]
    return x < from ? [x, x + step / 2] : [x - step / 2, x + step]
  })
}

function layBins(drawn: SeriesSet, step: number, first: number, last: number, filled: boolean) {
  const have = new Set(drawn.points.map(p => p.x as number))
  const missing: number[] = []
  if ((last - first) / step <= MAX_FILLED_BINS) {
    for (let x = first; x <= last; x += step) if (!have.has(x)) missing.push(x)
  } else {
    const xs = [...have].sort((a, b) => a - b)
    const ends = filled ? [first - step, ...xs, last + step] : xs
    for (let i = 1; i < ends.length; i++) {
      const [a, b] = [ends[i - 1], ends[i]]
      if (b - a <= step) continue
      missing.push(a + step)
      if (b - step > a + step) missing.push(b - step)
    }
  }
  for (const x of missing) {
    const point: ChartPoint = { x }
    for (const s of drawn.series) point[s.key] = emptyValue(s, filled)
    drawn.points.push(point)
  }
}

function joinRhythms(drawn: SeriesSet, reported: Map<string, Set<number | string>>, step: number) {
  for (const s of drawn.series) {
    if (!s.agg || !ZERO_WHEN_EMPTY.has(s.agg)) continue
    const rows = drawn.points.map(p => p.x as number).filter(x => reported.get(s.key)!.has(x))
    const usual = rhythmOf(rows.slice(1).map((x, i) => Math.round((x - rows[i]) / step)))
    if (usual < 2) continue
    let next = 0
    for (const p of drawn.points) {
      const x = p.x as number
      while (next < rows.length && rows[next] < x) next++
      if (rows[next] === x) continue
      const [before, after] = [rows[next - 1], rows[next]]
      const joined = before !== undefined && after !== undefined
        ? (after - before) / step < 2 * usual
        : (before === undefined ? after - x : x - before) / step < usual
      if (joined) p[s.key] = null
    }
  }
}

function rhythmOf(spacings: number[]): number {
  if (spacings.length < 4) return 1
  const counts = new Map<number, number>()
  for (const d of spacings) counts.set(d, (counts.get(d) ?? 0) + 1)
  const [usual, times] = [...counts].reduce((a, b) => (b[1] > a[1] ? b : a))
  return times * 2 >= spacings.length ? usual : 1
}

function zeroWhenEmpty(table: LogTable, measures: number[], splits: number[]): boolean {
  return table.fill_gaps === true && !!table.from && !!table.to && splits.length === 0 &&
    measures.every(m => ZERO_WHEN_EMPTY.has(table.columns[m].agg as Agg))
}

function emptyValue(series: Series, filled: boolean): number | null {
  return filled && series.agg && ZERO_WHEN_EMPTY.has(series.agg) ? 0 : null
}

function splitName(field: string, value: SplitValue): string {
  if (value === null) return field === 'level' ? 'no Level' : `no ${field}`
  return String(value)
}

function cell(value: unknown): SplitValue {
  return typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean' ? value : null
}

function numberOf(value: unknown): number | null {
  if (typeof value === 'number') return Number.isFinite(value) ? value : null
  if (typeof value === 'string' && value.trim() !== '' && Number.isFinite(Number(value))) return Number(value)
  return null
}

export interface LegendNote {
  text: string
  why: string
}

export function legendNotes(model: SeriesChartModel): LegendNote[] {
  const notes: LegendNote[] = []
  if (model.omitted > 0) {
    const columns = [...new Set(model.series.map(s => s.column))]
    const fields = model.series[0].split.map(f => f.field)
    const why: string[] = []
    if (fields.length > 0) {
      const kept = new Set(model.series.map(s => JSON.stringify(s.split))).size
      const each = columns.length > 1 ? `, each with its ${columns.length} number columns` : ''
      why.push(`Only the ${kept} ${fields.join(' and ')} ${kept === 1 ? 'value' : 'values'} with the largest ${columns[0]} ${model.byPeak ? 'peaks' : 'totals'} are drawn${each}.`)
    }
    if (model.omittedColumns > 0) why.push(`Only the first ${columns.length} number columns are drawn.`)
    notes.push({ text: `${model.omitted.toLocaleString()} more not shown`, why: why.join(' ') })
  }
  if (model.kind === 'bars' && model.omittedCategories > 0) {
    const all = model.points.length + model.omittedCategories
    notes.push({
      text: `the top ${model.points.length} of ${all.toLocaleString()} ${model.category} values`,
      why: `Only the ${model.points.length} bars with the largest totals are drawn.`,
    })
  }
  if (model.empty.length > 0) {
    const n = model.empty.length
    const names = n > 4 ? `${model.empty.slice(0, 3).join(', ')} and ${n - 3} more` : listOf(model.empty)
    const where = model.kind === 'time' ? 'in any bin' : `for any ${model.category}`
    notes.push({ text: `${n} with no values`, why: `${names} ${n === 1 ? 'has' : 'have'} no value ${where}, so ${n === 1 ? 'it is' : 'they are'} not drawn.` })
  }
  if (model.cutAt !== null) {
    const rows = model.cutAt.toLocaleString()
    const lost = model.kind === 'time' ? 'its later bins are missing, and ' : ''
    notes.push({ text: `drawn from the first ${rows} rows`, why: `The table was cut at ${rows} rows, so ${lost}the ${model.kind === 'time' && model.byPeak ? 'peaks' : 'totals'} that rank what is drawn count only those rows.` })
  }
  if (model.kind === 'time' && model.partial.length > 0 && !fadesPartial(model)) notes.push(partialNote(model))
  return notes
}

function partialNote(model: TimeChartModel): LegendNote {
  const step = model.binSeconds * 1000
  const first = model.points[0].x as number
  const last = model.points[model.points.length - 1].x as number
  const starts = model.partial.includes(first) && first < model.from.getTime()
  const ends = model.partial.includes(last) && last + step > model.to.getTime()
  if (starts && ends && first !== last) {
    return {
      text: 'first and last bins partial',
      why: 'The range starts partway into the first bin and ends partway into the last, so they count only part of their time.',
    }
  }
  if (starts && ends) return { text: 'its one bin partial', why: 'The range starts and ends partway into its one bin, so it counts only part of its time.' }
  return starts
    ? { text: 'first bin partial', why: 'The range starts partway into the first bin, so it counts only part of its time.' }
    : { text: 'last bin partial', why: 'The range ends partway into the last bin, so it counts only part of its time.' }
}

function listOf(names: string[]): string {
  return names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}
