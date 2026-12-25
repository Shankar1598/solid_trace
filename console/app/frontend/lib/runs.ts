import type { RunsViewName } from './runsBoard'
import type { TimeRange } from './timeRange'

export type RunState =
  | 'queued'
  | 'running'
  | 'waiting_on_person'
  | 'waiting_on_account_limit'
  | 'taken_over'
  | 'done'
  | 'failed'
  | 'stopped'

export interface RunFilters {
  project: string | null
  state: RunState | null
}

export interface RunActor {
  kind: string
  id: string
  name: string
}

// A subagent that the agent of a Run started, with the keys of the Dispatcher.
export interface Subagent {
  execution_id: string
  description: string
  agent_type: string
  model: string
  ticket: string
  role: string
  started_at: string
  ended_at: string | null
  working: boolean
}

export function subagentLabel({ ticket, role, description, agent_type }: Subagent): string {
  return ticket ? `${ticket} ${role}` : description || agent_type
}

export interface RunRow {
  id: string
  time: string
  time_estimated: boolean
  state: string
  reason: string
  project: string
  repository: string
  folder: string
  base_branch?: string
  trigger: string
  title: string
  question?: string
  run_kind: string
  machine_kind?: string
  vm?: string
  model?: string
  effort?: string
  actor: RunActor
  pr: { url: string; outcome: string }
  executions: number
  stage: string
  tickets: number | null
  tickets_done: number | null
  active: boolean
  closed: boolean
  // The subagents that work now.
  subagents?: Subagent[]
}

export interface DispatcherNotice {
  state: 'ok' | 'off' | 'not_found' | 'unreachable' | 'refused' | 'upgrade'
  title: string | null
  message: string | null
}

export const RUN_KINDS = { task: 'task', environment: 'environment' } as const

export function isEnvironment(run: Pick<RunRow, 'run_kind'>): boolean {
  return run.run_kind === RUN_KINDS.environment
}

export interface RunStartStep {
  name: string
  time: string
  seconds: number | null
}

export interface RunEnvironment {
  attach: string | null
  ready: boolean
  start_steps: RunStartStep[]
}

export interface RunDataDisk {
  name: string
  run: string
  new: boolean
  used: boolean
  next: boolean
  deletes_at: string | null
  deleted_at: string | null
}

export const WAITING_ON_PERSON: RunState = 'waiting_on_person'

const STATE_TEXT: Record<RunState, string> = {
  queued: 'Queued',
  running: 'Running',
  waiting_on_person: 'Waiting on a person',
  waiting_on_account_limit: 'Waiting on an account limit',
  taken_over: 'Taken over',
  done: 'Done',
  failed: 'Failed',
  stopped: 'Stopped',
}

export type Tone = 'neutral' | 'info' | 'warn' | 'error' | 'ok'

const STATE_TONE: Record<RunState, Tone> = {
  queued: 'info',
  running: 'info',
  waiting_on_person: 'warn',
  waiting_on_account_limit: 'warn',
  taken_over: 'info',
  done: 'ok',
  failed: 'error',
  stopped: 'neutral',
}

function isRunState(state: string): state is RunState {
  return Object.hasOwn(STATE_TEXT, state)
}

export function stateText(state: string): string {
  return isRunState(state) ? STATE_TEXT[state] : state
}

export function stateTone(state: string): Tone {
  return isRunState(state) ? STATE_TONE[state] : 'neutral'
}

const TRIGGER_TEXT: Record<string, string> = { schedule: 'Schedule', webhook: 'Webhook', tracker: 'Tracker' }

export function startedText(run: Pick<RunRow, 'trigger' | 'actor'>): string {
  if (run.trigger === 'person' || !run.trigger) return `Started by ${actorText(run.actor)}`
  return `${Object.hasOwn(TRIGGER_TEXT, run.trigger) ? TRIGGER_TEXT[run.trigger] : run.trigger}: ${actorText(run.actor)}`
}

export function actorText(actor: RunActor): string {
  if (actor.name) return actor.name
  const text = [actor.kind, actor.id].filter(Boolean).join(' ')
  return text || 'Unknown'
}

export function waitingOnPersonFilters(filters: RunFilters): RunFilters {
  return { ...filters, state: filters.state === WAITING_ON_PERSON ? null : WAITING_ON_PERSON }
}

