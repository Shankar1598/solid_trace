import { useState } from 'react'
import { router, usePage } from '@inertiajs/react'
import { useAutoRefresh } from '@/components/AutoRefreshPicker'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { TurnOnAgentSessions } from '@/components/TurnOnAgentSessions'
import type { SharedProps } from '@/types'
import { FleetList, FleetSummary, type FleetView } from './components/FleetList'

type FleetProps =
  | { on: false; can_turn_on: boolean; settings_path: string }
  | ({ on: true; settings_path: string } & FleetView)

/**
 * The Fleet page: what each agent of the Organization works on now, from
 * its current step. It reads the rows again each 15 seconds while the tab
 * is visible, so that they change with no page reload. It starts no read
 * while one runs.
 */
export default function FleetIndex({ fleet: view }: { fleet: FleetProps }) {
  const { current_org, factory_on } = usePage<SharedProps>().props
  const [reading, setReading] = useState(false)
  useAutoRefresh('15s', view.on && !reading, () => router.reload({
    only: ['fleet'], onStart: () => setReading(true), onFinish: () => setReading(false),
  }))
  const now = new Date()
  return (
    <DashboardLayout>
      <PageHeader
        title="Fleet"
        description="What each agent works on now. An agent's text is its own claim: SolidTrace does not check it."
        actions={view.on && <FleetSummary view={view} factoryOn={!!factory_on} now={now} />}
      />
      {view.on ? <FleetList view={view} slug={current_org?.slug ?? ''} factoryOn={!!factory_on} now={now} /> : <TurnOnAgentSessions canTurnOn={view.can_turn_on} settingsPath={view.settings_path} />}
    </DashboardLayout>
  )
}
