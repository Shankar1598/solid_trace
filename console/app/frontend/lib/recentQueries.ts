export interface RecentQuery {
  query: string
  search: string
  at: number
}

export const MAX_RECENT = 20

export type StorageLike = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>

export function browserStorage(): StorageLike | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage
  } catch {
    return null
  }
}

const keyOf = (viewer: number, org: string, project: string) => `solidtrace.recentQueries.${viewer}/${org}/${project}`
const sharedKeyOf = (org: string, project: string) => `solidtrace.recentQueries.${org}/${project}`

export function readRecent(storage: StorageLike | null, viewer: number, org: string, project: string): RecentQuery[] {
  if (!storage) return []
  try {
    const stored: unknown = JSON.parse(storage.getItem(keyOf(viewer, org, project)) ?? takeShared(storage, viewer, org, project) ?? '[]')
    return Array.isArray(stored) ? stored.filter(isRecent) : []
  } catch {
    return []
  }
}

function takeShared(storage: StorageLike, viewer: number, org: string, project: string): string | null {
  const shared = storage.getItem(sharedKeyOf(org, project))
  if (shared === null) return null
  storage.removeItem(sharedKeyOf(org, project))
  storage.setItem(keyOf(viewer, org, project), shared)
  return shared
}

export function recordQuery(storage: StorageLike | null, viewer: number, org: string, project: string, run: RecentQuery) {
  if (!storage) return
  const kept = readRecent(storage, viewer, org, project).filter(r => r.query !== run.query)
  try {
    storage.setItem(keyOf(viewer, org, project), JSON.stringify([run, ...kept].slice(0, MAX_RECENT)))
  } catch {
  }
}

export function latestQueries(storage: StorageLike | null, viewer: number, org: string, projects: string[], limit = MAX_RECENT) {
  return projects
    .flatMap(project => readRecent(storage, viewer, org, project).map(r => ({ project, ...r })))
    .sort((a, b) => b.at - a.at)
    .slice(0, limit)
}

function isRecent(value: unknown): value is RecentQuery {
  const r = value as RecentQuery | null
  return typeof r === 'object' && r !== null && typeof r.query === 'string' && typeof r.search === 'string' && typeof r.at === 'number'
}
