import { Radar } from 'lucide-react'
import { DispatcherAlert } from '@/components/DispatcherAlert'
import { Card, CardContent } from '@/components/ui/card'
import { StateDot } from '@/components/StateSignal'
import { WarningNotice } from '@/components/WarningNotice'
import { groupRows, type FleetGroup, type FleetRow } from '@/lib/fleet'
import type { DispatcherNotice, Tone } from '@/lib/runs'
import { cn } from '@/lib/utils'
import { FleetTable } from './FleetTable'

export interface FleetView {
  event_store: { available: boolean; error?: string }
  dispatcher: DispatcherNotice
  rows: FleetRow[]
  more: boolean
}

// With no answer from the Dispatcher, the Fleet does not know which Runs wait on a person.
const runsRead = (view: FleetView) => view.dispatcher.state === 'ok'

export function FleetList({ view, slug, factoryOn, now }: { view: FleetView; slug: string; factoryOn: boolean; now: Date }) {
  const groups = groupRows(view.rows, now, runsRead(view))
  const empty = groups.needs_you.length + groups.working.length + groups.quiet.length === 0
  // While the Factory is off, the Organization has no Runs to miss.
  const failed = !runsRead(view) && view.dispatcher.state !== 'off'
  const complete = view.event_store.available && !failed
  return (
    <div className="space-y-2">
      {!view.event_store.available && <WarningNotice>{view.event_store.error}</WarningNotice>}
      {failed && <DispatcherAlert notice={view.dispatcher} />}
      {empty && complete && (
        <Card className="border-dashed" data-notice="no-fleet">
          <CardContent className="flex flex-col items-center justify-center py-12 text-center">
            <Radar className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
            <h2 className="text-lg font-medium">No agents at work</h2>
            <p className="max-w-md text-sm text-muted-foreground">
              This page shows each {factoryOn && 'Active Run and each '}Agent session with activity in the last 24 hours.
            </p>
          </CardContent>
        </Card>
      )}
      {!empty && (
        <>
          <FleetTable rows={view.rows} slug={slug} factoryOn={factoryOn} runsRead={runsRead(view)} stepsRead={view.event_store.available} now={now} />
          {view.more && (
            <p className="text-xs text-muted-foreground">
              The first {view.rows.length.toLocaleString()} rows. Some Runs or Agent sessions are left out.
            </p>
          )}
          <p className="text-xs text-muted-foreground">An agent's text is its own claim: SolidTrace does not check it.</p>
        </>
      )}
    </div>
  )
}

export function FleetSummary({ view, factoryOn, now }: { view: FleetView; factoryOn: boolean; now: Date }) {
  const groups = groupRows(view.rows, now, runsRead(view))
  if (!view.event_store.available || view.rows.length === 0) return null
  const count = (group: FleetGroup) => groups[group].length
  const items: { group: FleetGroup; tone: Tone; text: string; live?: boolean }[] = [
    ...(factoryOn && runsRead(view) ? [{ group: 'needs_you' as const, tone: (count('needs_you') > 0 ? 'warn' : 'neutral') as Tone, text: count('needs_you') === 1 ? 'needs you' : 'need you' }] : []),
    { group: 'working', tone: count('working') > 0 ? 'info' : 'neutral', text: 'working', live: count('working') > 0 },
    { group: 'quiet', tone: 'neutral', text: 'quiet' },
  ]
  return (
    <div role="status" className="flex items-stretch border text-sm" data-summary>
      {items.map(({ group, tone, text, live }) => {
        const body = (
          <>
            <StateDot tone={tone} live={live} />
            <span className={cn('font-semibold tabular-nums', tone === 'warn' && 'text-warning')}>{count(group)}</span>
            <span className="text-muted-foreground"> {text}</span>
          </>
        )
        const className = 'flex items-center gap-1.5 border-r px-3 py-1.5 last:border-r-0'
        return count(group) > 0
          ? <a key={group} href={`#fleet-${group}`} className={cn(className, 'hover:bg-muted')}>{body}</a>
          : <span key={group} className={className}>{body}</span>
      })}
    </div>
  )
}
