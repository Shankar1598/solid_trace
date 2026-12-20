import { useEffect, useRef } from 'react'
import { Link, usePage } from '@inertiajs/react'
import { Building2, Users, Puzzle, UserCircle, Server, Bot, Rocket, type LucideIcon } from 'lucide-react'
import { cn } from '@/lib/utils'
import { SharedProps } from '@/types'

function useSettingsItems() {
  const { url, props } = usePage<SharedProps>()
  const { current_org, current_user } = props

  if (!current_org) return null

  const base = `/${current_org.slug}/settings`
  const path = url.split(/[?#]/)[0].replace(/\/+$/, '')
  const item = (label: string, page: string, icon: LucideIcon) => {
    const href = page ? `${base}/${page}` : base
    return { label, href, icon, active: page ? path === href || path.startsWith(`${href}/`) : path === base }
  }

  return [
    {
      group: 'You',
      items: [
        item('Get started', '', Rocket),
        item('Account', 'user', UserCircle),
      ]
    },
    {
      group: 'Organization',
      items: [
        item('General', 'organization', Building2),
        item('Members', 'organization_users', Users),
        item('Integrations', 'integrations', Puzzle),
        item('Agent sessions', 'agent_sessions', Bot),
      ]
    },
    ...(current_user?.instance_admin ? [{
      group: 'Instance',
      items: [item('Instance', 'instance', Server)]
    }] : []),
  ]
}

export function SettingsTabs() {
  const settingsItems = useSettingsItems()
  const row = useRef<HTMLElement>(null)
  useEffect(() => {
    row.current?.querySelector('[aria-current="page"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
  })
  if (!settingsItems) return null

  return (
    <nav ref={row} aria-label="Settings" className="md:hidden flex gap-1 overflow-x-auto border-b px-2 py-2">
      {settingsItems.flatMap(group => group.items).map(item => (
        <Link
          key={item.href}
          href={item.href}
          aria-current={item.active ? 'page' : undefined}
          className={cn(
            "flex shrink-0 items-center gap-2 px-3 py-1.5 text-sm font-medium whitespace-nowrap transition-colors",
            item.active
              ? "bg-secondary text-primary"
              : "text-muted-foreground hover:bg-muted/50 hover:text-foreground"
          )}
        >
          <item.icon className="h-4 w-4" />
          {item.label}
        </Link>
      ))}
    </nav>
  )
}

export function SettingsSidebar() {
  const settingsItems = useSettingsItems()
  if (!settingsItems) return null

  return (
    <div className="w-64 flex-shrink-0 border-r bg-card h-full hidden md:block">
      <div className="flex flex-col h-full">
        <div className="h-14 flex items-center px-6 border-b">
          <span className="text-sm font-semibold">Settings</span>
        </div>

        <div className="flex-1 py-6 px-3 space-y-6 overflow-y-auto">
          {settingsItems.map((group) => (
            <div key={group.group} className="space-y-2">
              <h3 className="caps-label px-3">
                {group.group}
              </h3>
              <div className="space-y-0.5">
                {group.items.map((item) => (
                  <Link
                    key={item.href}
                    href={item.href}
                    aria-current={item.active ? 'page' : undefined}
                    className={cn(
                      "flex items-center gap-3 px-3 py-2 text-sm font-medium transition-colors",
                      item.active
                        ? "bg-secondary text-primary"
                        : "text-muted-foreground hover:bg-muted/50 hover:text-foreground"
                    )}
                  >
                    <item.icon className="h-4 w-4" />
                    {item.label}
                  </Link>
                ))}
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
