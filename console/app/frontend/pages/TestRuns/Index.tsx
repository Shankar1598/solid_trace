import { useState } from 'react'
import { Link, router, usePage } from '@inertiajs/react'
import { FlagTriangleRight } from 'lucide-react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { Badge } from '@/components/ui/badge'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import {
  isComplete, progress, progressText, refList, searchRuns, stateText, stateTone, testRunPath, testRunsPath, timeText,
  type TestRunList,
} from '@/lib/testRuns'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'
import { EventStoreAlert } from './components/EventStoreAlert'
import { Track } from './components/Track'
import { useTestRunsRefresh } from './components/useTestRunsRefresh'

const WIDE = 'hidden md:table-cell'

export default function TestRunsIndex({ test_runs }: { test_runs: TestRunList }) {
  const { current_org, org_projects } = usePage<SharedProps>().props
  const org = current_org?.slug ?? ''
  const { project, event_store, runs } = useTestRunsRefresh('test_runs', test_runs, answer => answer.runs.some(run => run.active))
  const [search, setSearch] = useState('')
  const shown = searchRuns(runs, search)
  const projects = Object.fromEntries((org_projects ?? []).map(p => [p.slug, p.name]))

  return (
    <DashboardLayout>
      <PageHeader
        title="Test runs"
        tabTitle={`Test runs · ${project.name}`}
        description="The test runs of the last 14 days, read from the Project's Logs."
      />
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-2">
          <div className="border">
            <Select value={project.slug} items={projects} onValueChange={slug => slug && router.visit(testRunsPath(org, slug))}>
              <SelectTrigger aria-label="Project" className="border-0"><SelectValue /></SelectTrigger>
              <SelectContent>
                {Object.entries(projects).map(([slug, name]) => <SelectItem key={slug} value={slug}>{name}</SelectItem>)}
              </SelectContent>
            </Select>
          </div>
          <Input type="search" aria-label="Search by run id" placeholder="Search by run id" className="max-w-xs"
            value={search} onChange={event => setSearch(event.target.value)} />
        </div>

        <EventStoreAlert state={event_store} />

        {event_store.available && runs.length === 0 ? (
          <Card className="border-dashed" data-notice="no-test-runs">
            <CardContent className="flex flex-col items-center justify-center py-12 text-center">
              <FlagTriangleRight className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
              <h2 className="text-lg font-medium">No test runs in the last 14 days</h2>
              <p className="max-w-md text-sm text-muted-foreground">
                A test run shows here when {project.name} gets a Log with a <code className="font-mono">run_id</code> and a test event.
              </p>
            </CardContent>
          </Card>
        ) : runs.length > 0 && shown.length === 0 ? (
          <p className="text-sm text-muted-foreground">No run id contains “{search.trim()}”.</p>
        ) : shown.length > 0 && (
          <div className="border">
            <Table aria-label="Test runs">
              <TableHeader>
                <TableRow>
                  <TableHead>Run</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead className={WIDE}>Progress</TableHead>
                  <TableHead className={cn(WIDE, 'text-right')}>Suites done</TableHead>
                  <TableHead className="text-right">Failed</TableHead>
                  <TableHead className={cn(WIDE, 'text-right')}>Flaky</TableHead>
                  <TableHead className={cn(WIDE, 'text-right')}>Parts ended</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {shown.map(run => (
                  <TableRow key={run.id} data-test-run={run.id}>
                    <TableCell className="max-w-[10rem] md:max-w-[20rem]">
                      <Link href={testRunPath(org, project.slug, run)} className="block truncate font-mono font-medium hover:underline" title={run.id}>
                        {run.id}
                      </Link>
                      <div className="truncate font-mono text-xs text-muted-foreground" title={refList(run.refs).join('\n')}>
                        {[timeText(run.started_at), ...refList(run.refs)].join(' · ')}
                      </div>
                    </TableCell>
                    <TableCell><Badge variant={stateTone(run.state)} dot>{stateText(run.state)}</Badge></TableCell>
                    <TableCell className={cn(WIDE, 'w-[32%] min-w-[200px]')}>
                      <Track percent={progress(run.done, run.planned)} finished={isComplete(run.state)}
                        tone={run.state === 'not_complete' ? 'warn' : isComplete(run.state) ? 'ok' : 'run'} />
                      <div className="pt-1 font-mono text-xs text-muted-foreground">{progressText(run.done, run.planned)}</div>
                    </TableCell>
                    <TableCell className={cn(WIDE, 'text-right font-mono tabular-nums')}>{run.suites_done}</TableCell>
                    <TableCell className={cn('text-right font-mono tabular-nums', run.failed > 0 && 'font-semibold text-destructive')}>{run.failed}</TableCell>
                    <TableCell className={cn(WIDE, 'text-right font-mono tabular-nums')}>{run.flaky}</TableCell>
                    <TableCell className={cn(WIDE, 'whitespace-nowrap text-right font-mono tabular-nums')}>{run.parts_ended} of {run.parts}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </div>
    </DashboardLayout>
  )
}
