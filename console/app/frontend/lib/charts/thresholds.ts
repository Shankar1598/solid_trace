import { optionsText, type ValueOptions } from './axis'

export type Severity = 'warn' | 'critical'

export interface Threshold {
  value: number
  label?: string
  severity?: Severity
}

export interface ThresholdMark {
  value: number
  label: string
  color: string
}

const COLORS: Record<Severity | 'none', string> = {
  none: 'var(--muted-foreground)',
  warn: 'var(--warning)',
  critical: 'var(--destructive)',
}

export function thresholdMarks(thresholds: readonly Threshold[] | undefined, options: ValueOptions): ThresholdMark[] {
  return (thresholds ?? []).map(t => ({
    value: t.value,
    label: t.label || optionsText(t.value, options),
    color: COLORS[t.severity ?? 'none'],
  }))
}

export function thresholdReach([low, high]: [number, number], thresholds: readonly Threshold[]): [number, number] {
  return thresholds.reduce<[number, number]>(([l, h], t) => [Math.min(l, t.value), Math.max(h, t.value)], [low, high])
}
