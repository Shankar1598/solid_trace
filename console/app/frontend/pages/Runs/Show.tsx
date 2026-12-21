import { useRef, useState } from 'react'
import { Deferred, Link, router } from '@inertiajs/react'
import { format } from 'date-fns'
import { AlertTriangle, Check, ChevronRight, Copy, FileText, GitPullRequest, Square, X } from 'lucide-react'
import { useEvery } from '@/components/AutoRefreshPicker'
import { copyText } from '@/components/copyText'
import { Markdown } from '@/components/Markdown'
import { StateLabel, railClass } from '@/components/StateSignal'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { Panel } from '@/components/Panel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { WarningNotice } from '@/components/WarningNotice'
import {
  actorText,
  checkText,
  dataDiskStateText,
  dataDiskView,
  durationText,
  eventDetailText,
  eventKindText,
  executionDurationText,
  isEnvironment,
  startStepText,
  startedText,
  stateText,
  stateTone,
  type RunDataDisk,
  type RunEnvironment,
  type RunEvent,
  type RunExecution,
  type RunReport,
  type RunRow,
  type RunTakeOver,
  type Tone,
} from '@/lib/runs'
import { cn } from '@/lib/utils'
import { runChange, type MemoryVersion, type WithPath } from '@/lib/factoryMemory'
import {
  BOARD_IDLE,
  boardIsActive,
  boardNotice,
  boardReadResult,
  boardRefreshed,
  canReadBoard,
  lastBoard,
  nextBoardWait,
  runBoardView,
  type BoardRefreshEvent,
  type RunBoard as RunBoardData,
  type RunBoardAnswer,
} from '@/lib/runBoard'
import { RunBoard } from './components/RunBoard'

interface RunProps {
  event_store: { available: boolean; error?: string }
  run: RunRow
  project: { name: string; slug: string } | null
  executions: RunExecution[]
  events: RunEvent[]
  interventions: RunEvent[]
  report: RunReport | null
  agent_sessions: { id: string; path: string }[]
  take_over: RunTakeOver | null
  environment: RunEnvironment | null
  logs: { project: string; path: string | null } | null
  commands: Partial<Record<CommandName, string>>
  list_path: string
  stop: { can: boolean; path: string; sent_state: string | null }
}

interface RunMemory {
  versions: WithPath<MemoryVersion>[]
  error: string | null
}

function urlPath(url: string): string {
  try {
    return new URL(url).pathname.slice(1) || url
  } catch {
    return url
  }
}

interface RunDataDiskAnswer {
  disk: RunDataDisk | null
  error: string | null
}

function when(time: string | null): string {
  return time ? format(new Date(time), 'MMM d, HH:mm:ss') : '-'
}

function None({ text = 'None' }: { text?: string }) {
  return <span className="text-muted-foreground">{text}</span>
}

function useRunBoard(answer: RunBoardAnswer | null | undefined, runActive: boolean) {
  const [state, setState] = useState(BOARD_IDLE)
  const current = useRef(BOARD_IDLE)
  const last = useRef<RunBoardData | null>(null)
  last.current = lastBoard(last.current, answer)
  const step = (event: BoardRefreshEvent) => {
    current.current = boardRefreshed(current.current, event)
    setState(current.current)
  }
  const active = boardIsActive(last.current, answer, runActive)
  useEvery(nextBoardWait(state.failures), active, () => {
    if (!canReadBoard(current.current, active, document.hidden)) return
    step('read')
    router.reload({
      only: ['run_board'],
      onSuccess: page => step(boardReadResult(page.props.run_board as RunBoardAnswer | null | undefined)),
      onHttpException: () => { step('failed'); return false },
      onNetworkError: () => { step('failed'); return false },
      onFinish: () => step('finished'),
    })
  })
  return { board: last.current, notice: boardNotice(last.current, answer, state) }
}

