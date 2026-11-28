import { describe, expect, it } from 'vitest'
import { changeText, diffLines, memoryFilePath, writerText } from './factoryMemory'

describe('the diff of a version to the version before', () => {
  const marked = (before: string, after: string) => diffLines(before, after).map(l => `${{ same: ' ', added: '+', removed: '-' }[l.kind]}${l.text}`)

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
})

describe('a memory file', () => {
  it('has a page at its escaped Project and name, and at one version', () => {
    expect(memoryFilePath('acme', 'shop', 'with space.md')).toBe('/acme/factory_memory/shop/with%20space.md')
    expect(memoryFilePath('acme', 'shop', 'db.md', 2)).toBe('/acme/factory_memory/shop/db.md?version=2')
  })

  it('names its writer, and says what each version did', () => {
    expect(writerText({ kind: 'run', run_id: 'r1', execution_id: 'x1' })).toBe('Run r1')
    expect(writerText({ kind: 'person', person: { id: '7', name: 'Ana' } })).toBe('Ana')
    expect([changeText({ base_version: 0 }), changeText({ base_version: 1 }), changeText({ deleted: true, base_version: 2 })])
      .toEqual(['Added', 'Changed', 'Deleted'])
  })
})
