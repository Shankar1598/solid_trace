import { RUN_STAGES } from './runBoard'
import { isEnvironment, startedText, stateTone, subagentLabel, WAITING_ON_PERSON, type RunRow, type Subagent, type Tone } from './runs'

export type RunsViewName = 'board' | 'list'

export type RunColumn = 'needs_you' | 'queued' | 'criteria' | 'design' | 'build' | 'final_review' | 'pr_open' | 'no_stages'

export interface RunsBoardCard {
  id: string
  title: string
  started: string
  tickets: string | null
  // The subagents that work now: the name of one, and the count of the others.
  subagents: { name: string; others: string | null } | null
  // Only in the Needs you column, which hides the column that the Run would have without the wait.
  stage: string | null
  question: string | null
  badges: string[]
  tone: Tone
}

export interface RunsBoardView {
  columns: { column: RunColumn; label: string; cards: RunsBoardCard[] }[]
  environments: number
}

const COLUMNS: { column: RunColumn; label: string }[] = [
  { column: 'needs_you', label: 'Needs you' },
  { column: 'queued', label: 'Queued' },
  ...RUN_STAGES.map(({ stage, label }) =>
    stage === 'pr' ? { column: 'pr_open' as const, label: 'PR open' } : { column: stage as RunColumn, label }),
  { column: 'no_stages', label: 'No stages' },
]

const BADGES: Record<string, string> = {
  taken_over: 'Taken over',
  waiting_on_account_limit: 'Waits on an account limit',
}

export function runColumn(run: Pick<RunRow, 'state' | 'pr' | 'stage'>): RunColumn {
  return run.state === WAITING_ON_PERSON ? 'needs_you' : columnOfWork(run)
}

function columnOfWork(run: Pick<RunRow, 'state' | 'pr' | 'stage'>): RunColumn {
  // A queued Run waits for a machine, also when it has an open PR.
  if (run.state === 'queued') return 'queued'
  // The stage is `pr` only when the Run has a PR. An older Dispatcher moved it at the `pr` call,
  // also when the forge then gave no PR.
  if ((run.pr.url && !run.pr.outcome) || run.stage === 'pr') return 'pr_open'
  return RUN_STAGES.some(s => s.stage === run.stage) ? (run.stage as RunColumn) : 'no_stages'
}

function stageLabel(run: RunRow): string | null {
  const column = columnOfWork(run)
  return COLUMNS.find(c => c.column === column && c.column !== 'no_stages')?.label ?? null
}

function subagentsLine(subagents: Subagent[]): RunsBoardCard['subagents'] {
  if (subagents.length === 0) return null
  const others = subagents.length - 1
  return {
    name: subagentLabel(subagents.find(s => s.ticket) ?? subagents[0]),
    others: others === 0 ? null : `and ${others} ${others === 1 ? 'other' : 'others'}`,
  }
}

function card(run: RunRow): RunsBoardCard {
  const waits = run.state === WAITING_ON_PERSON
  return {
    id: run.id,
    title: run.title,
    started: startedText(run),
    tickets: run.tickets === null ? null : `${run.tickets_done} of ${run.tickets} tickets done`,
    subagents: subagentsLine(run.subagents ?? []),
    stage: waits ? stageLabel(run) : null,
    question: (waits && run.question) || null,
    badges: Object.hasOwn(BADGES, run.state) ? [BADGES[run.state]] : [],
    tone: stateTone(run.state),
  }
}

export function runsBoardView(rows: RunRow[]): RunsBoardView {
  const active = rows.filter(row => row.active)
  const runs = active.filter(row => !isEnvironment(row))
  return {
    columns: COLUMNS.map(c => ({ ...c, cards: runs.filter(run => runColumn(run) === c.column).map(card) })),
    environments: active.length - runs.length,
  }
}
