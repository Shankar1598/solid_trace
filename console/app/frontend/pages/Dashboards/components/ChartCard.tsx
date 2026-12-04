import { useEffect, useRef, useState } from 'react'
import { router } from '@inertiajs/react'
import { Copy, ExternalLink, MoreHorizontal, Pencil, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { fetchChartData } from '@/lib/dashboards/api'
import {
  explorerHref, filterValues, notItsFilters, parametersOfChart, unknownFilters, type DashboardChart, type DashboardFilter, type FilterValues,
} from '@/lib/dashboards/dashboard'
import { isAbort, type FetchQueue } from '@/lib/dashboards/fetchQueue'
import { elapsedText } from '@/lib/logs/runLine'
import type { TimeRange } from '@/lib/timeRange'
import { cn } from '@/lib/utils'
import type { ProjectOption } from '../../Logs/components/BuilderPanel'
import { ChartBody, type ChartRun } from './ChartBody'

export interface DashboardRun {
  from: Date
  to: Date
  n: number
}

export function ChartCard({
  chart, project, showProject, orgSlug, run, range, filters, values, queue, editing, onRunning, onEdit, onDuplicate, onDelete,
}: {
  chart: DashboardChart
  project: ProjectOption | undefined
  showProject: boolean
  orgSlug: string
  run: DashboardRun
  range: TimeRange
  filters: DashboardFilter[]
  values: FilterValues
  queue: FetchQueue
  editing: boolean
  onRunning: (id: number, running: boolean) => void
  onEdit: () => void
  onDuplicate: () => void
  onDelete: () => void
}) {
  const [answer, setAnswer] = useState<ChartRun>({ status: 'running' })
  const sql = chart.language === 'sql'
  const [sqlNames, setSqlNames] = useState<string[] | null>(null)
  const parameters = sql ? filterValues(filters, values) : parametersOfChart(chart.query, filters, values)
  const valuesOfNamed = (names: string[]) => JSON.stringify(filterValues(filters.filter(f => names.includes(f.name)), values))
  const parametersKey = sql && sqlNames ? valuesOfNamed(sqlNames) : JSON.stringify(parameters)
  const ranKey = useRef<string | null>(null)
  const known = new Set(filters.map(f => f.name))
  const unknown = sql ? (sqlNames ?? []).filter(name => !known.has(name)) : unknownFilters(chart.query, filters)

  useEffect(() => {
    if (ranKey.current === parametersKey) {
      ranKey.current = null
      return
    }
    ranKey.current = null
    let live = true
    const key = String(chart.id)
    setAnswer({ status: 'running' })
    onRunning(chart.id, true)
    queue.run(key, signal => fetchChartData({
      orgSlug, dashboardId: chart.dashboard_id, chartId: chart.id, from: run.from, to: run.to, parameters, signal,
    }))
      .then(({ table, elapsedMs, parameters: names }) => {
        if (!live) return
        setAnswer({ status: 'done', table, elapsedMs })
        if (!sql || !names) return
        const next = valuesOfNamed(names)
        if (next !== parametersKey) ranKey.current = next
        setSqlNames(names)
      })
      .catch(error => live && setAnswer(isAbort(error) ? { status: 'cancelled' } : { status: 'error', message: error.message }))
      .finally(() => live && onRunning(chart.id, false))
    return () => {
      live = false
      queue.cancel(key)
      onRunning(chart.id, false)
    }
  }, [run, chart.id, chart.updated_at, parametersKey])

  return (
    <div className="flex h-full flex-col overflow-hidden border bg-card" data-chart-card={chart.title}>
      <div className="flex shrink-0 items-center gap-2 border-b px-3 py-1">
        <h2 className={cn('min-w-0 flex-1 truncate text-[13px] font-medium', editing && 'dashboard-chart-handle cursor-move')} title={chart.title}>
          {chart.title}
        </h2>
        {answer.status === 'done' && answer.elapsedMs !== null && (
          <span className="shrink-0 text-[11px] text-muted-foreground">{elapsedText(answer.elapsedMs)}</span>
        )}
        {(showProject || !project) && (
          <span className="hidden shrink-0 text-[11px] text-muted-foreground sm:inline">{project?.name ?? 'Project gone'}</span>
        )}
        <DropdownMenu>
          <DropdownMenuTrigger render={<Button variant="ghost" size="icon" className="h-6 w-6" aria-label={`Menu for ${chart.title}`} />}>
            <MoreHorizontal className="h-3.5 w-3.5" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-44">
            {project && (
              <DropdownMenuItem onClick={() => router.visit(explorerHref(orgSlug, project.slug, chart, range))}>
                <ExternalLink className="h-3.5 w-3.5" /> Open in explorer
              </DropdownMenuItem>
            )}
            <DropdownMenuItem onClick={onEdit}><Pencil className="h-3.5 w-3.5" /> Edit</DropdownMenuItem>
            <DropdownMenuItem onClick={onDuplicate}><Copy className="h-3.5 w-3.5" /> Duplicate</DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={onDelete} className="text-destructive"><Trash2 className="h-3.5 w-3.5" /> Delete</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {unknown.length > 0 && (
        <p className="shrink-0 border-b px-3 py-1 text-[11px] text-muted-foreground">
          {notItsFilters(unknown, sql ? '' : '$')}, so the chart runs {unknown.length === 1 ? 'it' : 'them'} as All.
        </p>
      )}
      <div className="min-h-0 flex-1 overflow-auto" data-chart-body>
        <ChartBody run={answer} viz={chart.viz} options={chart.options} sql={sql} />
      </div>
    </div>
  )
}
