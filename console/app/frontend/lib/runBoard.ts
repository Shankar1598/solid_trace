import { subagentLabel, type Subagent } from './runs'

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
  missing?: { item: string; text: string; repair: string }[]
  refuses: boolean
  refused: boolean
  at: string
}

export interface RunBoard {
  active: boolean
  stage: string
  head_commit: string
  tickets: RunBoardTicket[]
  not_applied: RunBoardChange[]
  would_refuse: RunBoardRefusal[]
  subagents?: Subagent[]
}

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
export const BOARD_BACKOFF_CAP_MS = 60_000

// The wait before the next read: 5 s, and twice as long after each failed read in a row, up to 60 s.
export function nextBoardWait(failures: number): number {
  return Math.min(BOARD_BACKOFF_CAP_MS, BOARD_REFRESH_MS * 2 ** Math.max(0, failures))
}

export interface RunBoardSubagent {
  name: string
  model: string
}

export interface RunBoardCard {
  id: string
  title: string
  fails: string | null
  check: string
  notApplied: string[]
  subagents: RunBoardSubagent[]
}

export interface RunBoardView {
  title: string
  hasTickets: boolean
  stage: string
  stages: { stage: string; label: string; current: boolean }[]
  columns: { stage: string; label: string; cards: RunBoardCard[] }[]
  notApplied: string[]
  wouldRefuse: string[]
  otherSubagents: RunBoardSubagent[]
}

const shortCommit = (commit: string) => commit.slice(0, 7)

function checkText(check: RunBoardCheck | null, head: string): string {
  if (!check) return head ? `No check at ${shortCommit(head)}` : 'No check'
  const result = check.passed ? 'Pass' : 'Fail'
  const exit = check.passed ? '' : ` (exit ${check.exit_status})`
  return `${result} at ${shortCommit(check.head_commit)}${exit}${check.clean ? '' : ', not clean'}`
}

function wouldRefuseText(row: RunBoardRefusal): string {
  const at = `the PR ${row.head_commit ? `at ${shortCommit(row.head_commit)}` : 'with no head commit'}`
  if (!row.refuses) return `Would not refuse ${at}`
  // An older Dispatcher gives no missing items.
  const reasons = (row.missing?.length ? row.missing.map(m => m.text) : [
    row.open_tickets.length > 0 ? `open tickets ${row.open_tickets.map(t => `${t.id} (${t.stage})`).join(', ')}` : '',
    row.no_check_passed ? 'no clean check passed' : '',
  ].filter(Boolean)).join('; ')
  return `${row.refused ? 'Refused' : 'Would refuse'} ${at}${reasons && `: ${reasons}`}`
}

export function runBoardView(board: RunBoard | null | undefined): RunBoardView | null {
  if (!board) return null
  const working = (board.subagents ?? []).filter(s => s.working)
  const hasTickets = board.tickets.length > 0
  const hasRows = board.would_refuse.length > 0
  if (!hasTickets && !hasRows && working.length === 0) return null
  const ids = new Set(board.tickets.map(t => t.id))
  return {
    title: hasTickets ? 'Build tickets' : hasRows ? 'PR gate' : 'Subagents',
    hasTickets,
    stage: board.stage,
    stages: RUN_STAGES.map(s => ({ ...s, current: s.stage === board.stage })),
    columns: TICKET_STAGES.map(column => ({
      ...column,
      cards: board.tickets.filter(t => t.stage === column.stage).map(t => ({
        id: t.id,
        title: t.title,
        fails: t.fail_count > 0 ? `Fails ${t.fail_count}` : null,
        check: checkText(t.last_check, board.head_commit),
        notApplied: t.not_applied.map(c => c.reason),
        subagents: working.filter(s => s.ticket === t.id).map(s => ({ name: s.role, model: s.model })),
      })),
    })),
    notApplied: board.not_applied.map(c => c.reason),
    wouldRefuse: board.would_refuse.map(wouldRefuseText),
    otherSubagents: working.filter(s => !ids.has(s.ticket)).map(s => ({ name: subagentLabel(s), model: s.model })),
  }
}

export const BOARD_FAILED = 'The board did not refresh. It shows the last answer.'

export interface BoardRefresh {
  reading: boolean
  failures: number
}

export type BoardRefreshEvent = 'read' | 'succeeded' | 'failed' | 'finished'

export const BOARD_IDLE: BoardRefresh = { reading: false, failures: 0 }

export function boardRefreshed(state: BoardRefresh, event: BoardRefreshEvent): BoardRefresh {
  switch (event) {
    case 'read': return { ...state, reading: true }
    case 'succeeded': return { ...state, failures: 0 }
    case 'failed': return { ...state, failures: state.failures + 1 }
    case 'finished': return { ...state, reading: false }
  }
}

export function boardReadResult(answer: RunBoardAnswer | null | undefined): 'succeeded' | 'failed' {
  return answer?.error ? 'failed' : 'succeeded'
}

export function lastBoard(last: RunBoard | null, answer: RunBoardAnswer | null | undefined): RunBoard | null {
  return answer?.board ?? last
}

export function boardIsActive(last: RunBoard | null, answer: RunBoardAnswer | null | undefined, runActive: boolean): boolean {
  if (last) return last.active
  return answer != null && runActive
}

export function canReadBoard(state: BoardRefresh, active: boolean, hidden: boolean): boolean {
  return active && !hidden && !state.reading
}

export function boardNotice(last: RunBoard | null, answer: RunBoardAnswer | null | undefined, state: BoardRefresh): string | null {
  if (!last) return null
  if (answer?.error) return `The Dispatcher did not give the board: ${answer.error}`
  return state.failures > 0 ? BOARD_FAILED : null
}
