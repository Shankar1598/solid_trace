
export type NavSection = 'overview' | 'issues' | 'logs' | 'performance' | 'dashboards' | 'monitors' | 'test_runs' | 'agent_sessions' | 'review_records' | 'artifacts' | 'factory_memory' | 'runs' | 'machines' | 'projects' | 'settings'

export type SidebarGroupId = 'kitchen'

export type SidebarLink = { section: NavSection; label: string; href: string }

export type SidebarGroup = { group: SidebarGroupId; label: string; children: SidebarLink[] }

export type SidebarEntry = SidebarLink | SidebarGroup

export function sidebarItems(slug: string, factoryOn: boolean, testRunsOn: boolean): SidebarEntry[] {
  const link = (section: NavSection, label: string, path: string = section): SidebarLink => ({ section, label, href: `/${slug}/${path}` })
  return [
    link('overview', 'Overview'),
    link('issues', 'Issues'),
    link('logs', 'Logs'),
    link('performance', 'Performance'),
    link('dashboards', 'Dashboards'),
    link('monitors', 'Monitors'),
    ...(testRunsOn ? [link('test_runs', 'Test runs')] : []),
    {
      group: 'kitchen',
      label: 'Kitchen',
      children: [
        ...(factoryOn ? [link('runs', 'Runs'), link('machines', 'Machines')] : []),
        link('agent_sessions', 'Agent sessions'),
        link('review_records', 'Review records'),
        link('artifacts', 'Artifacts'),
        ...(factoryOn ? [link('factory_memory', 'Factory memory')] : []),
      ],
    },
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
    case 'test_runs':
    case 'agent_sessions':
    case 'review_records':
    case 'artifacts':
    case 'factory_memory':
    case 'runs':
    case 'machines':
    case 'settings':
      return first
    case 'projects':
      if (third === 'issues') return 'issues'
      if (third === 'logs') return 'logs'
      if (third === 'performance') return 'performance'
      if (third === 'test_runs') return 'test_runs'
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
