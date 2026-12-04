import { format, isSameDay, startOfDay } from 'date-fns'

const UNITS: [string, number][] = [['d', 86_400], ['h', 3_600], ['m', 60], ['s', 1]]

export function binSize(seconds: number): string {
  const unit = UNITS.find(([, size]) => seconds >= size && seconds % size === 0)
  return unit ? `${seconds / unit[1]}${unit[0]}` : `${Math.round(seconds * 1000)}ms`
}

export function binSpan(start: number, binSeconds: number, { from, to }: { from: Date; to: Date }): string {
  const end = start + binSeconds * 1000
  const days = binSeconds >= 86_400
  const time = days && startOfDay(start).getTime() === start ? ''
    : binSeconds % 1 ? 'HH:mm:ss.SSS'
      : binSeconds % 60 ? 'HH:mm:ss'
        : 'HH:mm'
  const dated = days || !isSameDay(from, to)
  const pattern = dated ? ['MMM dd', time].filter(Boolean).join(' ') : time
  const endPattern = dated && isSameDay(start, end) ? time : pattern
  return `${format(start, pattern)}–${format(end, endPattern)}`
}
