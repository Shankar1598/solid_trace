import type { SidebarGroupId } from './nav'
import type { StorageLike } from './recentQueries'

const keyOf = (group: SidebarGroupId) => `solidtrace.sidebarGroup.${group}`

const CODING_AGENTS_KEY = 'solidtrace.sidebarGroup.coding_agents'

// The Kitchen group was the Coding agents group. A choice saved under the old key moves to the new key once.
function moveCodingAgentsChoice(storage: StorageLike) {
  const old = storage.getItem(CODING_AGENTS_KEY)
  if (old === null) return
  if (storage.getItem(keyOf('kitchen')) === null) storage.setItem(keyOf('kitchen'), old)
  storage.removeItem(CODING_AGENTS_KEY)
}

export function groupOpen(storage: StorageLike | null, group: SidebarGroupId, onChildPage: boolean): boolean {
  try {
    if (storage && group === 'kitchen') moveCodingAgentsChoice(storage)
    const choice = storage ? storage.getItem(keyOf(group)) : null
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
