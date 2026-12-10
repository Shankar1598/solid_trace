import { AlertTriangle, Radar } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import { StateDot } from '@/components/StateSignal'
import { groupRows, type FleetGroup, type FleetRow } from '@/lib/fleet'
import type { Tone } from '@/lib/runs'
import { cn } from '@/lib/utils'
import { FleetTable } from './FleetTable'

export interface FleetView {
  event_store: { available: boolean; error?: string }
  rows: FleetRow[]
  more: boolean
  questions_missing: boolean
}

export function FleetList({ view, slug, factoryOn, now }: { view: FleetView; slug: string; factoryOn: boolean; now: Date }) {
  if (!view.event_store.available) {
    return (
      <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
        <span>{view.event_store.error}</span>
      </div>
    )
  }
  const groups = groupRows(view.rows, now)
  if (groups.needs_you.length + groups.working.length + groups.quiet.length === 0) {
    return (
      <Card className="border-dashed" data-notice="no-fleet">
        <CardContent className="flex flex-col items-center justify-center py-12 text-center">
          <Radar className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
          <h2 className="text-lg font-medium">No agents at work</h2>
          <p className="max-w-md text-sm text-muted-foreground">
            This page shows each {factoryOn && 'Active Run and each '}Agent session with activity in the last 24 hours.
          </p>
        </CardContent>
      </Card>
    )
  }
  return (
    <div className="space-y-2">
      {view.questions_missing && (
        <p role="status" className="text-xs text-muted-foreground" data-notice="questions-missing">
          The questions of the Runs that wait on a person could not be read. Open a Run to see its question.
        </p>
      )}
      <FleetTable rows={view.rows} slug={slug} factoryOn={factoryOn} now={now} />
      {view.more && (
        <p className="text-xs text-muted-foreground">
          The first {view.rows.length.toLocaleString()} rows. Some Runs or Agent sessions are left out.
        </p>
      )}
      <p className="text-xs text-muted-foreground">An agent's text is its own claim: SolidTrace does not check it.</p>
    </div>
  )
}

export function FleetSummary({ view, factoryOn, now }: { view: FleetView; factoryOn: boolean; now: Date }) {
  const groups = groupRows(view.rows, now)
  if (!view.event_store.available || view.rows.length === 0) return null
  const count = (group: FleetGroup) => groups[group].length
  const items: { group: FleetGroup; tone: Tone; text: string; live?: boolean }[] = [
    ...(factoryOn ? [{ group: 'needs_you' as const, tone: (count('needs_you') > 0 ? 'warn' : 'neutral') as Tone, text: count('needs_you') === 1 ? 'needs you' : 'need you' }] : []),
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
