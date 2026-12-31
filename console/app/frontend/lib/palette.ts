export interface PaletteItem {
  id: string
  group: string
  label: string
  detail?: string
  href?: string
  run?: () => void
}

export interface PaletteContext {
  viewer: number | null
  orgSlug: string
  organizations: { name: string; slug: string }[]
  projects: { name: string; slug: string }[]
  dashboards: { id: number; name: string }[]
  monitors: { id: number; name: string }[]
  factoryOn: boolean
  testRunsOn: boolean
}

export type PaletteSource = (context: PaletteContext) => PaletteItem[]

export interface PaletteGroup {
  group: string
  items: PaletteItem[]
}

const sources = new Map<string, PaletteSource>()

export function registerPaletteSource(name: string, source: PaletteSource): () => void {
  sources.set(name, source)
  return () => {
    if (sources.get(name) === source) sources.delete(name)
  }
}

export function paletteGroups(context: PaletteContext): PaletteGroup[] {
  const groups = new Map<string, PaletteItem[]>()
  for (const source of sources.values()) {
    for (const item of source(context)) {
      const items = groups.get(item.group) ?? []
      items.push(item)
      groups.set(item.group, items)
    }
  }
  return [...groups].map(([group, items]) => ({ group, items }))
}

export const pageItems: PaletteSource = ({ orgSlug, factoryOn, testRunsOn }) => {
  if (!orgSlug) return []
  const page = (id: string, label: string, path: string): PaletteItem => ({ id: `page/${id}`, group: 'Pages', label, href: `/${orgSlug}/${path}` })
  return [
    page('overview', 'Overview', 'overview'),
    page('issues', 'Issues', 'issues'),
    page('dashboards', 'Dashboards', 'dashboards'),
    page('monitors', 'Monitors', 'monitors'),
    ...(testRunsOn ? [page('test_runs', 'Test runs', 'test_runs')] : []),
    page('agent_sessions', 'Agent sessions', 'agent_sessions'),
    page('review_records', 'Review records', 'review_records'),
    page('artifacts', 'Artifacts', 'artifacts'),
    ...(factoryOn ? [page('factory_memory', 'Factory memory', 'factory_memory'), page('runs', 'Runs', 'runs'), page('machines', 'Machines', 'machines')] : []),
    page('projects', 'Projects', 'projects'),
    page('settings', 'Settings', 'settings/organization'),
  ]
}

export const organizationItems: PaletteSource = ({ orgSlug, organizations }) =>
  organizations
    .filter(o => o.slug !== orgSlug)
    .map(o => ({ id: `organization/${o.slug}`, group: 'Organizations', label: o.name, detail: 'Organization', href: `/${o.slug}/issues` }))

export function filterGroups(groups: PaletteGroup[], text: string): PaletteGroup[] {
  const words = text.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return groups
  return groups
    .map(({ group, items }) => ({
      group,
      items: items.filter(item => {
        const haystack = `${group} ${item.label} ${item.detail ?? ''}`.toLowerCase()
        return words.every(word => haystack.includes(word))
      }),
    }))
    .filter(g => g.items.length > 0)
}

export function typedGroups(text: string, orgSlug: string): PaletteGroup[] {
  const id = text.trim().toLowerCase()
  if (!orgSlug || !/^[0-9a-f]{32}$/.test(id)) return []
  return [{ group: 'Traces', items: [{ id: `trace/${id}`, group: 'Traces', label: `Open trace ${id}`, href: `/${orgSlug}/traces/${id}` }] }]
}

export function queryLine(query: string): string {
  const line = query.split('\n').map(l => l.trim()).filter(Boolean).join(' ')
  const stages = line.replace(/^\['[^']*'\]\s*\|\s*/, '')
  return stages === '' ? line : stages
}
