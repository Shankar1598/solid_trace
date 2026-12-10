import { showOnly, type Builder } from './builder'
import type { AbsoluteRange } from './explorerState'

export const HISTOGRAM_LEVELS = ['trace', 'debug', 'info', 'warn', 'error', 'fatal', 'none'] as const
export type HistogramLevel = (typeof HISTOGRAM_LEVELS)[number]
export type LevelCounts = Record<HistogramLevel, number>

export interface HistogramBucket {
  time: string
  count: number
  levels: LevelCounts
}

export interface Histogram {
  bucket_seconds: number
  buckets: HistogramBucket[]
  count: number
  levels: LevelCounts
  elapsed_ms?: number
}

const MINUTE = 60
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

const BUCKET_LADDER = [
  1, 2, 5, 10, 15, 30,
  MINUTE, 2 * MINUTE, 5 * MINUTE, 10 * MINUTE, 15 * MINUTE, 30 * MINUTE,
  HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR, 12 * HOUR,
  DAY, 2 * DAY, 7 * DAY,
]

const MAX_BARS = 100

export function bucketSeconds(from: Date, to: Date): number {
  const seconds = (to.getTime() - from.getTime()) / 1000
  return BUCKET_LADDER.find(size => seconds / size <= MAX_BARS) ?? BUCKET_LADDER[BUCKET_LADDER.length - 1]
}

export interface Buckets {
  bucket_seconds: number
  buckets: { time: string }[]
}

export function zoomRange({ bucket_seconds, buckets }: Buckets, range: { from: Date; to: Date }, a: number, b: number): AbsoluteRange {
  const first = new Date(buckets[Math.min(a, b)].time).getTime()
  const last = new Date(buckets[Math.max(a, b)].time).getTime() + bucket_seconds * 1000
  return {
    kind: 'absolute',
    from: new Date(Math.max(first, range.from.getTime())),
    to: new Date(Math.min(last, range.to.getTime())),
  }
}

export function barAt(x: number, width: number, bars: number): number {
  return Math.min(bars - 1, Math.max(0, Math.floor((x / width) * bars)))
}

export function errorRate({ count, levels }: Pick<Histogram, 'count' | 'levels'>): number | null {
  return count === 0 ? null : (levels.error + levels.fatal) / count
}

export function filterByLevel(builder: Builder, level: HistogramLevel): Builder | null {
  return level === 'none' ? null : showOnly(builder, 'level', level)
}
