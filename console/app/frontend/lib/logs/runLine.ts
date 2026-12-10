export function runLine(count: number, noun: 'Log' | 'row', elapsedMs: number | null): string {
  const counted = `${count.toLocaleString('en-US')} ${count === 1 ? noun : `${noun}s`}`
  return elapsedMs === null ? counted : `${counted} · ${elapsedText(elapsedMs)}`
}

export function totalsLine(groups: number | null, elapsedMs: number | null): string {
  const counted = groups === null ? 'Totals over the range' : `${groups.toLocaleString('en-US')} ${groups === 1 ? 'group' : 'groups'} over the range`
  return elapsedMs === null ? counted : `${counted} · ${elapsedText(elapsedMs)}`
}

export function elapsedText(ms: number): string {
  if (ms < 1000) return `${Math.round(ms)} ms`
  const seconds = ms / 1000
  return seconds < 10 ? `${seconds.toFixed(1)} s` : `${Math.round(seconds)} s`
}

export function elapsedOf(body: unknown): number | null {
  const ms = (body as { elapsed_ms?: unknown } | null)?.elapsed_ms
  return typeof ms === 'number' && Number.isFinite(ms) ? ms : null
}
