import { useRef } from 'react'
import { Link } from '@inertiajs/react'
import { format } from 'date-fns'
import { GitBranch, Server } from 'lucide-react'
import { DispatcherAlert } from '@/components/DispatcherAlert'
import { StateLabel, railClass } from '@/components/StateSignal'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { WarningNotice } from '@/components/WarningNotice'
import { agoText } from '@/lib/agentSessions'
import { machineSections, MACHINE_STATES, noRunText, type Machine, type MachineSection } from '@/lib/machines'
import { actorText, type DispatcherNotice } from '@/lib/runs'
import { useBoardRefresh } from '@/lib/useBoardRefresh'
import { cn } from '@/lib/utils'

export interface MachinesAnswer {
  dispatcher: DispatcherNotice
  rows: Machine[]
  runner_error: string | null
}

const TIME: Record<Machine['purpose'], { heading: string; of: (machine: Machine) => string | undefined }> = {
  environment: { heading: 'VM made', of: machine => machine.created_at },
  agent: { heading: 'Run started', of: machine => machine.run?.started_at },
}

export function MachineList({ answer, runsPath }: { answer: MachinesAnswer; runsPath: string }) {
  const ok = answer.dispatcher.state === 'ok'
  // A failed read has no machines: the page then keeps the machines of the last answer.
  const last = useRef<MachinesAnswer | null>(null)
  if (ok) last.current = answer
  const refresh = useBoardRefresh({
    only: ['machines'],
    active: true,
    result: props => (props.machines as MachinesAnswer).dispatcher.state === 'ok' ? 'succeeded' : 'failed',
  })
  const shown = last.current

  return (
    <div className="space-y-6">
      {!ok && <DispatcherAlert notice={answer.dispatcher} />}
      {ok && refresh.failures > 0 && (
        <WarningNotice notice="machines-error">The page did not refresh. It shows the last answer.</WarningNotice>
      )}
      {shown?.runner_error && (
        <WarningNotice notice="runner-error" title="The idle VMs are missing">
          The Dispatcher could not read the machines from its Runner: {shown.runner_error}. The page shows only the VMs that the
          Dispatcher keeps, and a lost VM can show as in use.
        </WarningNotice>
      )}
      {shown && (shown.rows.length === 0 && !shown.runner_error
        ? <NoMachines />
        : machineSections(shown.rows).map(section => <Section key={section.purpose} section={section} runsPath={runsPath} />))}
    </div>
  )
}

function NoMachines() {
  return (
    <Card className="border-dashed" data-notice="no-machines">
      <CardContent className="flex flex-col items-center justify-center py-12 text-center">
        <Server className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
        <h2 className="text-lg font-medium">No VM runs now</h2>
        <p className="max-w-md text-sm text-muted-foreground">
          A VM shows here when a person starts a dev environment, or when the factory starts a VM for a Run.
        </p>
      </CardContent>
    </Card>
  )
}

function Section({ section, runsPath }: { section: MachineSection; runsPath: string }) {
  const heading = `machines-${section.purpose}`
  const now = new Date()
  return (
    <section aria-labelledby={heading} data-machine-section={section.purpose} className="space-y-2">
      <div className="flex items-center gap-2">
        <h2 id={heading} className="text-base font-semibold">{section.title}</h2>
        <Badge variant="count">{section.count}</Badge>
      </div>
      {section.count === 0 ? <p className="border border-dashed px-4 py-3 text-sm text-muted-foreground">{section.empty}</p> : (
        <div className="overflow-x-auto border">
          <Table aria-labelledby={heading} className="table-fixed max-sm:block">
            <colgroup>
              <col className="w-52 max-sm:w-0" />
              <col />
              <col />
              <col className="w-36 max-sm:w-0" />
            </colgroup>
            <TableHeader className="max-sm:hidden">
              <TableRow>
                <TableHead className="pl-5">State</TableHead>
                <TableHead>VM</TableHead>
                <TableHead>Run</TableHead>
                <TableHead className="pr-4 text-right">{TIME[section.purpose].heading}</TableHead>
              </TableRow>
            </TableHeader>
            {section.groups.map(group => (
              <TableBody key={group.key} data-group={group.title} className="border-b last:border-0 max-sm:block">
                <TableRow className="border-0 bg-muted/40 hover:bg-muted/40 max-sm:block">
                  <th scope="rowgroup" colSpan={4} className="px-4 py-2 text-left text-sm font-semibold max-sm:block">
                    <span className="mr-2 break-all">{group.title}</span>
                    <Badge variant="count">{group.machines.length}</Badge>
                  </th>
                </TableRow>
                {group.machines.map(machine => <MachineRow key={machine.vm} machine={machine} runsPath={runsPath} now={now} />)}
              </TableBody>
            ))}
          </Table>
        </div>
      )}
    </section>
  )
}

function MachineRow({ machine, runsPath, now }: { machine: Machine; runsPath: string; now: Date }) {
  const { text, tone } = MACHINE_STATES[machine.state]
  const { run } = machine
  const { heading, of } = TIME[machine.purpose]
  const time = of(machine)
  return (
    <TableRow data-machine={machine.vm} data-state={machine.state} className={cn('max-sm:block sm:[&>td]:py-3', railClass(tone))}>
      <TableCell className="pl-5 align-top whitespace-normal max-sm:block max-sm:pt-3 max-sm:pb-1">
        <StateLabel tone={tone}>{text}</StateLabel>
        {machine.error && (
          <div data-text="error" title={machine.error} className="mt-1 ml-4 line-clamp-6 text-xs break-words whitespace-pre-wrap text-muted-foreground">{machine.error}</div>
        )}
      </TableCell>
      <TableCell className="align-top whitespace-normal max-sm:block max-sm:py-1 max-sm:pl-9">
        <div className="font-mono text-sm break-all">{machine.vm}</div>
        <div className="mt-1 flex flex-wrap gap-x-3 text-xs text-muted-foreground">
          <span>{machine.machine_kind}</span>
          {machine.zone && <span>{machine.zone}</span>}
        </div>
      </TableCell>
      <TableCell className={cn('align-top whitespace-normal max-sm:block max-sm:py-1 max-sm:pl-9', !time && 'max-sm:pb-3')}>
        {run ? (
          <>
            <Link href={`${runsPath}/${run.id}`} className="block leading-snug font-medium break-words underline-offset-2 hover:underline">
              {run.title || <span className="font-normal text-muted-foreground">No title</span>}
            </Link>
            <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              {run.base_branch && (
                <span data-text="branch" className="inline-flex items-center gap-1 break-all">
                  <GitBranch className="size-3 shrink-0" aria-label="Branch" />{run.base_branch}
                </span>
              )}
              {machine.purpose === 'agent' && <span>Started by {actorText(run.started_by)}</span>}
            </div>
          </>
        ) : <span className="text-sm text-muted-foreground">{noRunText(machine)}</span>}
      </TableCell>
      <TableCell className={cn('pr-4 text-right align-top text-xs whitespace-nowrap text-muted-foreground max-sm:block max-sm:pt-0 max-sm:pb-3 max-sm:pl-9 max-sm:text-left', !time && 'max-sm:hidden')}>
        {time && (
          <>
            <span className="sm:hidden">{heading} </span>
            <time dateTime={time} title={format(new Date(time), 'MMM d, HH:mm:ss')} className="tabular-nums">{agoText(time, now)}</time>
          </>
        )}
      </TableCell>
    </TableRow>
  )
}
