// Which sidebar entry a page belongs to, from its path alone: the search is
// left out, since a Query in it can hold any text, such as "/issues".

export type NavSection = 'overview' | 'issues' | 'logs' | 'performance' | 'dashboards' | 'monitors' | 'fleet' | 'agent_sessions' | 'review_records' | 'artifacts' | 'factory_memory' | 'runs' | 'projects' | 'settings'

export type SidebarGroupId = 'coding_agents'

export type SidebarLink = { section: NavSection; label: string; href: string }

export type SidebarGroup = { group: SidebarGroupId; label: string; children: SidebarLink[] }

export type SidebarEntry = SidebarLink | SidebarGroup

export function sidebarItems(slug: string, factoryOn: boolean): SidebarEntry[] {
  const link = (section: NavSection, label: string, path: string = section): SidebarLink => ({ section, label, href: `/${slug}/${path}` })
  return [
    link('overview', 'Overview'),
    link('issues', 'Issues'),
    link('logs', 'Logs'),
    link('performance', 'Performance'),
    link('dashboards', 'Dashboards'),
    link('monitors', 'Monitors'),
    {
      group: 'coding_agents',
      label: 'Coding agents',
      children: [
        link('fleet', 'Fleet'),
        link('agent_sessions', 'Agent sessions'),
        link('review_records', 'Review records'),
        link('artifacts', 'Artifacts'),
        ...(factoryOn ? [link('factory_memory', 'Factory memory')] : []),
      ],
    },
    ...(factoryOn ? [link('runs', 'Runs')] : []),
    link('projects', 'Projects'),
    link('settings', 'Settings', 'settings/organization'),
  ]
}

function pathParts(url: string): string[] {
  return url.split(/[?#]/)[0].replace(/\/+$/, '').split('/').slice(2)
}

export function navSection(url: string): NavSection | null {
  const [first, , third] = pathParts(url)
  switch (first) {
    case 'overview':
    case 'issues':
    case 'logs':
    case 'performance':
    case 'dashboards':
    case 'monitors':
    case 'fleet':
    case 'agent_sessions':
    case 'review_records':
    case 'artifacts':
    case 'factory_memory':
    case 'runs':
    case 'settings':
      return first
    case 'projects':
      if (third === 'issues') return 'issues'
      if (third === 'logs') return 'logs'
      if (third === 'performance') return 'performance'
      return 'projects'
    default:
      return null
  }
}

export function orgSwitchUrl(url: string, slug: string): string {
  const section = navSection(url) ?? 'issues'
  if (section === 'settings') return `/${slug}/settings/organization`
  return `/${slug}/${section}`
}
