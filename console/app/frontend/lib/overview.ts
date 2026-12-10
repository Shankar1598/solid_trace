import { tickLabel, valueTicks } from '@/lib/charts/axis'

import type { OverviewHealth } from './overviewHealth'
import type { OverviewOtherTools } from './overviewOtherTools'
import type { OverviewStorage } from './overviewStorage'

export type OverviewRangeName = 'today' | '7d' | '30d'

export const OVERVIEW_RANGES: { value: OverviewRangeName; label: string }[] = [
  { value: 'today', label: 'Today' },
  { value: '7d', label: '7 days' },
  { value: '30d', label: '30 days' },
]

export interface OverviewRate {
  average: number
  peak: number
  peak_at: string | null
}

export interface Overview {
  range: { name: OverviewRangeName; from: string; to: string; days: number; time_zone: 'UTC' }
  event_store: { available: true } | { available: false; error: string }
  empty: { projects: boolean; logs: boolean | null }
  ingest_counts: { since: string | null; starts_after_range: boolean } | null
  /** When Source counts begin, a UTC day; the ratio is taken only over the days that have them and are still stored. */
  source_counts: { since: string | null; starts_after_range: boolean } | null
  band: {
    received: { logs: number; bytes: number; bytes_on_wire: number; requests: number }
    kept: { logs: number; bytes: number }
    stored: { logs: number; bytes: number; local_bytes: number; bucket_bytes: number }
    ratio: number | null
    unreadable_logs: number
    filtered_logs: number
    dropped_by_transform: number
    overloaded_requests: number
  } | null
  rates: {
    seconds: number
    logs: OverviewRate
    bytes: OverviewRate
    requests: OverviewRate
    last_five_minutes: { logs_per_second: number } | null
  } | null
  daily: {
    series: OverviewSeries[]
    days: OverviewDay[]
  } | null
  projects: OverviewProject[] | null
  spans: OverviewSpans | null
  sources: { by_logs: OverviewSource[]; by_bytes: OverviewSource[] } | null
  health: OverviewHealth
  other_tools: OverviewOtherTools | null
  storage?: OverviewStorage | null
}

export interface OverviewSpanCounts {
  received: number
  received_bytes: number
  stored: number
  stored_bytes: number
}

export interface OverviewSpans extends OverviewSpanCounts {
  projects: (OverviewSpanCounts & {
    id: number
    name: string
    slug: string
    color: number
    retention_days: number
    retention_is_default: boolean
  })[]
}

export interface OverviewSource {
  project: { id: number; name: string; slug: string; color: number }
  service: string
  file: string
  logs: number
  bytes: number
  dropped_by_transform: number
  sent: number
  share: number | null
}

export interface OverviewSeries {
  key: string
  name: string
  color: number
  project_ids: number[]
}

export interface OverviewDay {
  day: string
  logs: Record<string, number>
  received_bytes: number
  stored_bytes: number
  logs_per_second: OverviewRate
}

export interface OverviewProject {
  id: number
  name: string
  slug: string
  color: number
  logs: number
  received_bytes: number
  kept_bytes: number
  stored_bytes: number
  ratio: number | null
  dropped_by_transform: number
  share: number | null
  logs_per_second: OverviewRate
  retention_days: number
  retention_is_default: boolean
  oldest_day: string | null
  all_days: { logs: number; bytes: number }
  /** When its last Log arrived in the last 31 days; null when none did. */
  last_log_at: string | null
  stale: boolean | null
  has_logs: boolean
}

export function chartColor(slot: number): string {
  return `var(--chart-${slot})`
}

export const INK = {
  light: 'color-mix(in oklch, var(--foreground) 30%, var(--background))',
  mid: 'color-mix(in oklch, var(--foreground) 60%, var(--background))',
  full: 'var(--foreground)',
} as const

export function dayText(day: string): string {
  return new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', timeZone: 'UTC' }).format(new Date(`${day}T00:00:00Z`))
}

export function shareText(share: number): string {
  if (share > 0 && share < 0.001) return 'under 0.1%'
  return `${new Intl.NumberFormat('en', { maximumSignificantDigits: share < 0.1 ? 2 : 3 }).format(share * 100)}%`
}

const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

export function bytesText(bytes: number): string {
  let value = bytes
  let unit = 0
  while (Math.abs(value) >= 1024 && unit < UNITS.length - 1) {
    value /= 1024
    unit++
  }
  const digits = unit === 0 ? { maximumFractionDigits: 0 } : { maximumSignificantDigits: 3 }
  return `${new Intl.NumberFormat('en', digits).format(value)} ${UNITS[unit]}`
}

export function bytesTicks(max: number): { domain: [number, number]; ticks: number[]; label: (bytes: number) => string } {
  let unit = 0
  while (max >= 1024 ** (unit + 1) && unit < UNITS.length - 1) unit++
  const size = 1024 ** unit
  const { domain, ticks, step } = valueTicks(0, max / size, 4)
  const tick = tickLabel(step)
  return {
    domain: [domain[0] * size, domain[1] * size],
    ticks: ticks.map(t => t * size),
    label: bytes => (bytes === 0 ? '0' : `${tick(bytes / size)} ${UNITS[unit]}`),
  }
}

export function rateText(rate: number): string {
  if (rate === 0) return '0'
  const compact = Math.abs(rate) >= 1000 ? { notation: 'compact' as const } : {}
  return new Intl.NumberFormat('en', { ...compact, maximumSignificantDigits: 3 }).format(rate)
}

export function secondText(iso: string): string {
  const at = new Date(iso)
  const day = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', timeZone: 'UTC' }).format(at)
  const time = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit', timeZone: 'UTC' }).format(at)
  return `${day}, ${time} UTC`
}
