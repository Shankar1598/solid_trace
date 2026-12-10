import { useCallback, useId, useMemo, useState } from 'react'
import { format } from 'date-fns'
import { Area, AreaChart, Bar, BarChart, CartesianGrid, LabelList, Line, LineChart, ReferenceArea, ReferenceLine, XAxis, YAxis } from 'recharts'
import type { LabelListEntry, MouseHandlerDataParam } from 'recharts'
import { ChartContainer, ChartTooltip, ChartTooltipContent, type ChartConfig } from '@/components/ui/chart'
import {
  chartOf, fadedSpans, formFor, keepColors, keepHidden, legendNotes,
  type ChartForm, type ChartPoint, type Series, type SeriesChartModel, type SplitValue,
} from '@/lib/charts/series'
import {
  CHAR_PX, LABEL_PAD_PX, nameChars, optionsText, shortName, statText, tickLabel, ticksInside, timePattern, timeTicks, valueText, valueTicks, withUnit,
  type ValueOptions,
} from '@/lib/charts/axis'
import { binSize, binSpan } from '@/lib/charts/bins'
import { thresholdMarks, thresholdReach, type Threshold } from '@/lib/charts/thresholds'
import type { AbsoluteRange } from '@/lib/logs/explorerState'
import { zoomRange } from '@/lib/logs/histogram'
import type { LogTable } from '@/lib/logs/table'
import { cn } from '@/lib/utils'
import { useHoverTime } from './hoverTime'

export interface ColorSlots {
  current: ReadonlyMap<string, number>
}

export interface HiddenSeries {
  current: ReadonlySet<string>
}

interface QueryChartProps {
  table: LogTable
  form?: ChartForm
  onZoom?: (range: AbsoluteRange) => void
  actions?: React.ReactNode
  colors?: ColorSlots
  hidden?: HiddenSeries
  legendValue?: (field: string, value: SplitValue) => React.ReactNode
  options?: ChartOptions
  statName?: boolean
  thresholds?: readonly Threshold[]
  fill?: boolean
  className?: string
}

export interface ChartOptions extends ValueOptions {
  stacked?: boolean
}

const TIME_TICKS = 6
const UPRIGHT_BARS = 8
const UPRIGHT_NAME = 12
const BAND_PX = 20
const TIP_GAP_PX = 4
const PLOT_RIGHT_PX = 12
const RIGHT_DASH = '5 3'

export function QueryChart({ table, form, onZoom, actions, colors, hidden, legendValue, options, statName = true, thresholds, fill = false, className }: QueryChartProps) {
  const model = useMemo(() => {
    const made = chartOf(table, { unit: options?.unit })
    if (!colors) return made
    const kept = keepColors(made, colors.current)
    colors.current = kept.slots
    return kept.model
  }, [table, colors, options?.unit])
  const hiddenNow = useMemo(() => {
    const kept = keepHidden(model, hidden?.current ?? new Set())
    if (hidden && (model.kind === 'time' || model.kind === 'bars')) hidden.current = kept
    return kept
  }, [model, hidden])
  const drawn = formFor(model, form ?? 'auto')
  if (model.kind === 'none' || drawn === null) return null
  if (model.kind === 'stat') {
    return (
      <div className={cn('flex items-start justify-between gap-3 px-3 py-2', className)}>
        <StatTile name={statName ? model.name : null} value={model.value} options={options} />
        {actions}
      </div>
    )
  }
  return (
    <SeriesChart
      key={tableKey(table)}
      model={model}
      form={drawn}
      initialHidden={hiddenNow}
      onHidden={hidden && (ids => { hidden.current = ids })}
      onZoom={onZoom}
      actions={actions}
      legendValue={legendValue}
      options={options}
      thresholds={thresholds}
      fill={fill}
      className={className}
    />
  )
}

function StatTile({ name, value, options }: { name: string | null; value: number | null; options?: ValueOptions }) {
  return (
    <div className="min-w-0" data-chart-stat>
      {name !== null && <div className="truncate font-mono text-[11px] text-muted-foreground">{name}</div>}
      <div className="truncate font-mono text-3xl font-semibold leading-tight text-foreground tabular-nums" title={value === null ? undefined : String(value)}>
        {value === null ? '—' : optionsText(value, options ?? {}, statText)}
      </div>
    </div>
  )
}

type Drag = { start: number; end: number }

