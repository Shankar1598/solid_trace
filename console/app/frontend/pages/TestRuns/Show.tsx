import type { ReactNode } from 'react'
import { Link, router, usePage } from '@inertiajs/react'
import { Copy, ScrollText } from 'lucide-react'
import { copyText } from '@/components/copyText'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { Badge } from '@/components/ui/badge'
import { Button, buttonVariants } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import {
  progress, refList, refParts, runAgainText, specsToRunAgain, stateText, stateTone, testRunLogsPath, testRunPath, testRunsPath, timeText,
  type TestRun, type TestRunPage, type TestRunRow,
} from '@/lib/testRuns'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'
import { Blueprint } from './components/Blueprint'
import { Cases } from './components/Cases'
import { EventStoreAlert } from './components/EventStoreAlert'
import { BlocksKey, PartTracks } from './components/PartTracks'
import { Suites } from './components/Suites'
import { useTestRunsRefresh } from './components/useTestRunsRefresh'

type OtherRun = Pick<TestRunRow, 'id' | 'started_at'>

export default function TestRunsShow({ test_run, other_runs = [] }: { test_run: TestRunPage; other_runs?: OtherRun[] }) {
  const org = usePage<SharedProps>().props.current_org?.slug ?? ''
  const { project, event_store, run_id, run } = useTestRunsRefresh('test_run', test_run, answer => answer.run?.active === true)
  const breadcrumbs = [{ label: 'Test runs', href: testRunsPath(org, project.slug) }, { label: run_id }]
  const runAgain = run ? specsToRunAgain(run) : []
  const open = (id: string | null) => {
    const other = other_runs.find(found => found.id === id)
    if (other) router.visit(testRunPath(org, project.slug, other))
  }

  return (
    <DashboardLayout>
      <PageHeader
        title={<span className="font-mono">{run_id}</span>}
        tabTitle={`${run_id} · Test runs`}
        breadcrumbs={breadcrumbs}
        badge={run && <Badge variant={stateTone(run.state)} dot>{stateText(run.state)}</Badge>}
        description={run && <span className="font-mono text-xs">{timeText(run.started_at)}</span>}
        actions={run && (
          <>
            {other_runs.length > 1 && (
              <div className="border">
                <Select value={run_id} onValueChange={open}>
                  <SelectTrigger aria-label="Test run" className="border-0 font-mono"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    {other_runs.map(({ id }) => <SelectItem key={id} value={id} className="font-mono">{id}</SelectItem>)}
                  </SelectContent>
                </Select>
              </div>
            )}
            {runAgain.length > 0 && (
              <Button variant="outline" title="Copies their spec paths, with a space between them, to run them again"
                onClick={() => copyText(runAgain.join(' '), runAgainText(run))}>
                <Copy aria-hidden />
                Copy {runAgainText(run)}
              </Button>
            )}
            <Link href={testRunLogsPath(org, project.slug, run)} className={buttonVariants({ variant: 'outline' })}>
              <ScrollText aria-hidden />
              View Logs
            </Link>
          </>
        )}
      />
      <div className="space-y-6">
        <EventStoreAlert state={event_store} />
        {run ? <Run key={run.id} run={run} /> : event_store.available && (
          <Card className="border-dashed" data-notice="no-test-run">
            <CardContent className="py-12 text-center text-sm text-muted-foreground">
              {project.name} has no Logs of a test run with this id.
            </CardContent>
          </Card>
        )}
      </div>
    </DashboardLayout>
  )
}

function Run({ run }: { run: TestRun }) {
  return (
    <>
      <Numbers run={run} />
      <Cases title="Failed cases" cases={run.failed_cases} empty="No case failed." />
      {run.flaky_cases.length > 0 && <Cases title="Flaky cases" cases={run.flaky_cases} />}
      {run.errors.length > 0 && (
        <section className="space-y-2" aria-labelledby="batch-errors">
          <h2 id="batch-errors" className="text-sm font-semibold">Errors outside a case</h2>
          {run.errors.map((error, index) => (
            <div key={index} className="border p-3">
              <p className="text-xs text-muted-foreground">Part <span className="font-mono">{error.batch}</span></p>
              <pre className="whitespace-pre-wrap break-words font-mono text-xs">{error.error}</pre>
            </div>
          ))}
        </section>
      )}
      {/* The wall is dark in both themes, so the text on it always takes the dark theme's colours. Its
          lighter grey is not on the element with `dark`: there the theme's own grey wins. */}
      <section className="dark relative overflow-hidden border bg-background p-4 text-foreground" aria-labelledby="progress">
        <Blueprint />
        <div className="relative space-y-3 [--muted-foreground:oklch(0.78_0_0)]">
          <h2 id="progress" className="text-sm font-semibold">Progress of the parts</h2>
          <PartTracks run={run} />
          <BlocksKey />
        </div>
      </section>
      <Suites run={run} />
      <Tested refs={refList(run.refs)} />
    </>
  )
}

function Numbers({ run }: { run: TestRun }) {
  const number = (value: number) => value.toLocaleString('en-US')
  const numbers: [string, ReactNode, string?][] = [
    [`cases done, ${Math.floor(progress(run.done, run.planned))}%`, `${number(run.done)} of ${number(run.planned)}`],
    ['suites done', number(run.suites_done)],
    ['passed', number(run.passed)],
    ['failed', number(run.failed), run.failed > 0 ? 'text-destructive' : undefined],
    ['flaky', number(run.flaky)],
    ['skipped', number(run.skipped)],
  ]
  return (
    <dl className="grid grid-cols-2 gap-x-6 gap-y-4 border p-4 sm:grid-cols-3 lg:flex lg:justify-between" aria-label="Numbers">
      {numbers.map(([label, value, className]) => (
        <div key={label} className="flex flex-col-reverse first:col-span-full">
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className={cn('font-mono text-2xl font-semibold whitespace-nowrap tabular-nums', className)}>{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function Tested({ refs }: { refs: string[] }) {
  if (refs.length === 0) return null
  return (
    <section className="space-y-2" aria-labelledby="tested">
      <h2 id="tested" className="text-sm font-semibold">What was tested</h2>
      <div className="border">
        <Table aria-labelledby="tested">
          <TableHeader>
            <TableRow><TableHead>App</TableHead><TableHead>Branch</TableHead><TableHead>Commit</TableHead></TableRow>
          </TableHeader>
          <TableBody>
            {refs.map(ref => {
              const { name, branch, commit } = refParts(ref)
              return (
                <TableRow key={ref} className="font-mono">
                  <TableCell>{name}</TableCell>
                  <TableCell className="whitespace-normal break-all">{branch}</TableCell>
                  <TableCell>{commit}</TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
    </section>
  )
}
