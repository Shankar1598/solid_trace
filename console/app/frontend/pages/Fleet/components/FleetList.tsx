import { AlertTriangle, Radar } from 'lucide-react'
import { Card, CardContent } from '@/components/ui/card'
import type { FleetRow } from '@/lib/fleet'
import { FleetTable } from './FleetTable'

export interface FleetView {
  event_store: { available: boolean; error?: string }
  rows: FleetRow[]
  more: boolean
  /** Whether the questions of the Runs that wait on a person could not be read. */
  questions_missing: boolean
}

/** The rows of the Fleet page, or why it has none. */
export function FleetList({ view, slug, factoryOn, now }: { view: FleetView; slug: string; factoryOn: boolean; now: Date }) {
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
    </div>
  )
}
