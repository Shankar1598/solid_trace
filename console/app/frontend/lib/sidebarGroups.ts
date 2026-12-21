import type { SidebarGroupId } from './nav'
import type { StorageLike } from './recentQueries'

const keyOf = (group: SidebarGroupId) => `solidtrace.sidebarGroup.${group}`

// The key that a group had before its rename. A choice under it moves to the new key.
const OLD_GROUP_KEYS: Partial<Record<SidebarGroupId, string>> = { kitchen: 'solidtrace.sidebarGroup.coding_agents' }

function savedChoice(storage: StorageLike, group: SidebarGroupId): string | null {
  const choice = storage.getItem(keyOf(group))
  const oldKey = OLD_GROUP_KEYS[group]
  if (choice !== null || !oldKey) return choice
  const old = storage.getItem(oldKey)
  if (old === null) return null
  storage.setItem(keyOf(group), old)
  storage.removeItem(oldKey)
  return old
}

export function groupOpen(storage: StorageLike | null, group: SidebarGroupId, onChildPage: boolean): boolean {
  try {
    const choice = storage ? savedChoice(storage, group) : null
    return onChildPage || choice === 'open'
  } catch {
    return onChildPage
  }
}

export function saveGroupOpen(storage: StorageLike | null, group: SidebarGroupId, open: boolean) {
  try {
    storage?.setItem(keyOf(group), open ? 'open' : 'closed')
  } catch {
    return
  }
}
