export interface MemoryWriter {
  kind: 'run' | 'person'
  run_id?: string
  execution_id?: string
  person?: { id: string; name: string }
}

export interface MemoryFile {
  project: string
  name: string
  description: string
  version: number
  hash: string
  text?: string
  added_at: string
  added_by: MemoryWriter
  changed_at: string
  changed_by: MemoryWriter
  two_writers: boolean
}

export interface MemoryVersion {
  project: string
  name: string
  version: number
  deleted?: boolean
  text?: string
  hash: string
  written_at: string
  writer: MemoryWriter
  base_version: number
}

export type WithPath<T> = T & { path: string }

export function writerText(writer: MemoryWriter): string {
  if (writer.kind === 'person') return writer.person?.name || 'A person'
  return writer.run_id ? `Run ${writer.run_id}` : 'A Run'
}

export function writerRunPath(orgSlug: string, writer: MemoryWriter): string | null {
  return writer.kind === 'run' && writer.run_id ? `/${orgSlug}/runs/${encodeURIComponent(writer.run_id)}` : null
}

export type FileState = 'current' | 'two-writers' | 'deleted'

export function fileState(current: MemoryFile | null): FileState {
  if (!current) return 'deleted'
  return current.two_writers ? 'two-writers' : 'current'
}

export type Change = 'Added' | 'Changed' | 'Deleted'

export interface HistoryRow<V extends MemoryVersion = MemoryVersion> {
  version: V
  before: V | null
  change: Change
  from: string | null
}

export function historyRows<V extends MemoryVersion>(history: V[]): HistoryRow<V>[] {
  const byVersion = new Map(history.map(v => [v.version, v]))
  return history.map(version => {
    const before = byVersion.get(version.version - 1) ?? null
    const change: Change = before ? (version.deleted ? 'Deleted' : before.deleted ? 'Added' : 'Changed') : runChange(version)
    const stale = change === 'Changed' && version.base_version !== version.version - 1
    const from = stale ? (version.base_version === 0 ? 'from no file' : `from version ${version.base_version}`) : null
    return { version, before, change, from }
  })
}

export function runChange(version: Pick<MemoryVersion, 'deleted' | 'base_version'>): Change {
  if (version.deleted) return 'Deleted'
  return version.base_version === 0 ? 'Added' : 'Changed'
}

export const MAX_DIFF_CELLS = 4_000_000

export type DiffLine = { kind: 'same' | 'added' | 'removed'; text: string }

export function diffLines(before: string, after: string): DiffLine[] | null {
  const a = before === '' ? [] : before.split('\n')
  const b = after === '' ? [] : after.split('\n')
  let head = 0
  while (head < a.length && head < b.length && a[head] === b[head]) head++
  let tail = 0
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++
  const x = a.slice(head, a.length - tail)
  const y = b.slice(head, b.length - tail)
  if ((x.length + 1) * (y.length + 1) > MAX_DIFF_CELLS) return null
  const common = Array.from({ length: x.length + 1 }, () => new Array<number>(y.length + 1).fill(0))
  for (let i = x.length - 1; i >= 0; i--) {
    for (let j = y.length - 1; j >= 0; j--) {
      common[i][j] = x[i] === y[j] ? common[i + 1][j + 1] + 1 : Math.max(common[i + 1][j], common[i][j + 1])
    }
  }
  const same = (text: string): DiffLine => ({ kind: 'same', text })
  const lines: DiffLine[] = a.slice(0, head).map(same)
  let i = 0
  let j = 0
  while (i < x.length && j < y.length) {
    if (x[i] === y[j]) {
      lines.push(same(x[i]))
      i++
      j++
    } else if (common[i + 1][j] >= common[i][j + 1]) {
      lines.push({ kind: 'removed', text: x[i++] })
    } else {
      lines.push({ kind: 'added', text: y[j++] })
    }
  }
  while (i < x.length) lines.push({ kind: 'removed', text: x[i++] })
  while (j < y.length) lines.push({ kind: 'added', text: y[j++] })
  return [...lines, ...a.slice(a.length - tail).map(same)]
}