export default function RunShow({ run: view, run_memory, run_data_disk, run_board }: {
  run: RunProps
  run_memory?: RunMemory | null
  run_data_disk?: RunDataDiskAnswer | null
  run_board?: RunBoardAnswer | null
}) {
  const run = view.run
  const { board, notice } = useRunBoard(run_board, run.active)
  const boardView = runBoardView(board)
  const tone = stateTone(run.state)
  return (
    <DashboardLayout>
      <PageHeader
        breadcrumbs={[{ label: 'Runs', href: view.list_path }, { label: run.title || run.id }]}
        title={run.title || 'Run'}
        tabTitle="Run"
        description={
          <span className="mt-1 flex flex-wrap items-center gap-x-4 gap-y-1.5">
            <span className="inline-flex flex-wrap items-baseline gap-x-2">
              <StateLabel tone={tone} live={run.state === 'running'}>{stateText(run.state)}</StateLabel>
              {run.reason && <span className="text-sm" data-run="reason">{run.reason}</span>}
            </span>
            {run.active && <span className="text-xs">Active</span>}
            {run.closed && <span className="border px-1 text-xs">Closed</span>}
            <span className="text-xs">{startedText(run)}</span>
            <span className="font-mono text-xs">{run.id}</span>
          </span>
        }
        actions={view.stop.can && <StopButton path={view.stop.path} />}
      />
      <div className="space-y-4">
        {boardView && <RunBoard view={boardView} notice={notice} />}
        {!view.event_store.available && (
          <Card className="border-destructive/40" data-notice="event-store-error">
            <CardContent className="flex items-start gap-2 py-4 text-sm text-destructive">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
              {view.event_store.error}
            </CardContent>
          </Card>
        )}
        {view.event_store.available && (
          <>
            {view.stop.sent_state && view.stop.sent_state !== run.state && (
              <div className="border border-info/40 bg-info/10 px-3 py-2 text-sm" data-notice="stop-sent">
                The Dispatcher says that the Run is {stateText(view.stop.sent_state).toLowerCase()}. The stop event shows here when it arrives.
              </div>
            )}
            <div className="flex flex-col gap-4 xl:grid xl:grid-cols-[minmax(0,1fr)_22rem] xl:grid-rows-[auto_1fr] xl:items-start">
              <div className="min-w-0 space-y-4 max-xl:order-1 xl:col-start-1">
                {view.take_over && <TakeOver takeOver={view.take_over} />}
                {view.environment && <Environment run={run} environment={view.environment} dataDisk={run_data_disk} listPath={view.list_path} />}
                {!isEnvironment(run) && (view.report
                  ? <Report report={view.report} message={view.commands.message} />
                  : <Section title="Report"><None text={run.active ? 'No report yet. The agent writes one when it ends its work or needs a person.' : 'The agent wrote no report.'} /></Section>)}
              </div>
              <div className="min-w-0 max-xl:contents xl:col-start-2 xl:row-span-2 xl:row-start-1 xl:space-y-4">
                <div className="max-xl:order-2"><Facts view={view} /></div>
                <div className="max-xl:order-4"><Commands commands={view.commands} /></div>
              </div>
              <div className="min-w-0 space-y-4 max-xl:order-3 xl:col-start-1">
                <Executions executions={view.executions} />
                {!isEnvironment(run) && (
                  <Deferred data="run_memory" fallback={<Section title="Memory"><None text="Loading the Factory memory…" /></Section>}>
                    {run_memory ? <Memory memory={run_memory} /> : <></>}
                  </Deferred>
                )}
                <Events title="Interventions" events={view.interventions} empty="No person steered this Run." />
                <Events title="Events" events={view.events} empty="No events." start={view.events[0]?.time} />
              </div>
            </div>
          </>
        )}
      </div>
    </DashboardLayout>
  )
}