function SeriesChart({ model, form, initialHidden, onHidden, onZoom, actions, legendValue, options, thresholds = [], fill, className }: {
  model: SeriesChartModel
  form: ChartForm
  initialHidden: ReadonlySet<string>
  onHidden?: (ids: ReadonlySet<string>) => void
  onZoom?: QueryChartProps['onZoom']
  actions?: React.ReactNode
  legendValue?: QueryChartProps['legendValue']
  options?: ChartOptions
  thresholds?: readonly Threshold[]
  fill: boolean
  className?: string
}) {
  const [hidden, setHidden] = useState<ReadonlySet<string>>(initialHidden)
  const [drag, setDrag] = useState<Drag | null>(null)
  const [measure, width] = useWidth()
  const [markedTime, setHoverTime] = useHoverTime(useId())
  const config = useMemo<ChartConfig>(
    () => Object.fromEntries(model.series.map(s => [s.key, { label: s.label, color: s.color }])),
    [model],
  )
  const toggle = (id: string) => {
    const next = new Set(hidden)
    if (!next.delete(id)) next.add(id)
    setHidden(next)
    onHidden?.(next)
  }

  const time = model.kind === 'time' ? model : null
  const levels = model.series.some(s => s.slot === null)
  const binMs = time ? time.binSeconds * 1000 : 0
  const data = useMemo<ChartPoint[]>(
    () => (time && form === 'bars' ? model.points.map(p => ({ ...p, x: (p.x as number) + binMs / 2, start: p.x })) : model.points),
    [model, form],
  )
  const domain: [number, number] | undefined = time && model.points.length > 0
    ? [Math.min(model.points[0].x as number, time.from.getTime()), Math.max((model.points.at(-1)!.x as number) + (form === 'bars' ? binMs : 0), time.to.getTime())]
    : undefined
  const pattern = time ? timePattern(time.binSeconds, time) : ''

  const names = model.kind === 'bars' ? model.points.map(p => String(p.x)) : []
  const across = names.length > UPRIGHT_BARS || names.some(n => n.length > UPRIGHT_NAME)
  const chars = Math.min(nameChars(width), Math.max(0, ...names.map(n => [...n].length)))
  const nameWidth = chars * CHAR_PX + LABEL_PAD_PX

  const twoAxes = model.panels.length === 2 && form !== 'bars' && !across
  const several = model.panels.length > 1 && !twoAxes
  const panels = model.panels.map((panel, i) => {
    const series = model.series.filter(s => panel.keys.includes(s.key))
    const visible = series.filter(s => !hidden.has(s.id))
    const stacked = panel.stacked && form !== 'line' && options?.stacked !== false
    const [low, high] = extent(model.points, visible, stacked)
    const reach = twoAxes && i > 0 ? [low, high] : thresholdReach([low, high], thresholds)
    const values = valueTicks(reach[0], reach[1], several ? 3 : 5)
    const tick = tickLabel(values.step)
    const tips = across && (stacked || visible.length === 1)
    const tipWidth = tips ? Math.max(0, ...model.points.map(p => tipText(p, visible).length)) * CHAR_PX + TIP_GAP_PX : 0
    const label = (t: number) => withUnit(tick(t), options?.unit)
    const axisWidth = Math.max(...values.ticks.map(t => label(t).length)) * CHAR_PX + LABEL_PAD_PX
    return { panel, series, visible, stacked, values, label, axisWidth, tips, tipWidth }
  })
  const valueWidth = twoAxes ? panels[0].axisWidth : Math.max(...panels.map(p => p.axisWidth))
  const rightWidth = twoAxes && panels[1].visible.length > 0 ? panels[1].axisWidth : 0
  const views = twoAxes ? [panels] : panels.map(p => [p])
  const timeTickList = time ? timeTicks(time.from.getTime(), time.to.getTime(), TIME_TICKS) : []
  const timeLabels = time && domain && timeTickList.length > 0
    ? ticksInside(timeTickList, domain, [valueWidth, width - (twoAxes ? rightWidth : PLOT_RIGHT_PX)], width, (format(new Date(timeTickList[0]), pattern).length * CHAR_PX) / 2)
    : timeTickList

  const index = (state: MouseHandlerDataParam) => {
    const i = Number(state.activeTooltipIndex)
    return Number.isInteger(i) && i >= 0 && i < model.points.length ? i : null
  }
  const zooms = time !== null && onZoom !== undefined
  const zoomEvents = zooms ? {
    onMouseDown: (state: MouseHandlerDataParam) => {
      const i = index(state)
      if (i !== null) setDrag({ start: i, end: i })
    },
    onMouseMove: (state: MouseHandlerDataParam) => {
      const i = index(state)
      if (drag && i !== null && i !== drag.end) setDrag({ ...drag, end: i })
    },
    onMouseUp: () => {
      if (!drag) return
      setDrag(null)
      if (drag.start === drag.end) return
      const buckets = model.points.map(p => ({ time: new Date(p.x as number).toISOString() }))
      onZoom(zoomRange({ bucket_seconds: time.binSeconds, buckets }, time, drag.start, drag.end))
    },
    onMouseLeave: () => setDrag(null),
  } : {}
  const events = time ? {
    ...zoomEvents,
    onMouseMove: (state: MouseHandlerDataParam) => {
      zoomEvents.onMouseMove?.(state)
      const i = index(state)
      setHoverTime(i === null ? null : data[i].x as number)
    },
    onMouseLeave: () => {
      zoomEvents.onMouseLeave?.()
      setHoverTime(null)
    },
  } : zoomEvents
  const dragArea = drag && time && drag.start !== drag.end ? (() => {
    const low = model.points[Math.min(drag.start, drag.end)].x as number
    const high = (model.points[Math.max(drag.start, drag.end)].x as number) + binMs
    return <ReferenceArea x1={low} x2={Math.min(high, domain![1])} fill="var(--primary)" fillOpacity={0.12} stroke="none" ifOverflow="hidden" />
  })() : null
  const partialAreas = time && domain ? fadedSpans(model, form).map(([x1, x2]) => (
    <ReferenceArea
      key={x1}
      x1={Math.max(x1, domain[0])}
      x2={Math.min(x2, domain[1])}
      fill="var(--card)"
      fillOpacity={0.6}
      stroke="none"
      ifOverflow="hidden"
      zIndex={450}
    />
  )) : null

  const markedLine = time && markedTime !== null ? <ReferenceLine x={markedTime} stroke="var(--muted-foreground)" strokeDasharray="3 3" className="chart-marked-time" /> : null

  const thresholdLines = thresholdMarks(thresholds, options ?? {}).map((mark, n) => (
    <ReferenceLine
      key={`threshold-${n}`}
      {...(across ? { x: mark.value } : { y: mark.value })}
      stroke={mark.color}
      strokeDasharray="4 3"
      ifOverflow="extendDomain"
      className="chart-threshold-line"
      label={{ value: mark.label, position: across ? 'top' : 'insideTopRight', fontSize: 10, fill: mark.color }}
    />
  ))

  const fills = fill && !across
  const height = !several ? 'h-44 sm:h-56' : panels.length === 2 ? 'h-32 sm:h-40' : 'h-28 sm:h-32'
  const valueAxis = ({ values, label }: typeof panels[number], right: boolean) => (
    <YAxis
      key={right ? 'right' : 'left'}
      {...(right ? { yAxisId: 'right', orientation: 'right' as const, width: rightWidth, hide: rightWidth === 0 } : { width: valueWidth })}
      domain={values.domain}
      ticks={values.ticks}
      interval={0}
      tickLine={false}
      axisLine={false}
      tick={{ fontSize: 10 }}
      tickFormatter={label}
    />
  )

  return (
    <div ref={measure} className={cn('flex flex-col', fill && 'h-full', className)}>
      <div className="flex min-h-7 shrink-0 flex-wrap items-center gap-x-3 gap-y-1 px-3 pt-1.5" data-chart-legend>
        <Legend model={model} form={form} hidden={hidden} onToggle={toggle} legendValue={legendValue} dashed={twoAxes ? rightOnly(model, panels[1].series) : new Set()} />
        {(time || actions) && (
          <div className="ml-auto flex items-center gap-3">
            {time && <span className="font-mono text-[10px] text-muted-foreground" data-chart-bin>{binSize(time.binSeconds)} bins</span>}
            {actions}
          </div>
        )}
      </div>
      <div role="figure" aria-label={chartLabel(model, form, twoAxes)} className={cn(fills && 'flex min-h-0 flex-1 flex-col')}>
        {views.map((layers, i) => {
          const [{ panel, values, label, tips, tipWidth }] = layers
          return (
          <div key={panel.keys[0]} className={cn(fills && 'flex min-h-0 flex-1 flex-col')}>
            {several && <div className="shrink-0 truncate px-3 pt-1 font-mono text-[10px] text-muted-foreground" data-chart-panel>{panel.columns.join(', ')}</div>}
            {twoAxes && (
              <div className="flex shrink-0 justify-between gap-3 px-3 pt-1 font-mono text-[10px] text-muted-foreground">
                <span className="truncate" data-chart-axis="left">{layers[0].panel.columns.join(', ')}</span>
                <span className="flex min-w-0 items-center gap-1.5" data-chart-axis="right">
                  <span className="w-3 shrink-0 border-t-2 border-dashed border-muted-foreground" />
                  <span className="truncate">{layers[1].panel.columns.join(', ')}</span>
                </span>
              </div>
            )}
            <ChartContainer
              config={config}
              className={cn('aspect-auto w-full px-1 font-mono', fills ? 'min-h-20 flex-1' : !across && height, zooms && 'cursor-crosshair select-none')}
              style={across ? { height: names.length * BAND_PX + 32 } : undefined}
            >
              <PanelChart
                form={form}
                data={data}
                layers={layers}
                hidden={hidden}
                model={model}
                across={across}
                tipWidth={tips ? tipWidth : null}
                axisBelow={across || i === views.length - 1}
                xAxis={across ? (
                  <XAxis
                    type="number"
                    domain={values.domain}
                    ticks={values.ticks}
                    interval={0}
                    tickFormatter={label}
                    tickLine={false}
                    axisLine={{ stroke: 'var(--border)' }}
                    tick={{ fontSize: 10 }}
                  />
                ) : time ? (
                  <XAxis
                    dataKey="x"
                    type="number"
                    scale="time"
                    domain={domain}
                    ticks={timeLabels}
                    tickFormatter={x => format(new Date(x), pattern)}
                    tickLine={false}
                    axisLine={{ stroke: 'var(--border)' }}
                    minTickGap={24}
                    tick={{ fontSize: 10 }}
                    hide={i < views.length - 1}
                  />
                ) : (
                  <XAxis
                    dataKey="x"
                    type="category"
                    tickLine={false}
                    axisLine={{ stroke: 'var(--border)' }}
                    interval="preserveStartEnd"
                    minTickGap={12}
                    tick={{ fontSize: 10 }}
                    tickFormatter={(x: string) => (x.length > 14 ? `${x.slice(0, 13)}…` : x)}
                    hide={i < views.length - 1}
                  />
                )}
                yAxis={across ? (
                  <YAxis
                    type="category"
                    dataKey="x"
                    width={nameWidth}
                    interval={0}
                    tickLine={false}
                    axisLine={false}
                    tick={<NameTick chars={chars} />}
                  />
                ) : layers.map((layer, n) => valueAxis(layer, n > 0))}
                tooltip={(
                  <ChartTooltip
                    isAnimationActive={false}
                    active={drag ? false : undefined}
                    content={props => (
                      <ChartTooltipContent
                        active={props.active}
                        label={props.label}
                        payload={levels ? props.payload : [...props.payload].sort((a, b) => valueOf(b) - valueOf(a))}
                        indicator="line"
                        valueFormatter={(value: number) => optionsText(value, options ?? {})}
                        labelFormatter={(_, payload) => pointLabel(payload?.[0]?.payload?.start ?? payload?.[0]?.payload?.x)}
                      />
                    )}
                  />
                )}
                overlay={<>{partialAreas}{dragArea}{thresholdLines}{markedLine}</>}
                events={events}
              />
            </ChartContainer>
          </div>
          )
        })}
      </div>
    </div>
  )

  function pointLabel(x: unknown): string {
    if (!time) return String(x)
    const start = Number(x)
    return `${binSpan(start, time.binSeconds, time)}${time.partial.includes(start) ? ' · partial bin' : ''}`
  }
}

