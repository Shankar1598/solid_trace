import { describe, expect, it } from 'vitest'
import { diffLines, fileState, historyRows, runChange, writerText, type MemoryFile, type MemoryVersion } from './factoryMemory'

describe('the diff of a version to the version before', () => {
  const marked = (before: string, after: string) => diffLines(before, after)!.map(l => `${{ same: ' ', added: '+', removed: '-' }[l.kind]}${l.text}`)

  it('marks each line that a change removes and adds, and keeps the others', () => {
    expect(marked('a\nb\nc\nd', 'a\nB\nc\nd\ne')).toEqual([' a', '-b', '+B', ' c', ' d', '+e'])
    expect(marked('a\nx\ny\nz', 'a\ny\nz\nw\nz')).toEqual([' a', '-x', ' y', '+z', '+w', ' z'])
  })

  it('adds each line of a first version, and removes each line for a delete', () => {
    expect(marked('', 'a\nb')).toEqual(['+a', '+b'])
    expect(marked('a\nb', '')).toEqual(['-a', '-b'])
  })

  it('has only the same lines for the same text', () => {
    expect(marked('a\nb', 'a\nb')).toEqual([' a', ' b'])
  })

  it('gives no diff for a change too large to diff, and does so at once', () => {
    const lines = (prefix: string, n: number) => Array.from({ length: n }, (_, i) => `${prefix} ${i}`).join('\n')
    const started = performance.now()
    expect(diffLines(lines('old', 30_000), lines('new', 30_000))).toBeNull()
    expect(diffLines(lines('old', 2_001), lines('new', 2_000))).toBeNull()
    expect(performance.now() - started).toBeLessThan(1_000)
    // The same first and last lines do not count: only the changed lines between them.
    const kept = lines('kept', 30_000)
    expect(diffLines(`${kept}\nold`, `${kept}\nnew`)).toEqual([...kept.split('\n').map(text => ({ kind: 'same', text })),
      { kind: 'removed', text: 'old' }, { kind: 'added', text: 'new' }])
  })
})

const run = { kind: 'run' as const, run_id: 'r1', execution_id: 'x1' }

function version(number: number, base: number, deleted = false): MemoryVersion {
  return { project: 'shop', name: 'db.md', version: number, base_version: base, deleted: deleted || undefined,
    text: deleted ? undefined : `text ${number}`, hash: deleted ? '' : `h${number}`, written_at: '2026-11-28T10:00:00Z', writer: run }
}

function file(two_writers: boolean): MemoryFile {
  return { project: 'shop', name: 'db.md', description: '', version: 2, hash: 'h2', added_at: '2026-11-28T10:00:00Z', added_by: run,
    changed_at: '2026-11-28T10:00:00Z', changed_by: run, two_writers }
}

describe('the history of a memory file', () => {
  const rows = (history: MemoryVersion[]) => historyRows(history).map(r => [r.version.version, r.change, r.from, r.before?.version ?? null])

  it('says what each version did, against the version before it', () => {
    expect(rows([version(3, 2, true), version(2, 1), version(1, 0)]))
      .toEqual([[3, 'Deleted', null, 2], [2, 'Changed', null, 1], [1, 'Added', null, null]])
  })

  it('says Added for a file added again after a delete, also when the person started from the delete', () => {
    expect(rows([version(4, 3), version(3, 2, true), version(2, 1), version(1, 0)])[0]).toEqual([4, 'Added', null, 3])
    expect(rows([version(3, 0), version(2, 1, true), version(1, 0)])[0]).toEqual([3, 'Added', null, 2])
  })

  it('says from which version a writer started when it was not the version before', () => {
    expect(rows([version(3, 1), version(2, 1), version(1, 0)])[0]).toEqual([3, 'Changed', 'from version 1', 2])
    // Two Runs added the same file: version 2 replaced version 1.
    expect(rows([version(2, 0), version(1, 0)])[0]).toEqual([2, 'Changed', 'from no file', 1])
  })

  it('says what the oldest version of a cut history did from its base version', () => {
    expect(rows([version(102, 101), version(101, 100)])[1]).toEqual([101, 'Changed', null, null])
    expect(rows([version(102, 101), version(101, 0)])[1]).toEqual([101, 'Added', null, null])
    expect(rows([version(102, 101), version(101, 100, true)])[1]).toEqual([101, 'Deleted', null, null])
  })
})

describe('a memory file', () => {
  it('is current, current with the mark of two writers, or deleted', () => {
    expect([fileState(file(false)), fileState(file(true)), fileState(null)]).toEqual(['current', 'two-writers', 'deleted'])
  })

  it('names its writer', () => {
    expect(writerText(run)).toBe('Run r1')
    expect(writerText({ kind: 'person', person: { id: '7', name: 'Ana' } })).toBe('Ana')
  })

  it('on the Run page, says what the Run did from the version that it started from', () => {
    expect([runChange({ base_version: 0 }), runChange({ base_version: 1 }), runChange({ deleted: true, base_version: 2 })])
      .toEqual(['Added', 'Changed', 'Deleted'])
  })
})
