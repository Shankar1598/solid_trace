import { Link, router, usePage } from '@inertiajs/react'
import { Workflow } from 'lucide-react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { buttonVariants } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Segmented, type SegmentedOption } from '@/components/ui/segmented'
import { rangeOfAnswer, type AnsweredRange } from '@/lib/performance'
import { runsSearch, type DispatcherNotice, type RunFilters, type RunRow, type RunState } from '@/lib/runs'
import type { RunsViewName } from '@/lib/runsBoard'
import type { TimeRange } from '@/lib/timeRange'
import type { SharedProps } from '@/types'
import { FilterSelect } from './components/FilterSelect'
import { RunsBoard } from './components/RunsBoard'
import { RunsList } from './components/RunsList'

type RunsProps =
  | { on: false; settings_path: string }
  | {
      on: true
      settings_path: string
      view: RunsViewName
      range: AnsweredRange
      filters: RunFilters
      dispatcher: DispatcherNotice
      rows: RunRow[]
      more: boolean
      projects: { name: string; slug: string }[]
      states: RunState[]
    }

const DESCRIPTION: Record<RunsViewName, string> = {
  board: 'The Active Runs of the factory in this Organization, by stage. The Runs that wait on a person come first.',
  list: 'Each Run of the factory in this Organization. Active Runs come first.',
}

const VIEWS: SegmentedOption<RunsViewName>[] = [{ value: 'board', label: 'Board' }, { value: 'list', label: 'List' }]

export default function RunsIndex({ runs }: { runs: RunsProps }) {
  return (
    <DashboardLayout>
      {runs.on ? <Runs runs={runs} /> : (
        <>
          <PageHeader title="Runs" description={DESCRIPTION.list} />
          <Off settingsPath={runs.settings_path} />
        </>
      )}
    </DashboardLayout>
  )
}

function Off({ settingsPath }: { settingsPath: string }) {
  return (
    <Card className="border-dashed" data-notice="runs-off">
      <CardContent className="flex flex-col items-center justify-center py-12 text-center">
        <Workflow className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
        <h2 className="text-lg font-medium">No Agent Project</h2>
        <p className="mb-4 max-w-md text-sm text-muted-foreground">
          The factory records each Run in the Agent Project. An Admin makes it when they turn on Agent sessions in Settings → Agent sessions.
        </p>
        <Link href={settingsPath} className={buttonVariants({ variant: 'outline' })}>Open the settings</Link>
      </CardContent>
    </Card>
  )
}

function Runs({ runs }: { runs: Extract<RunsProps, { on: true }> }) {
  const { current_org } = usePage<SharedProps>().props
  const range = rangeOfAnswer(runs.range)
  const path = `/${current_org?.slug ?? ''}/runs`
  const visit = (nextRange: TimeRange, filters: RunFilters, nextView = runs.view) =>
    router.visit(`${path}${runsSearch(nextRange, filters, nextView)}`)
  const projectFilter = (
    <FilterSelect
      label="Project"
      all="All Projects"
      value={runs.filters.project}
      options={runs.projects.map(p => ({ value: p.slug, label: p.name }))}
      onChange={value => visit(range, { ...runs.filters, project: value })}
    />
  )

  return (
    <>
      <PageHeader
        title="Runs"
        description={DESCRIPTION[runs.view]}
        actions={<Segmented label="View" value={runs.view} options={VIEWS} onChange={next => visit(range, runs.filters, next)} />}
      />
      <div className="space-y-4">
        {runs.view === 'list' ? (
          <RunsList
            projectFilter={projectFilter}
            range={range}
            filters={runs.filters}
            states={runs.states}
            dispatcher={runs.dispatcher}
            rows={runs.rows}
            more={runs.more}
            projects={runs.projects}
            path={path}
            visit={visit}
          />
        ) : (
          <>
            <div className="flex w-fit flex-wrap items-center border">{projectFilter}</div>
            <RunsBoard rows={runs.rows} more={runs.more} dispatcher={runs.dispatcher} project={runs.filters.project} path={path} machinesPath={`/${current_org?.slug ?? ''}/machines`} />
          </>
        )}
      </div>
    </>
  )
}