function valueOf(row: { value?: unknown }): number {
  return typeof row.value === 'number' ? row.value : -Number.MAX_VALUE
}

function NameTick({ x, y, payload, chars }: { x?: number; y?: number; payload?: { value: unknown }; chars: number }) {
  const name = String(payload?.value ?? '')
  return (
    <text x={x} y={y} dx={-4} dy={3} textAnchor="end" fontSize={10} className="fill-muted-foreground">
      <title>{name}</title>
      {shortName(name, chars)}
    </text>
  )
}

function valued(point: ChartPoint, series: Series[]): Series[] {
  return series.filter(s => typeof point[s.key] === 'number' && point[s.key] !== 0)
}

function tipText(point: ChartPoint, shown: Series[]): string {
  const values = valued(point, shown)
  return values.length === 0 ? '' : valueText(values.reduce((sum, s) => sum + (point[s.key] as number), 0))
}

function PanelChart({ form, data, layers, hidden, model, across, tipWidth, axisBelow, xAxis, yAxis, tooltip, overlay, events }: {
  form: ChartForm
  data: ChartPoint[]
  layers: { series: Series[]; stacked: boolean }[]
  hidden: ReadonlySet<string>
  model: SeriesChartModel
  across: boolean
  tipWidth: number | null
  axisBelow: boolean
  xAxis: React.ReactNode
  yAxis: React.ReactNode
  tooltip: React.ReactNode
  overlay: React.ReactNode
  events: object
}) {
  const series = layers.flatMap(l => l.series)
  const over = (i: number) => (i === 0 ? {} : { yAxisId: 'right', strokeDasharray: RIGHT_DASH })
  const stackOf = (i: number) => (layers[i].stacked ? `stack${i}` : undefined)
  const stack = stackOf(0)
  const shown = series.filter(s => !hidden.has(s.id))
  const tip = (s: Series) => (entry: LabelListEntry) => {
    const point = entry.payload as ChartPoint
    return valued(point, shown).at(-1)?.key === s.key ? tipText(point, shown) : undefined
  }
  const lones = new Set(series.filter(s => model.points.filter(p => p[s.key] != null).length === 1).map(s => s.key))
  const dotFor = (s: Series) => (props: { cx?: number; cy?: number; index?: number }) => {
    const i = props.index ?? -1
    const lone = lones.has(s.key) && model.points[i]?.[s.key] != null
    return lone && props.cx !== undefined && props.cy !== undefined
      ? <circle key={`${s.key}-${i}`} cx={props.cx} cy={props.cy} r={4} fill={`var(--color-${s.key})`} stroke="var(--card)" strokeWidth={2} />
      : <g key={`${s.key}-${i}`} />
  }
  const right = layers.length > 1 ? 0 : tipWidth === null ? PLOT_RIGHT_PX : Math.max(PLOT_RIGHT_PX, tipWidth + TIP_GAP_PX)
  const chart = { data, margin: { top: 6, right, bottom: axisBelow ? 0 : 10, left: 0 }, ...events }
  const axes = (
    <>
      <CartesianGrid vertical={across} horizontal={!across} stroke="var(--border)" />
      {xAxis}
      {yAxis}
      {tooltip}
      {overlay}
    </>
  )

  if (form === 'bars') {
    return (
      <BarChart {...chart} layout={across ? 'vertical' : 'horizontal'} barCategoryGap={model.kind === 'time' ? 1 : '20%'}>
        {axes}
        {series.map(s => (
          <Bar
            key={s.key}
            dataKey={s.key}
            name={s.name}
            hide={hidden.has(s.id)}
            stackId={stack}
            fill={`var(--color-${s.key})`}
            maxBarSize={24}
            stroke={stack ? 'var(--card)' : undefined}
            strokeWidth={stack ? 1 : 0}
            isAnimationActive={false}
          >
            {tipWidth !== null && (
              <LabelList
                valueAccessor={tip(s)}
                position="right"
                offset={TIP_GAP_PX}
                fontSize={10}
                fill="var(--muted-foreground)"
              />
            )}
          </Bar>
        ))}
      </BarChart>
    )
  }
  if (form === 'area') {
    return (
      <AreaChart {...chart}>
        {axes}
        {layers.flatMap(({ series }, i) => series.map(s => (
          <Area
            key={s.key}
            dataKey={s.key}
            name={s.name}
            hide={hidden.has(s.id)}
            stackId={stackOf(i)}
            {...over(i)}
            type="linear"
            stroke={`var(--color-${s.key})`}
            strokeWidth={2}
            fill={`var(--color-${s.key})`}
            fillOpacity={stackOf(i) ? 0.25 : 0.1}
            connectNulls
            dot={dotFor(s)}
            activeDot={{ r: 4, stroke: 'var(--card)', strokeWidth: 2 }}
            isAnimationActive={false}
          />
        )))}
      </AreaChart>
    )
  }
  return (
    <LineChart {...chart}>
      {axes}
      {layers.flatMap(({ series }, i) => series.map(s => (
        <Line
          key={s.key}
          dataKey={s.key}
          name={s.name}
          hide={hidden.has(s.id)}
          {...over(i)}
          type="linear"
          stroke={`var(--color-${s.key})`}
          strokeWidth={2}
          connectNulls
          dot={dotFor(s)}
          activeDot={{ r: 4, stroke: 'var(--card)', strokeWidth: 2 }}
          isAnimationActive={false}
        />
      )))}
    </LineChart>
  )
}

