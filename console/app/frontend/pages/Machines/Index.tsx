import { usePage } from '@inertiajs/react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import type { SharedProps } from '@/types'
import { MachineList, type MachinesAnswer } from './components/MachineList'

export default function MachinesIndex({ machines }: { machines: MachinesAnswer }) {
  const { current_org } = usePage<SharedProps>().props
  return (
    <DashboardLayout>
      <PageHeader title="Machines" description="The VMs that run now for the dev environments and the factory of this Organization." />
      <MachineList answer={machines} runsPath={`/${current_org?.slug ?? ''}/runs`} />
    </DashboardLayout>
  )
}
