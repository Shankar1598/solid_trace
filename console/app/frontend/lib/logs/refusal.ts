import type { AbsoluteRange } from '../timeRange'

export interface ReadEstimate {
  from: string
  to: string
  text_match: boolean
  logs: number
  bytes: number
  budget_bytes: number
  over_budget: boolean
  heavy: boolean
  forced: boolean
}

export interface ReadRange {
  from: string
  to: string
  bytes: number
}

export interface SourceRead {
  service: string
  file: string
  logs: number
  bytes: number
}

export interface Refusal {
  message: string
  busy?: boolean
  estimate?: ReadEstimate | null
  largest_range?: ReadRange | null
  top_files?: SourceRead[] | null
  narrower_query?: { query: string; from: string; to: string } | null
}

export function refusalOf(body: unknown): Refusal | null {
  const refusal = (body as { refusal?: unknown } | null)?.refusal
  if (typeof refusal !== 'object' || refusal === null) return null
  return typeof (refusal as Refusal).message === 'string' ? (refusal as Refusal) : null
}

export interface RefusalView {
  message: string
  estimate: { bytes: string; logs: string; budget: string; budgetShare: number } | null
  range: { range: AbsoluteRange; length: string; bytes: string } | null
  files: { service: string; file: string | null; logs: string; bytes: string }[]
  runAnyway: boolean
}

export function refusalView(refusal: Refusal): RefusalView {
  const estimate = !refusal.busy && refusal.estimate && refusal.estimate.budget_bytes > 0 ? refusal.estimate : null
  const largest = refusal.busy ? null : refusal.largest_range ?? null
  const files = refusal.busy ? [] : refusal.top_files ?? []
  const parts = estimate !== null || largest !== null || files.length > 0
  return {
    message: parts ? refusal.message.split('\n')[0] : refusal.message,
    estimate: estimate && {
      bytes: sizeText(estimate.bytes),
      logs: `${countText(estimate.logs)} Logs`,
      budget: sizeText(estimate.budget_bytes),
      budgetShare: estimate.bytes > 0 ? Math.min(1, estimate.budget_bytes / estimate.bytes) : 1,
    },
    range: largest && {
      range: { kind: 'absolute', from: new Date(largest.from), to: new Date(largest.to) },
      length: lengthText(Date.parse(largest.to) - Date.parse(largest.from)),
      bytes: sizeText(largest.bytes),
    },
    files: files.map(f => ({ service: f.service, file: f.file === '' ? null : f.file, logs: `${countText(f.logs)} Logs`, bytes: sizeText(f.bytes) })),
    runAnyway: !refusal.busy,
  }
}

function sizeText(bytes: number): string {
  for (const [size, unit] of [[2 ** 30, 'GiB'], [2 ** 20, 'MiB'], [2 ** 10, 'KiB']] as const) {
    if (bytes >= size) return `${tenths(bytes / size)} ${unit}`
  }
  return `${bytes} bytes`
}

function countText(n: number): string {
  for (const [size, unit] of [[1e9, 'B'], [1e6, 'M'], [1e3, 'k']] as const) {
    if (n >= size) return `${tenths(n / size)}${unit}`
  }
  return String(n)
}

function tenths(x: number): string {
  return (Math.floor(x * 10) / 10).toFixed(1).replace(/\.0$/, '')
}

function lengthText(ms: number): string {
  const minutes = Math.floor(ms / 60_000)
  const days = Math.floor(minutes / 1440)
  const hours = Math.floor((minutes % 1440) / 60)
  const rest = minutes % 60
  if (days > 0) return hours > 0 ? `${days}d ${hours}h` : `${days}d`
  if (hours > 0) return rest > 0 ? `${hours}h ${rest}m` : `${hours}h`
  return `${Math.max(rest, 1)}m`
}