function Legend({ model, form, hidden, onToggle, legendValue, dashed }: {
  model: SeriesChartModel; form: ChartForm; hidden: ReadonlySet<string>; onToggle: (id: string) => void
  legendValue?: QueryChartProps['legendValue']
  dashed: ReadonlySet<string>
}) {
  const notes = legendNotes(model).map(({ text, why }) => (
    <span key={text} className="text-[11px] text-muted-foreground" title={why}>{text}</span>
  ))
  const splits = new Map(model.series.map(s => [s.id, s.split]))
  const valueControl = (id: string) => {
    const split = splits.get(id)
    return legendValue && split?.length === 1 ? legendValue(split[0].field, split[0].value) : null
  }

  if (model.legend.length === 1) {
    return (
      <>
        {model.panels.length === 1 && <span className="truncate font-mono text-[11px] text-muted-foreground">{model.legend[0].name}</span>}
        {valueControl(model.legend[0].id)}
        {notes}
      </>
    )
  }
  return (
    <>
      {model.legend.map(entry => {
        const shown = !hidden.has(entry.id)
        return (
          <span key={entry.id} className="flex min-w-0 items-center">
            <button
              type="button"
              aria-pressed={shown}
              data-chart-series
              title={`${shown ? 'Hide' : 'Show'} ${entry.name}`}
              onClick={() => onToggle(entry.id)}
              className={cn(
                'flex min-h-6 max-w-56 items-center gap-1.5 px-1 text-[11px] hover:bg-muted focus-visible:outline-2 focus-visible:outline-ring sm:min-h-0',
                shown ? 'text-foreground' : 'text-muted-foreground line-through',
              )}
            >
              {dashed.has(entry.id) ? (
                <span className={cn('w-3 shrink-0 border-t-2 border-dashed', !shown && 'opacity-40')} style={{ borderColor: entry.color }} />
              ) : (
                <span
                  className={cn('shrink-0', form === 'line' ? 'h-0.5 w-3' : 'h-2 w-2', !shown && 'opacity-40')}
                  style={{ background: entry.color }}
                />
              )}
              <span className="truncate font-mono">{entry.name}</span>
            </button>
            {valueControl(entry.id)}
          </span>
        )
      })}
      {notes}
    </>
  )
}

