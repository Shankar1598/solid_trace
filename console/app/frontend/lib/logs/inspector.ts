import type { AbsoluteRange } from '../timeRange'
import { EMPTY_BUILDER, type Builder, type Chip } from './builder'
import { MAX_STREAM_LOGS, PAGE_LOGS, streamEnd, type AttributeValue, type Log, type Stream } from './stream'

export interface InspectorField {
  name: string
  value: AttributeValue
}

const BUILT_IN = ['level', 'service', 'environment', 'message', 'trace_id', 'span_id'] as const

export function inspectorFields(log: Log): InspectorField[] {
  const builtIn = BUILT_IN.filter(name => log[name] !== undefined && log[name] !== '').map(name => ({ name, value: log[name] as string }))
  const attributes = Object.keys(log.attributes ?? {}).sort().map(name => ({ name, value: log.attributes[name] }))
  return [...builtIn, ...attributes]
}

export function utcTime(time: string): string {
  if (time.endsWith('Z')) return time
  const date = new Date(time)
  return isNaN(date.getTime()) ? time : date.toISOString()
}

export function inspectorJson(log: Log): string {
  return JSON.stringify({ ...log, time: utcTime(log.time) }, null, 2)
}

export function localTime(time: string, timeZone?: string): string {
  const date = new Date(time)
  if (isNaN(date.getTime())) return time
  const parts = new Intl.DateTimeFormat('en-US', {
    month: 'short', day: 'numeric', year: 'numeric',
    hour: '2-digit', minute: '2-digit', second: '2-digit', fractionalSecondDigits: 3, hourCycle: 'h23',
    timeZoneName: 'short', timeZone,
  }).formatToParts(date)
  const part = (type: Intl.DateTimeFormatPartTypes) => parts.find(p => p.type === type)?.value ?? ''
  return `${part('month')} ${part('day')}, ${part('year')} at ${part('hour')}:${part('minute')}:${part('second')}.${part('fractionalSecond')} ${part('timeZoneName')}`
}

export interface JsonLine {
  depth: number
  key?: string
  text: string
  kind: 'string' | 'number' | 'bool' | 'null' | 'empty' | 'open' | 'close'
  comma: boolean
  end?: number
  size?: number
  field?: string
  elementOf?: string
  value?: AttributeValue
}

export function jsonLines(log: Log): JsonLine[] {
  const lines: JsonLine[] = []
  const emit = (value: AttributeValue, depth: number, comma: boolean, at: Omit<JsonLine, 'depth' | 'text' | 'kind' | 'comma'>) => {
    if (value === null || typeof value !== 'object' || isEmpty(value)) {
      lines.push({ depth, ...at, text: JSON.stringify(value), kind: kindOf(value), comma, value })
      return
    }
    const array = Array.isArray(value)
    const entries: [string | undefined, AttributeValue][] = array
      ? value.map(v => [undefined, v as AttributeValue])
      : Object.entries(value as Record<string, AttributeValue>)
    const open = lines.length
    lines.push({ depth, ...at, text: array ? '[' : '{', kind: 'open', comma: false, size: entries.length, value })
    entries.forEach(([key, child], i) => {
      const last = i === entries.length - 1
      emit(child, depth + 1, !last, { key, ...childOf(depth, key, at.field) })
    })
    lines.push({ depth, text: array ? ']' : '}', kind: 'close', comma })
    lines[open].end = lines.length - 1
  }
  emit({ ...log, time: utcTime(log.time) }, 0, false, {})
  return lines
}

function childOf(depth: number, key: string | undefined, parentField: string | undefined): Pick<JsonLine, 'field' | 'elementOf'> {
  if (depth === 0) return key === 'id' || key === 'attributes' ? {} : { field: key }
  if (depth === 1 && parentField === undefined) return { field: key }
  if (parentField !== undefined && key === undefined) return { elementOf: parentField }
  return {}
}

function isEmpty(value: object): boolean {
  return Array.isArray(value) ? value.length === 0 : Object.keys(value).length === 0
}

function kindOf(value: AttributeValue): JsonLine['kind'] {
  if (value === null) return 'null'
  if (typeof value === 'string') return 'string'
  if (typeof value === 'number') return 'number'
  if (typeof value === 'boolean') return 'bool'
  return 'empty'
}

const AROUND_MS = 60_000

export function aroundLog(log: Log): { builder: Builder; range: AbsoluteRange } {
  const time = new Date(log.time).getTime()
  const service: Chip = log.service ? { field: 'service', op: '==', value: log.service } : { field: 'service', op: 'missing', value: null }
  return {
    builder: { ...EMPTY_BUILDER, filters: [service] },
    range: { kind: 'absolute', from: new Date(time - AROUND_MS), to: new Date(time + AROUND_MS) },
  }
}

export function narrowAround(range: AbsoluteRange, stream: Stream, log: Log): AbsoluteRange | null {
  const oldest = stream.logs.at(-1)
  if (!oldest) return null
  const end = range.to.getTime()
  const oldestMs = new Date(oldest.time).getTime()
  const loadedMs = end - oldestMs
  const between = loadedMs > 0 ? ((oldestMs - new Date(log.time).getTime()) * stream.logs.length) / loadedMs : Infinity
  if (between < PAGE_LOGS) return null
  const afterMs = Math.ceil((loadedMs * PAGE_LOGS) / 2 / stream.logs.length)
  const to = new Date(log.time).getTime() + Math.max(afterMs, 1)
  return to < end ? { kind: 'absolute', from: range.from, to: new Date(to) } : null
}

export function aroundMissed(stream: Stream): string {
  return streamEnd(stream) === 'capped'
    ? `This Log is more than ${MAX_STREAM_LOGS.toLocaleString('en-US')} Logs into the stream, so it can't be shown. Pick a shorter range around it.`
    : "This Log isn't in the stream any more: it may have left the Project's Retention."
}
