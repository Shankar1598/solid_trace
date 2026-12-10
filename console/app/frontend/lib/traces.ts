import { valueText } from '@/lib/charts/axis'

export interface TraceSpan {
  span_id: string
  parent_span_id: string
  segment_id: string
  is_segment: boolean
  transaction: string
  op: string
  description: string
  group: string
  repeats: number
  status: string
  start: string
  duration_us: number
  self_time_us: number
  sample_rate: number
  environment: string
  release: string
  server_name: string
  attributes: Record<string, string>
  project: TraceProject
  depth: number
  offset_us: number
  count: number
  span_us: number
  critical: boolean
}

export interface TraceProject {
  id: number
  name: string
  slug: string
}

export interface TraceLog {
  id: string
  time: string
  level?: string
  service?: string
  message: string
  project: TraceProject
  url: string
}

export interface TraceIssue {
  id: number
  number: number
  title: string
  status: string
  project: TraceProject
  events: number
  url: string
}

export interface Trace {
  trace_id: string
  time: string | null
  event_store: { available: boolean; error?: string }
  sampled: boolean | null
  duration_us: number
  span_count: number
  spans: TraceSpan[]
  logs: TraceLog[]
  more_logs: boolean
  logs_links: { project: TraceProject; url: string }[]
  issues: TraceIssue[]
}

export const TRACE_ID = /^[0-9a-f]{32}$/i

export function clockTime(time: string): string {
  const date = new Date(time)
  if (isNaN(date.getTime())) return time
  return date.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit', fractionalSecondDigits: 3, hourCycle: 'h23' })
}

export function tracePath(orgSlug: string, traceId: string, time?: string | null): string {
  const path = `/${orgSlug}/traces/${traceId.toLowerCase()}`
  return time ? `${path}?${new URLSearchParams({ time })}` : path
}

export function durationText(us: number): string {
  const ms = us / 1000
  if (ms >= 10_000) return `${(ms / 1000).toFixed(1)} s`
  if (ms >= 10) return `${Math.round(ms)} ms`
  return `${Number(ms.toPrecision(2))} ms`
}

export function microsecondsText(us: number): string {
  return `${valueText(us)} µs`
}
