import { Sidebar } from '../Sidebar'
import { MobileNav } from '../MobileNav'
import FlashToasts from '../FlashToasts'
import { CommandPalette } from '../CommandPalette'
import { useShortcutListener } from '../useShortcut'

interface DashboardLayoutProps {
  children: React.ReactNode
  flush?: boolean
}

export default function DashboardLayout({ children, flush = false }: DashboardLayoutProps) {
  useShortcutListener()
  return (
    <CommandPalette>
      <div className="flex min-h-screen max-h-screen flex-col md:flex-row">
        <FlashToasts />
        <Sidebar className="hidden md:flex flex-shrink-0" />

        <MobileNav />

        <div className="flex-1 flex flex-col min-w-0 min-h-0">
          <main className={flush ? 'relative flex min-h-0 flex-1 flex-col' : 'flex-1 overflow-y-auto p-4'}>
            {children}
          </main>
        </div>
      </div>
    </CommandPalette>
  )
}
