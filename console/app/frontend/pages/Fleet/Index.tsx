import { router, usePage } from '@inertiajs/react'
import { AlertTriangle, Radar } from 'lucide-react'
import { useAutoRefresh } from '@/components/AutoRefreshPicker'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { TurnOnAgentSessions } from '@/components/TurnOnAgentSessions'
import { Card, CardContent } from '@/components/ui/card'
import type { FleetRow } from '@/lib/fleet'
import type { SharedProps } from '@/types'
import { FleetTable } from './components/FleetTable'

type FleetProps =
  | { on: false; can_turn_on: boolean; settings_path: string }
  | { on: true; settings_path: string; event_store: { available: boolean; error?: string }; rows: FleetRow[]; more: boolean }

/**
 * The Fleet page: what each agent of the Organization works on now, from
 * its current step. It reads the rows again each 15 seconds while the tab
 * is visible, so that they change with no page reload.
 */
export default function FleetIndex({ fleet: view }: { fleet: FleetProps }) {
  useAutoRefresh('15s', view.on, () => router.reload({ only: ['fleet'] }))
  return (
    <DashboardLayout>
      <PageHeader title="Fleet" description="What each agent works on now. An agent's text is its own claim: SolidTrace does not check it." />
      {view.on ? <FleetList view={view} /> : <TurnOnAgentSessions canTurnOn={view.can_turn_on} settingsPath={view.settings_path} />}
    </DashboardLayout>
  )
}

function FleetList({ view }: { view: Extract<FleetProps, { on: true }> }) {
  const { current_org, factory_on } = usePage<SharedProps>().props
  if (!view.event_store.available) {
    return (
      <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
        <span>{view.event_store.error}</span>
      </div>
    )
  }
  if (view.rows.length === 0) {
    return (
      <Card className="border-dashed" data-notice="no-fleet">
        <CardContent className="flex flex-col items-center justify-center py-12 text-center">
          <Radar className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
          <h2 className="text-lg font-medium">No agents at work</h2>
          <p className="max-w-md text-sm text-muted-foreground">
            This page shows each {factory_on && 'Active Run and each '}Agent session with activity in the last 24 hours.
          </p>
        </CardContent>
      </Card>
    )
  }
  return (
    <div className="space-y-2">
      <FleetTable rows={view.rows} slug={current_org?.slug ?? ''} factoryOn={!!factory_on} now={new Date()} />
      {view.more && (
        <p className="text-xs text-muted-foreground">
          The first {view.rows.length.toLocaleString()} rows. Some Runs or Agent sessions are left out.
        </p>
      )}
    </div>
  )
}
