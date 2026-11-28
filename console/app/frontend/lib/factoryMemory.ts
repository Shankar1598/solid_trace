// The Factory memory as the Dispatcher's memory API gives it (the shapes
// of cli/dispatcherapi: MemoryWriter, MemoryFile, MemoryVersion), and what
// its pages make from it.

/** Who wrote a version: an Execution of a Run, or a person in Console or over MCP. */
export interface MemoryWriter {
  kind: 'run' | 'person'
  run_id?: string
  execution_id?: string
  person?: { id: string; name: string }
}

/** The current version of one memory file. text only on a file's page. */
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

/** One version of a memory file. A delete has deleted and no text. */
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

/** A row that Console sends with the path of its page (a file's, or a version's on its file's page). */
export type WithPath<T> = T & { path: string }

/** The writer as text: the person's name, or the Run's id. */
export function writerText(writer: MemoryWriter): string {
  if (writer.kind === 'person') return writer.person?.name || 'A person'
  return writer.run_id ? `Run ${writer.run_id}` : 'A Run'
}

/** The Run page of a Run writer, else null. */
export function writerRunPath(orgSlug: string, writer: MemoryWriter): string | null {
  return writer.kind === 'run' && writer.run_id ? `/${orgSlug}/runs/${encodeURIComponent(writer.run_id)}` : null
}

/** A file's page shows one of these: a current file, a current file with the mark of two writers, or a deleted file. */
export type FileState = 'current' | 'two-writers' | 'deleted'

export function fileState(current: MemoryFile | null): FileState {
  if (!current) return 'deleted'
  return current.two_writers ? 'two-writers' : 'current'
}

export type Change = 'Added' | 'Changed' | 'Deleted'

/** One version in a file's history, with what it did to the file. */
export interface HistoryRow<V extends MemoryVersion = MemoryVersion> {
  version: V
  /** The version just before it (version − 1), or null for the first version and for the oldest version of a cut history. */
  before: V | null
  /** Added after no file or a delete, Deleted, or Changed. */
  change: Change
  /**
   * For a change whose writer did not start from the version before:
   * "from version N", or "from no file" for a writer that had no file
   * (two Runs that added the same file). Else null.
   */
  from: string | null
}

/**
 * The rows of a history, newest first as the Dispatcher gives it. The
 * Dispatcher gives only the newest versions, so the oldest row can have no
 * version before it in the history: its change then comes from its base
 * version, as on the Run page.
 */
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

/**
 * What a Run did to a file, as the Run page lists the Run's versions with
 * no history: Added when the Run had no file (base version 0), Deleted, or
 * Changed. The file's page tells from its history whether another writer
 * added the file first.
 */
export function runChange(version: Pick<MemoryVersion, 'deleted' | 'base_version'>): Change {
  if (version.deleted) return 'Deleted'
  return version.base_version === 0 ? 'Added' : 'Changed'
}

/**
 * The most cells of the diff's table (the changed lines of one text times
 * those of the other). A larger change takes too long and too much memory
 * to diff in the browser.
 */
export const MAX_DIFF_CELLS = 4_000_000

export type DiffLine = { kind: 'same' | 'added' | 'removed'; text: string }

/**
 * The lines of `after` against `before`: the same first and last lines,
 * and between them the longest common sequence of lines. null when the
 * change is too large to diff (MAX_DIFF_CELLS).
 */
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
  // common[i][j]: the length of the longest common sequence of x[i..] and y[j..].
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
