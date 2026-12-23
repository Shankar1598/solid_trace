import { RUN_STAGES } from './runBoard'
import { isEnvironment, startedText, stateTone, type RunRow, type Tone } from './runs'

export type RunsViewName = 'board' | 'list'

export type RunColumn = 'queued' | 'criteria' | 'design' | 'build' | 'final_review' | 'pr_open' | 'no_stages'

export interface RunsBoardCard {
  id: string
  title: string
  started: string
  tickets: string | null
  badges: string[]
  tone: Tone
}

export interface RunsBoardView {
  columns: { column: RunColumn; label: string; cards: RunsBoardCard[] }[]
  environments: number
}

// The Run stage `pr` is the column "PR open", which also has each Run with an open PR.
const COLUMNS: { column: RunColumn; label: string }[] = [
  { column: 'queued', label: 'Queued' },
  ...RUN_STAGES.map(({ stage, label }) =>
    stage === 'pr' ? { column: 'pr_open' as const, label: 'PR open' } : { column: stage as RunColumn, label }),
  { column: 'no_stages', label: 'No stages' },
]

const BADGES: Record<string, string> = {
  waiting_on_person: 'Needs you',
  taken_over: 'Taken over',
  waiting_on_account_limit: 'Waits on an account limit',
}

export function runColumn(run: Pick<RunRow, 'state' | 'pr' | 'stage'>): RunColumn {
  // A queued Run waits for a machine, also when it has an open PR.
  if (run.state === 'queued') return 'queued'
  // The stage moves to `pr` before the forge gives the PR.
  if ((run.pr.url && !run.pr.outcome) || run.stage === 'pr') return 'pr_open'
  return RUN_STAGES.some(s => s.stage === run.stage) ? (run.stage as RunColumn) : 'no_stages'
}

function card(run: RunRow): RunsBoardCard {
  return {
    id: run.id,
    title: run.title,
    started: startedText(run),
    tickets: run.tickets === null ? null : `${run.tickets_done} of ${run.tickets} tickets done`,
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
