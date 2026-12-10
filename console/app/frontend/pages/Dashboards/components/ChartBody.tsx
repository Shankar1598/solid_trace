import { useMemo, useRef } from 'react'
import { QueryChart } from '@/components/charts/QueryChart'
import { ChartSkeleton } from '@/components/ui/skeleton'
import { chartOf, formFor } from '@/lib/charts/series'
import { THRESHOLD_VIZES, formOfViz, sqlChartTable, type ChartOptions, type DashboardViz } from '@/lib/dashboards/dashboard'
import type { LogTable } from '@/lib/logs/table'
import { LogTableView } from '../../Logs/components/LogTableView'

export type ChartRun =
  | { status: 'running' }
  | { status: 'done'; table: LogTable; elapsedMs: number | null }
  | { status: 'error'; message: string }
  | { status: 'cancelled' }

export function ChartBody({ run, viz, options, sql = false }: { run: ChartRun; viz: DashboardViz; options: ChartOptions; sql?: boolean }) {
  const colors = useRef<ReadonlyMap<string, number>>(new Map())
  const hidden = useRef<ReadonlySet<string>>(new Set())
  const table = useMemo(() => (run.status !== 'done' ? null : sql ? sqlChartTable(run.table) : run.table), [run, sql])
  const model = useMemo(() => (table ? chartOf(table) : null), [table])

  switch (run.status) {
    case 'running':
      return <ChartSkeleton label="Running the chart's Query" />
    case 'cancelled':
      return <div className="p-3 text-xs text-muted-foreground">Cancelled. Press Refresh to run it again.</div>
    case 'error':
      return (
        <div role="alert" className="p-3 text-xs text-destructive" data-chart-error>
          {run.message}
        </div>
      )
  }

  const form = viz === 'table' || !model ? null : formFor(model, formOfViz(viz))
  if (!form) {
    return (
      <div className="flex h-full flex-col">
        {viz !== 'table' && run.table.rows.length > 0 && <div className="px-3 pt-1 text-[11px] text-muted-foreground">This table can't be drawn as a chart, so it shows as a table.</div>}
        <div className="min-h-0 flex-1"><LogTableView table={run.table} /></div>
      </div>
    )
  }
  const thresholds = THRESHOLD_VIZES.includes(viz) ? options.thresholds : undefined
  return <QueryChart table={table ?? run.table} form={form} options={options} statName={false} thresholds={thresholds} fill colors={colors} hidden={hidden} className="pb-1" />
}