function Memory({ memory }: { memory: RunMemory }) {
  return (
    <Section title="Memory">
      {memory.error && <WarningNotice notice="dispatcher-error">The Dispatcher did not give the Run's Factory memory: {memory.error}</WarningNotice>}
      {!memory.error && memory.versions.length === 0 && <None text="This Run wrote no Factory memory." />}
      {memory.versions.length > 0 && (
        <div className="overflow-x-auto border">
          <Table aria-label="Memory">
            <TableHeader>
              <TableRow>
                <TableHead>File</TableHead>
                <TableHead>Version</TableHead>
                <TableHead>Change</TableHead>
                <TableHead className="max-sm:hidden">Written</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {memory.versions.map(version => (
                <TableRow key={`${version.project}/${version.name}/${version.version}`} data-memory={version.name}>
                  <TableCell><Link href={version.path} className="font-mono text-xs underline underline-offset-2">{version.name}</Link></TableCell>
                  <TableCell className="font-mono text-xs">{version.version}</TableCell>
                  <TableCell>{runChange(version)}</TableCell>
                  <TableCell className="font-mono text-xs whitespace-nowrap max-sm:hidden">{when(version.written_at)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </Section>
  )
}

function StopButton({ path }: { path: string }) {
  const stop = () => {
    if (window.confirm('Stop this Run? Its Execution ends, and the Run is stopped.')) router.post(path)
  }
  return (
    <Button variant="destructive" onClick={stop} data-action="stop-run">
      <Square className="h-4 w-4" aria-hidden /> Stop
    </Button>
  )
}

function Section({ title, children, actions }: { title: string; children: React.ReactNode; actions?: React.ReactNode }) {
  return (
    <Panel title={title} actions={actions} data-section={title.toLowerCase()}>
      <div className="p-4 text-sm">{children}</div>
    </Panel>
  )
}

function CopyButton({ text, what }: { text: string; what: string }) {
  return (
    <Button variant="ghost" size="icon-sm" aria-label={`Copy the ${what.toLowerCase()}`} title={`Copy the ${what.toLowerCase()}`} onClick={() => copyText(text, what)}>
      <Copy aria-hidden />
    </Button>
  )
}

function CommandLine({ command, what }: { command: string; what: string }) {
  return (
    <div className="flex items-start gap-1 border bg-muted/50 py-1 pr-1 pl-2.5">
      <code className="min-w-0 flex-1 py-1 font-mono text-xs break-words whitespace-pre-wrap">{command}</code>
      <CopyButton text={command} what={what} />
    </div>
  )
}

function TakeOver({ takeOver }: { takeOver: RunTakeOver }) {
  return (
    <Section title="Take-over">
      <p className="mb-2">
        {actorText(takeOver.by)} took over this Run. Its Agent session continues in a terminal on{' '}
        <span className="font-mono text-xs" data-take-over="vm">{takeOver.vm ?? 'its VM'}</span>.
      </p>
      {takeOver.attach
        ? <div><span className="text-muted-foreground">Attach with: </span><code className="bg-muted px-1.5 py-0.5 text-xs break-words whitespace-pre-wrap" data-take-over="attach">{takeOver.attach}</code></div>
        : <None text="The attach command is not known yet." />}
    </Section>
  )
}

function Environment({ run, environment, dataDisk, listPath }: {
  run: RunRow
  environment: RunEnvironment
  dataDisk?: RunDataDiskAnswer | null
  listPath: string
}) {
  return (
    <Section title="Dev environment">
      <dl className="mb-3 grid gap-x-6 gap-y-2 sm:grid-cols-[10rem_1fr]">
        <dt className="text-muted-foreground">Machine kind</dt>
        <dd className="font-mono text-xs" data-environment="machine-kind">{run.machine_kind || '-'}</dd>
        <dt className="text-muted-foreground">VM</dt>
        <dd className="font-mono text-xs" data-environment="vm">{run.vm || '-'}</dd>
        <dt className="text-muted-foreground">Attach with</dt>
        <dd className="min-w-0">
          {environment.attach
            ? <code className="bg-muted px-1.5 py-0.5 text-xs break-words whitespace-pre-wrap" data-environment="attach">{environment.attach}</code>
            : <None text="No attach command: the shell does not run." />}
          {environment.attach && !environment.ready && (
            <p className="mt-1 text-xs text-muted-foreground" data-environment="not-ready">The shell is not ready yet: the clone and the setup command run first.</p>
          )}
        </dd>
        <Deferred data="run_data_disk" fallback={<><dt className="text-muted-foreground">Data disk</dt><dd><None text="Loading the data disk…" /></dd></>}>
          {dataDisk ? <DataDisk answer={dataDisk} listPath={listPath} /> : <></>}
        </Deferred>
      </dl>
      <h3 className="mb-1 font-medium">Start steps</h3>
      {environment.start_steps.length === 0 ? <None text="No step yet." /> : (
        <ol className="space-y-1">
          {environment.start_steps.map(step => (
            <li key={step.name} data-start-step={step.name} className="flex flex-wrap items-baseline gap-x-3">
              <span className="font-mono text-xs whitespace-nowrap text-muted-foreground">{when(step.time)}</span>
              <span className="font-medium">{startStepText(step.name)}</span>
              {step.seconds !== null && <span className="text-muted-foreground">after {durationText(step.seconds)}</span>}
            </li>
          ))}
        </ol>
      )}
    </Section>
  )
}

function DataDisk({ answer, listPath }: { answer: RunDataDiskAnswer; listPath: string }) {
  const view = dataDiskView(answer)
  return (
    <>
      <dt className="text-muted-foreground">Data disk</dt>
      <dd className="min-w-0" data-environment="data-disk">
        {view.kind === 'error' && <span className="text-destructive">The Dispatcher did not give the data disk: {view.error}</span>}
        {view.kind === 'none' && <None text="No data disk yet: the Dispatcher gives one at the create of the VM." />}
        {view.kind === 'disk' && (
          <>
            <span className="font-mono text-xs" data-data-disk={view.disk.name}>{view.disk.name}</span>{' '}
            <span className="text-muted-foreground" data-data-disk-origin>
              {view.disk.new
                ? 'new: this Run made it'
                : <>reused: made by Run <Link href={`${listPath}/${encodeURIComponent(view.disk.run)}`} className="font-mono text-xs underline">{view.disk.run}</Link></>}
            </span>
            {' · '}
            <span className="text-muted-foreground" data-data-disk-state>{dataDiskStateText(view.disk, when)}</span>
            {view.notes.length > 0 && (
              <p className="mt-1 text-xs text-muted-foreground" data-data-disk-notes>{view.notes.join(' ')}</p>
            )}
          </>
        )}
      </dd>
    </>
  )
}

function Facts({ view }: { view: RunProps }) {
  const run = view.run
  const facts: [string, React.ReactNode][] = [
    ['Trigger', run.trigger || <None />],
    ['Started by', actorText(run.actor)],
    ['Project', view.project?.name ?? (run.project || <None />)],
    ['Repository', <span className="font-mono text-xs [overflow-wrap:anywhere]" title={run.repository}>{run.repository.split('/').slice(1).join('/') || run.repository}</span>],
    ['Folder', run.folder ? <span className="font-mono text-xs">{run.folder}</span> : <None text="The root" />],
    ['Base branch', run.base_branch ? <span className="font-mono text-xs">{run.base_branch}</span> : <None text="The default branch" />],
  ]
  if (view.logs) facts.push(['Logs', view.logs.path
    ? <Link href={view.logs.path} className="underline underline-offset-2">Run Logs in {view.logs.project}</Link>
    : <None text={`No Project ${view.logs.project} in this Organization`} />])
  if (!isEnvironment(run)) facts.push(
    ['PR', run.pr.url
      ? (
        <a href={run.pr.url} className="inline-flex items-start gap-1.5 underline-offset-2 hover:underline" target="_blank" rel="noreferrer">
          <GitPullRequest className={cn('mt-0.5 size-3.5 shrink-0', run.pr.outcome === 'merged' ? 'text-success' : run.pr.outcome ? 'text-muted-foreground' : 'text-info')} aria-hidden />
          <span className="min-w-0 [overflow-wrap:anywhere]"><span className="underline" title={run.pr.url}>{urlPath(run.pr.url)}</span>{run.pr.outcome ? ` (${run.pr.outcome})` : ' (open)'}</span>
        </a>
      )
      : <None text="No PR" />],
    ['Model', run.model ? <span className="font-mono text-xs">{run.model}</span> : <None text="From the factory file" />],
    ['Effort', run.effort ? <span className="font-mono text-xs">{run.effort}</span> : <None text="From the factory file" />],
    ['Agent sessions', view.agent_sessions.length
      ? <span className="flex flex-col gap-0.5">{view.agent_sessions.map(s => <Link key={s.id} href={s.path} className="truncate font-mono text-xs underline underline-offset-2" title={s.id}>{s.id}</Link>)}</span>
      : <None />],
  )
  return (
    <Section title="Run">
      <dl className="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-x-4 gap-y-2.5">
        {facts.map(([label, value]) => (
          <div key={label} className="contents">
            <dt className="text-muted-foreground">{label}</dt>
            <dd className="min-w-0 break-words">{value}</dd>
          </div>
        ))}
      </dl>
    </Section>
  )
}

function Executions({ executions }: { executions: RunExecution[] }) {
  return (
    <Section title="Executions">
      {executions.length === 0 ? <None text="No Execution yet." /> : (
        <>
        <ul className="space-y-2 sm:hidden">
          {executions.map(e => (
            <li key={e.id} data-execution-card={e.id} className="border p-2">
              <dl className="grid grid-cols-[5rem_1fr] gap-x-3 gap-y-1 text-xs">
                <dt className="text-muted-foreground">Start</dt><dd className="font-mono">{when(e.start)}</dd>
                <dt className="text-muted-foreground">End</dt><dd className="font-mono">{when(e.end)}</dd>
                <dt className="text-muted-foreground">Duration</dt><dd>{executionDurationText(e)}</dd>
                <dt className="text-muted-foreground">Reason</dt>
                <dd>{e.reason ?? '-'}{e.exit_code !== null && <span className="text-muted-foreground"> (exit code {e.exit_code})</span>}</dd>
                <dt className="text-muted-foreground">Account</dt><dd className="font-mono break-words">{e.account ?? '-'}</dd>
                <dt className="text-muted-foreground">VM</dt><dd className="font-mono break-words">{e.vm ?? '-'}</dd>
                <dt className="text-muted-foreground">Form</dt><dd>{e.form === 'interactive' ? 'Take-over' : 'Headless'}</dd>
              </dl>
            </li>
          ))}
        </ul>
        <div className="hidden overflow-x-auto border sm:block">
          <Table aria-label="Executions">
            <TableHeader>
              <TableRow>
                <TableHead>Start</TableHead>
                <TableHead>Duration</TableHead>
                <TableHead>Reason</TableHead>
                <TableHead>Machine</TableHead>
                <TableHead>Form</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {executions.map(e => (
                <TableRow key={e.id} data-execution={e.id}>
                  <TableCell className="font-mono text-xs whitespace-nowrap" title={e.end ? `Ended ${when(e.end)}` : undefined}>{when(e.start)}</TableCell>
                  <TableCell className="text-xs whitespace-nowrap">
                    {e.live ? <StateLabel tone="info" live className="text-xs">Live</StateLabel> : executionDurationText(e)}
                  </TableCell>
                  <TableCell className="text-xs whitespace-normal">{e.reason ?? <None text="-" />}{e.exit_code !== null && <span className="text-muted-foreground"> (exit code {e.exit_code})</span>}</TableCell>
                  <TableCell className="font-mono text-xs whitespace-normal">
                    <div>{e.account ?? '-'}</div>
                    <div className="break-all text-muted-foreground">{e.vm ?? '-'}</div>
                  </TableCell>
                  <TableCell className="text-xs">{e.form === 'interactive' ? 'Take-over' : 'Headless'}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
        </>
      )}
    </Section>
  )
}

const OUTCOME_TONE: Record<string, Tone> = { done: 'ok', failed: 'error' }

function Report({ report, message }: { report: RunReport; message?: string }) {
  const images = report.artifacts.filter(e => e.image)
  const files = report.artifacts.filter(e => !e.image)
  const tone = OUTCOME_TONE[report.outcome] ?? 'warn'
  return (
    <Section title="Report">
      <div className="space-y-5">
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-3">
            <StateLabel tone={tone}>{eventKindText(report.outcome || 'report')}</StateLabel>
            {report.no_artifacts && <Badge variant="warn" data-flag="no-artifacts">no artifacts</Badge>}
          </div>
          {report.summary && <p className="max-w-[72ch] text-base leading-relaxed">{report.summary}</p>}
        </div>
        {report.question && (
          <div className={cn('space-y-3 bg-warning/5 py-3 pr-3 pl-4', railClass('warn'))} data-report="question">
            <div>
              <div className="mb-1 text-xs font-medium text-warning">The agent asks</div>
              <p className="max-w-[68ch] text-base leading-snug font-medium whitespace-pre-wrap">{report.question}</p>
            </div>
            {message && (
              <div className="space-y-1">
                <div className="text-xs text-muted-foreground">Answer from a terminal:</div>
                <CommandLine command={message} what="Command" />
              </div>
            )}
          </div>
        )}
        {report.cause_report && (
          <div>
            <h3 className="mb-1.5 font-medium">Cause report</h3>
            <p className="max-w-[72ch] whitespace-pre-wrap">{report.cause_report}</p>
          </div>
        )}
        <div>
          <h3 className="mb-1.5 font-medium">Checks</h3>
          {report.checks.length === 0 ? <None text="No checks." /> : (
            <ul className="divide-y border">
              {report.checks.map((c, i) => (
                <li key={`${c.name}-${i}`} data-check={c.name ?? c.command} className={cn('px-3 py-2', railClass(c.passed ? 'ok' : 'error'))}>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                    {c.passed
                      ? <Check className="size-4 shrink-0 text-success" aria-hidden />
                      : <X className="size-4 shrink-0 text-destructive" aria-hidden />}
                    <span className={cn('text-xs font-medium', c.passed ? 'text-success' : 'text-destructive')}>{checkText(c)}</span>
                    {c.name && <span className="font-medium">{c.name}</span>}
                    <code className="min-w-0 font-mono text-xs break-all text-muted-foreground">{c.command}</code>
                  </div>
                  {c.output_tail && (
                    <details className="mt-2" open={!c.passed}>
                      <summary className="cursor-pointer text-xs text-muted-foreground hover:text-foreground">Output</summary>
                      <pre className="mt-1.5 max-h-64 overflow-auto bg-muted p-2 font-mono text-xs whitespace-pre-wrap">{c.output_tail}</pre>
                    </details>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
        <div>
          <h3 className="mb-1.5 font-medium">Artifacts</h3>
          {report.artifacts.length === 0 && <None text="No Run artifacts." />}
          {images.length > 0 && (
            <div className="mb-3 grid gap-3 sm:grid-cols-2">
              {images.map(e => (
                <figure key={e.path} className="border bg-muted/30">
                  <a href={e.url} target="_blank" rel="noreferrer"><img src={e.url} alt={e.path} className="max-h-[32rem] w-full object-contain" data-artifact={e.path} /></a>
                  <figcaption className="border-t px-2 py-1 font-mono text-xs text-muted-foreground">{e.path}</figcaption>
                </figure>
              ))}
            </div>
          )}
          {files.length > 0 && (
            <ul className="flex flex-wrap gap-2">
              {files.map(e => (
                <li key={e.path}>
                  <a href={e.url} className="inline-flex items-center gap-1.5 border px-2 py-1 font-mono text-xs hover:bg-muted">
                    <FileText className="size-3.5 text-muted-foreground" aria-hidden />{e.path}
                  </a>
                </li>
              ))}
            </ul>
          )}
        </div>
        <div>
          {report.report_md !== null
            ? (
              <details className="group border">
                <summary className="flex cursor-pointer items-center gap-2 px-3 py-2 font-medium hover:bg-muted/50">
                  <ChevronRight className="size-4 text-muted-foreground transition-transform group-open:rotate-90 motion-reduce:transition-none" aria-hidden />
                  artifacts/report.md
                  <span className="text-xs font-normal text-muted-foreground">The agent's full report</span>
                </summary>
                <div className="max-h-[40rem] overflow-auto border-t p-4 text-sm leading-relaxed" data-artifact="report.md">
                  <Markdown text={report.report_md} />
                </div>
              </details>
            )
            : (
              <>
                <h3 className="mb-1.5 font-medium">artifacts/report.md</h3>
                <None text={report.report_md_error ?? 'No artifacts/report.md.'} />
              </>
            )}
        </div>
      </div>
    </Section>
  )
}

function Events({ title, events, empty, start }: { title: string; events: RunEvent[]; empty: string; start?: string }) {
  return (
    <Section title={title}>
      {events.length === 0 ? <None text={empty} /> : (
        <ol>
          {events.map(e => (
            <li
              key={`${title}-${e.seq}`}
              data-event={e.kind}
              className="relative grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 pb-3 last:pb-0 after:absolute after:top-4 after:bottom-0 after:left-[3px] after:w-px after:bg-muted-foreground/25 last:after:hidden"
            >
              <span aria-hidden className={cn('mt-1.5 size-[7px] rounded-full ring-2 ring-card', eventDot(e))} />
              <div className="min-w-0">
                <div className="flex flex-wrap items-baseline gap-x-2">
                  <span className="font-medium">{eventKindText(e.kind)}</span>
                  {e.intervention && <span>by {actorText(e.actor)}</span>}
                  <time dateTime={e.time} className="ml-auto font-mono text-xs whitespace-nowrap text-muted-foreground" title={when(e.time)}>
                    {start ? `+${durationText(Math.max(0, Math.round((Date.parse(e.time) - Date.parse(start)) / 1000)))}` : when(e.time)}
                    <span className="max-sm:hidden"> · {format(new Date(e.time), 'HH:mm:ss')}</span>
                  </time>
                </div>
                {e.detail && <div className="min-w-0 break-words text-muted-foreground">{eventDetailText(e.kind, e.detail)}</div>}
                {e.reason && e.reason !== e.detail && <div className="text-xs text-muted-foreground">({e.reason})</div>}
              </div>
            </li>
          ))}
        </ol>
      )}
    </Section>
  )
}

function eventDot(e: RunEvent): string {
  if (e.intervention) return 'bg-warning'
  if (e.kind === 'report' || e.kind.startsWith('pr_')) return 'bg-success'
  if (e.kind === 'stop' || e.state === 'failed') return 'bg-destructive'
  return 'bg-muted-foreground'
}

type CommandName = 'message' | 'take_over' | 'hand_back' | 'stop' | 'environments'

const COMMAND_LABELS: [CommandName, string][] = [
  ['message', 'Message the Run'], ['take_over', 'Take over the Run'], ['hand_back', 'Hand the Run back'],
  ['stop', 'Stop the Run'], ['environments', 'List your dev environments'],
]

function Commands({ commands }: { commands: RunProps['commands'] }) {
  const rows = COMMAND_LABELS.flatMap(([name, label]): [string, string][] => {
    const command = commands[name]
    return command ? [[label, command]] : []
  })
  return (
    <Section title="CLI commands">
      <dl className="space-y-3">
        {rows.map(([label, command]) => (
          <div key={label}>
            <dt className="mb-1 text-xs text-muted-foreground">{label}</dt>
            <dd><CommandLine command={command} what="Command" /></dd>
          </div>
        ))}
      </dl>
    </Section>
  )
}
