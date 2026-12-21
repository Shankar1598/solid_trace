import { describe, expect, it } from 'vitest'
import { groupOpen, saveGroupOpen } from './sidebarGroups'
import type { StorageLike } from './recentQueries'

function memoryStorage(): StorageLike {
  const items = new Map<string, string>()
  return {
    getItem: k => items.get(k) ?? null,
    setItem: (k, v) => { items.set(k, v) },
    removeItem: k => { items.delete(k) },
  }
}

const blocked: StorageLike = {
  getItem: () => { throw new Error('blocked') },
  setItem: () => { throw new Error('blocked') },
  removeItem: () => { throw new Error('blocked') },
}

describe('a sidebar group', () => {
  it('is closed on another page before the viewer opens it', () => {
    expect(groupOpen(memoryStorage(), 'kitchen', false)).toBe(false)
  })

  it('is open on the page of one of its children, whatever the viewer last chose', () => {
    const storage = memoryStorage()
    expect(groupOpen(storage, 'kitchen', true)).toBe(true)
    saveGroupOpen(storage, 'kitchen', false)
    expect(groupOpen(storage, 'kitchen', true)).toBe(true)
  })

  it('stays as the viewer last left it on the other pages', () => {
    const storage = memoryStorage()
    saveGroupOpen(storage, 'kitchen', true)
    expect(groupOpen(storage, 'kitchen', false)).toBe(true)
    saveGroupOpen(storage, 'kitchen', false)
    expect(groupOpen(storage, 'kitchen', false)).toBe(false)
  })

  it('works with no storage, or a storage that refuses, open only on its children\'s pages', () => {
    for (const storage of [null, blocked]) {
      expect(() => saveGroupOpen(storage, 'kitchen', true)).not.toThrow()
      expect(groupOpen(storage, 'kitchen', false)).toBe(false)
      expect(groupOpen(storage, 'kitchen', true)).toBe(true)
    }
  })

  it('stays open or closed as the viewer left the Coding agents group before its rename to Kitchen', () => {
    for (const choice of ['open', 'closed']) {
      const storage = memoryStorage()
      storage.setItem('solidtrace.sidebarGroup.coding_agents', choice)
      expect(groupOpen(storage, 'kitchen', false)).toBe(choice === 'open')
      expect(storage.getItem('solidtrace.sidebarGroup.kitchen')).toBe(choice)
      expect(storage.getItem('solidtrace.sidebarGroup.coding_agents')).toBeNull()
      expect(groupOpen(storage, 'kitchen', false)).toBe(choice === 'open')
    }
  })

  it('takes the new key over the old one when both have a value', () => {
    const storage = memoryStorage()
    storage.setItem('solidtrace.sidebarGroup.coding_agents', 'open')
    saveGroupOpen(storage, 'kitchen', false)
    expect(groupOpen(storage, 'kitchen', false)).toBe(false)
  })
})
