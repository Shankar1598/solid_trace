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

/** The page of one file, at one version with `version`. */
export function memoryFilePath(orgSlug: string, project: string, name: string, version?: number): string {
  const path = `/${orgSlug}/factory_memory/${encodeURIComponent(project)}/${encodeURIComponent(name)}`
  return version ? `${path}?version=${version}` : path
}

/** The writer as text: the person's name, or the Run's id. */
export function writerText(writer: MemoryWriter): string {
  if (writer.kind === 'person') return writer.person?.name || 'A person'
  return writer.run_id ? `Run ${writer.run_id}` : 'A Run'
}

/** The Run page of a Run writer, else null. */
export function writerRunPath(orgSlug: string, writer: MemoryWriter): string | null {
  return writer.kind === 'run' && writer.run_id ? `/${orgSlug}/runs/${encodeURIComponent(writer.run_id)}` : null
}

/** What a version did to its file: added it (after no file), deleted it, or changed it. */
export function changeText(version: Pick<MemoryVersion, 'deleted' | 'base_version'>): 'Added' | 'Changed' | 'Deleted' {
  if (version.deleted) return 'Deleted'
  return version.base_version === 0 ? 'Added' : 'Changed'
}

export type DiffLine = { kind: 'same' | 'added' | 'removed'; text: string }

/**
 * The lines of `after` against `before`: the same first and last lines,
 * and between them the longest common sequence of lines.
 */
export function diffLines(before: string, after: string): DiffLine[] {
  const a = before === '' ? [] : before.split('\n')
  const b = after === '' ? [] : after.split('\n')
  let head = 0
  while (head < a.length && head < b.length && a[head] === b[head]) head++
  let tail = 0
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++
  const x = a.slice(head, a.length - tail)
  const y = b.slice(head, b.length - tail)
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