export interface RunExecution {
  id: string
  start: string | null
  end: string | null
  reason: string | null
  exit_code: number | null
  account: string | null
  vm: string | null
  form: string
  attach: string | null
  duration_seconds: number | null
  live: boolean
}

export interface RunTakeOver {
  vm: string | null
  attach: string | null
  by: { kind: string; id: string; name: string }
}

export interface RunEvent {
  seq: number
  time: string
  kind: string
  state: string
  reason: string | null
  actor: RunActor
  intervention: boolean
  detail: string | null
}

export interface RunCheck {
  name: string
  command: string
  exit_status: number | null
  passed: boolean
  time: string
  output_tail: string
}

export interface RunReport {
  time: string | null
  outcome: string
  summary: string | null
  question: string | null
  cause_report: string | null
  checks: RunCheck[]
  artifacts: { path: string; url: string | null; image: boolean }[]
  artifacts_note: string | null
  no_artifacts: boolean
  report_md: string | null
  report_md_error: string | null
}

export function executionDurationText(e: Pick<RunExecution, 'duration_seconds' | 'live'>): string {
  if (e.live) return 'Live'
  return e.duration_seconds === null ? '-' : durationText(e.duration_seconds)
}

export function durationText(seconds: number): string {
  const h = Math.floor(seconds / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  const s = seconds % 60
  if (h > 0) return m > 0 ? `${h}h ${m}m` : `${h}h`
  if (m > 0) return s > 0 ? `${m}m ${s}s` : `${m}m`
  return `${s}s`
}

const KIND_TEXT: Record<string, string> = { take_over: 'Take-over', hand_back: 'Hand-back', pr_opened: 'PR opened', pr_outcome: 'PR outcome' }

export function eventKindText(kind: string): string {
  if (Object.hasOwn(KIND_TEXT, kind)) return KIND_TEXT[kind]
  const text = kind.replaceAll('_', ' ')
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function eventsMissingText(missing: number): string {
  const what = missing === 1 ? 'The first event is not recorded: it is' : `The first ${missing} events are not recorded: they are`
  return `${what} from before the Dispatcher kept events.`
}

export function startStepText(name: string): string {
  return name.charAt(0).toUpperCase() + name.slice(1)
}

export function eventDetailText(kind: string, detail: string): string {
  return kind === 'report' ? eventKindText(detail) : detail
}

export function dataDiskStateText(disk: Pick<RunDataDisk, 'deletes_at' | 'deleted_at'>, time: (at: string) => string): string {
  if (disk.deleted_at) return `deleted ${time(disk.deleted_at)}`
  return disk.deletes_at ? `free until ${time(disk.deletes_at)}, then deleted` : 'a VM has it'
}

export type DataDiskView =
  | { kind: 'error'; error: string }
  | { kind: 'none' }
  | { kind: 'disk'; disk: RunDataDisk; notes: string[] }

export function dataDiskView(answer: { disk: RunDataDisk | null; error: string | null }): DataDiskView {
  if (answer.error) return { kind: 'error', error: answer.error }
  if (!answer.disk) return { kind: 'none' }
  return { kind: 'disk', disk: answer.disk, notes: dataDiskNotes(answer.disk) }
}

function dataDiskNotes({ used, next, deletes_at, deleted_at }: RunDataDisk): string[] {
  if (deleted_at) return []
  if (!used) return deletes_at ? ['No VM used it: it holds no data, and no dev environment gets it.'] : []
  return [
    'The checkout, the home and the Docker data stay on it.',
    ...(next ? ['The next dev environment of the same Project, branch and machine kind gets it.'] : []),
    ...(deletes_at ? ['A free data disk is deleted at its delete time, unless a dev environment gets it before.'] : []),
  ]
}

export function checkText(check: Pick<RunCheck, 'passed' | 'exit_status'>): string {
  if (check.passed) return 'Pass'
  return check.exit_status === null ? 'Fail' : `Fail (exit status ${check.exit_status})`
}

export function runsSearch(range: TimeRange, filters: RunFilters, view?: RunsViewName): string {
  const params = new URLSearchParams()
  if (view) params.set('view', view)
  if (range.kind === 'relative') {
    params.set('range', range.span)
  } else {
    params.set('from', range.from.toISOString())
    params.set('to', range.to.toISOString())
  }
  for (const name of ['project', 'state'] as const) {
    const value = filters[name]
    if (value) params.set(name, value)
  }
  return `?${params}`
}
