import type { StorageLike } from '../recentQueries'

const keyOf = (dashboardId: number) => `solidtrace.foldedSections.${dashboardId}`

export function readFolded(storage: StorageLike | null, dashboardId: number): Set<number> {
  if (!storage) return new Set()
  try {
    const stored: unknown = JSON.parse(storage.getItem(keyOf(dashboardId)) ?? '[]')
    return new Set(Array.isArray(stored) ? stored.filter((id): id is number => Number.isInteger(id)) : [])
  } catch {
    return new Set()
  }
}

export function writeFolded(storage: StorageLike | null, dashboardId: number, folded: ReadonlySet<number>) {
  if (!storage) return
  try {
    if (folded.size === 0) storage.removeItem(keyOf(dashboardId))
    else storage.setItem(keyOf(dashboardId), JSON.stringify([...folded]))
  } catch {
  }
}