function rightOnly(model: SeriesChartModel, right: Series[]): Set<string> {
  const keys = new Set(right.map(s => s.key))
  return new Set(model.legend.map(e => e.id).filter(id => model.series.every(s => s.id !== id || keys.has(s.key))))
}

function extent(points: ChartPoint[], series: Series[], stacked: boolean): [number, number] {
  let low = Infinity
  let high = -Infinity
  for (const point of points) {
    let up = 0
    let down = 0
    for (const s of series) {
      const v = point[s.key]
      if (typeof v !== 'number') continue
      if (!stacked) {
        low = Math.min(low, v)
        high = Math.max(high, v)
      } else if (v >= 0) up += v
      else down += v
    }
    if (stacked) {
      low = Math.min(low, down)
      high = Math.max(high, up)
    }
  }
  return [low, high]
}

function chartLabel(model: SeriesChartModel, form: ChartForm, twoAxes: boolean): string {
  const names = model.legend.map(e => e.name).join(', ')
  const [left, right] = model.panels.map(p => p.columns.join(' and '))
  const columns = twoAxes
    ? ` with ${left} on the left axis and ${right} on the right`
    : model.panels.length > 1 ? ` in panels of ${model.panels.map(p => p.columns.join(' and ')).join('; ')}` : ''
  const over = model.kind === 'time' ? 'over time' : `by ${model.category}`
  return `${form === 'line' ? 'Line' : form === 'area' ? 'Area' : 'Bar'} chart of ${names} ${over}${columns}`
}

function useWidth(): [(element: HTMLElement | null) => (() => void) | undefined, number] {
  const [width, setWidth] = useState(0)
  const measure = useCallback((element: HTMLElement | null) => {
    if (!element) return undefined
    setWidth(element.clientWidth)
    const observer = new ResizeObserver(([entry]) => setWidth(Math.round(entry.contentRect.width)))
    observer.observe(element)
    return () => observer.disconnect()
  }, [])
  return [measure, width]
}

const tableIds = new WeakMap<LogTable, number>()
let lastTableId = 0
function tableKey(table: LogTable): number {
  let id = tableIds.get(table)
  if (id === undefined) tableIds.set(table, (id = ++lastTableId))
  return id
}

