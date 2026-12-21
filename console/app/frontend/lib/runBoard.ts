export interface RunBoardCheck {
  command: string
  name: string
  passed: boolean
  exit_status: number
  started_at: string
  head_commit: string
  clean: boolean
}

export interface RunBoardChange {
  ticket?: string
  event: string
  from: string
  to: string
  reason: string
  actor: { kind: string; id: string }
  at: string
}

export interface RunBoardTicket {
  id: string
  title: string
  stage: string
  fail_count: number
  contract_commits: string[]
  test_commands: string[]
  last_check: RunBoardCheck | null
  not_applied: RunBoardChange[]
}

export interface RunBoardRefusal {
  execution_id: string
  head_commit: string
  open_tickets: { id: string; stage: string }[]
  no_check_passed: boolean
  refuses: boolean
  at: string
}

export interface RunBoard {
  active: boolean
  stage: string
  head_commit: string
  tickets: RunBoardTicket[]
  not_applied: RunBoardChange[]
  would_refuse: RunBoardRefusal[]
}

// The deferred prop of the Run page: the board, or why there is none.
export interface RunBoardAnswer {
  board: RunBoard | null
  error: string | null
}

export const RUN_STAGES: { stage: string; label: string }[] = [
  { stage: 'criteria', label: 'Criteria' },
  { stage: 'design', label: 'Design' },
  { stage: 'build', label: 'Build' },
  { stage: 'final_review', label: 'Final review' },
  { stage: 'pr', label: 'PR' },
]

export const TICKET_STAGES: { stage: string; label: string }[] = [
  { stage: 'contract', label: 'Contract' },
  { stage: 'build', label: 'Build' },
  { stage: 'verify', label: 'Verify' },
  { stage: 'clean_up', label: 'Clean up' },
  { stage: 'review', label: 'Review' },
  { stage: 'fixing', label: 'Fixing' },
  { stage: 'done', label: 'Done' },
  { stage: 'dropped', label: 'Dropped' },
]

export const BOARD_REFRESH_MS = 5_000

export interface RunBoardCard {
  id: string
  title: string
  fails: string | null
  check: string
  notApplied: string[]
}

export interface RunBoardView {
  stages: { stage: string; label: string; current: boolean }[]
  columns: { stage: string; label: string; cards: RunBoardCard[] }[]
  notApplied: string[]
  wouldRefuse: string[]
}

const shortCommit = (commit: string) => commit.slice(0, 7)

function checkText(check: RunBoardCheck | null, head: string): string {
  if (!check) return head ? `No check at ${shortCommit(head)}` : 'No check'
  const result = check.passed ? 'Pass' : 'Fail'
  const exit = check.passed ? '' : ` (exit ${check.exit_status})`
  return `${result} at ${shortCommit(check.head_commit)}${exit}${check.clean ? '' : ', not clean'}`
}

function wouldRefuseText(row: RunBoardRefusal): string {
  const at = `the PR at ${shortCommit(row.head_commit)}`
  if (!row.refuses) return `Would not refuse ${at}`
  const reasons = [
    row.open_tickets.length > 0 ? `open tickets ${row.open_tickets.map(t => `${t.id} (${t.stage})`).join(', ')}` : null,
    row.no_check_passed ? 'no clean check passed' : null,
  ].filter(Boolean)
  return `Would refuse ${at}${reasons.length > 0 ? `: ${reasons.join('; ')}` : ''}`
}

// null: no board to show. A Run with no Build ticket looks as it did before the board.
export function runBoardView(board: RunBoard | null | undefined): RunBoardView | null {
  if (!board || board.tickets.length === 0) return null
  return {
    stages: RUN_STAGES.map(s => ({ ...s, current: s.stage === board.stage })),
    columns: TICKET_STAGES.map(column => ({
      ...column,
      cards: board.tickets.filter(t => t.stage === column.stage).map(t => ({
        id: t.id,
        title: t.title,
        fails: t.fail_count > 0 ? `Fails ${t.fail_count}` : null,
        check: checkText(t.last_check, board.head_commit),
        notApplied: t.not_applied.map(c => c.reason),
      })),
    })),
    notApplied: board.not_applied.map(c => c.reason),
    wouldRefuse: board.would_refuse.map(wouldRefuseText),
  }
}
