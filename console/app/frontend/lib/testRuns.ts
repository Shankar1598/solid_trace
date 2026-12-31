import { format } from 'date-fns'
import type { EventStoreState, ProjectRef } from '@/lib/performance'

export type TestRunState = 'running' | 'passed' | 'failed' | 'not_complete'

export type PartState = 'running' | 'silent' | 'not_seen' | 'ended'

export interface TestRunRow {
  id: string
  state: TestRunState
  active: boolean
  refs: string
  started_at: string
  planned: number
  done: number
  passed: number
  failed: number
  flaky: number
  skipped: number
  suites_done: number
  parts_ended: number
  parts: number
}

export interface TestSuite {
  spec: string
  done: number
  failed: number
  flaky: number
  working: boolean
}

export interface TestRunPart {
  batch: string
  state: PartState
  end_status: string | null
  planned: number | null
  done: number
  passed: number
  failed: number
  flaky: number
  skipped: number
  suites: TestSuite[]
  problems: string[]
}

export interface TestCase {
  batch: string
  case_id: string
  title: string
  spec: string
  duration_seconds: number | null
  attempts: number | null
  error: string
  screenshot: string | null
  video: string | null
}

export interface TestRun extends Omit<TestRunRow, 'parts'> {
  last_log_at: string
  parts: TestRunPart[]
  failed_cases: TestCase[]
  flaky_cases: TestCase[]
  errors: { batch: string; error: string }[]
}

export interface TestRunList {
  project: ProjectRef
  event_store: EventStoreState
  runs: TestRunRow[]
}

export interface TestRunPage {
  project: ProjectRef
  event_store: EventStoreState
  run_id: string
  run: TestRun | null
}

const STATES: Record<TestRunState, { text: string; tone: 'info' | 'ok' | 'error' | 'warn' }> = {
  running: { text: 'Running', tone: 'info' },
  passed: { text: 'Passed', tone: 'ok' },
  failed: { text: 'Failed', tone: 'error' },
  not_complete: { text: 'Not complete', tone: 'warn' },
}

export const stateText = (state: TestRunState) => STATES[state].text
export const stateTone = (state: TestRunState) => STATES[state].tone

// Every case ran: the car of the run is beyond the finish line.
export const isComplete = (state: TestRunState) => state === 'passed' || state === 'failed'

export function partStateText(part: TestRunPart): string {
  if (part.state === 'not_seen') return 'Not seen'
  if (part.state === 'silent') return 'Silent'
  if (part.state === 'running') return 'Running'
  return part.problems.length > 0 ? 'Not complete' : 'Done'
}

export function progress(done: number, planned: number | null): number {
  return planned ? Math.min(100, (done / planned) * 100) : 0
}

export function progressText(done: number, planned: number | null): string {
  return planned ? `${done.toLocaleString('en-US')} of ${planned.toLocaleString('en-US')} cases` : 'No cases planned yet'
}

export const searchRuns = (runs: TestRunRow[], text: string) => {
  const wanted = text.trim().toLowerCase()
  return runs.filter(run => run.id.toLowerCase().includes(wanted))
}

export const refList = (refs: string) => refs.split(',').map(ref => ref.trim()).filter(Boolean)

// The parts of "web main@1a2b3c" or "web main 1a2b3c".
export function refParts(ref: string) {
  const [name, branch = '', ...commit] = ref.split(/\s+/)
  const at = commit.length > 0 ? -1 : branch.lastIndexOf('@')
  if (at < 0) return { name, branch, commit: commit.join(' ') }
  return { name, branch: branch.slice(0, at), commit: branch.slice(at + 1) }
}

export const casesText = (count: number) => `${count.toLocaleString('en-US')} ${count === 1 ? 'case' : 'cases'}`

export const suitesText = (count: number) => `${count.toLocaleString('en-US')} ${count === 1 ? 'suite' : 'suites'}`

// What a part does now, or why it has nothing more to do.
export function partNowText(part: TestRunPart, runEnded: boolean): string {
  if (part.problems.length > 0) return part.problems.join('. ')
  const suite = part.suites.find(s => s.working)
  if (suite) return `Now: ${suite.spec}, ${casesText(suite.done)} done`
  if (part.state !== 'ended') return ''
  return runEnded ? 'All suites are done' : 'All suites are done. Waits for the other parts'
}

// The name of a case in its run.
export const caseKey = (found: TestCase) => JSON.stringify([found.batch, found.spec, found.title])

// The spec comes from a Log and goes in a command, so only a plain path is safe: no space, quote, ";" or "$",
// and no "-" at its start.
const PLAIN_PATH = /^[\w@.][\w@./+-]*$/

const plainSpecs = (cases: TestCase[]) => cases.map(found => found.spec).filter(spec => PLAIN_PATH.test(spec))

// The spec of each suite with a failed or a flaky case, each one time: what a runner needs to run them again.
export const specsToRunAgain = (run: Pick<TestRun, 'failed_cases' | 'flaky_cases'>) =>
  [...new Set(plainSpecs([...run.failed_cases, ...run.flaky_cases]))]

// What those suites are: "14 failed and flaky suites".
export function runAgainText(run: Pick<TestRun, 'failed_cases' | 'flaky_cases'>): string {
  const kinds = [plainSpecs(run.failed_cases).length > 0 && 'failed', plainSpecs(run.flaky_cases).length > 0 && 'flaky'].filter(Boolean).join(' and ')
  const count = specsToRunAgain(run).length
  return `${count.toLocaleString('en-US')} ${kinds} ${count === 1 ? 'suite' : 'suites'}`
}

export const timeText = (time: string) => format(new Date(time), 'd MMM, HH:mm')

export function durationText(seconds: number | null): string {
  if (seconds === null) return ''
  return seconds < 60 ? `${seconds}s` : `${Math.floor(seconds / 60)}m ${seconds % 60}s`
}

export const testRunsPath = (org: string, project: string) => `/${org}/projects/${project}/test_runs`

export function testRunPath(org: string, project: string, run: Pick<TestRunRow, 'id' | 'started_at'>): string {
  return `${testRunsPath(org, project)}/${encodeURIComponent(run.id)}?${new URLSearchParams({ at: run.started_at })}`
}

// The Logs explorer, on all the Logs of the run.
export function testRunLogsPath(org: string, project: string, run: Pick<TestRun, 'id' | 'started_at' | 'last_log_at'>): string {
  const minute = 60_000
  const search = new URLSearchParams({
    from: new Date(Date.parse(run.started_at) - minute).toISOString(),
    to: new Date(Date.parse(run.last_log_at) + minute).toISOString(),
    mode: 'query',
    q: `where run_id == ${JSON.stringify(run.id)}`,
  })
  return `/${org}/projects/${project}/logs?${search}`
}
