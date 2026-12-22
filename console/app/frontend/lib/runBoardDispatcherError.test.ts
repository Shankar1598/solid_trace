import { describe, expect, it } from 'vitest'
import {
  BOARD_IDLE,
  BOARD_REFRESH_MS,
  boardNotice,
  boardReadResult,
  boardRefreshed,
  lastBoard,
  nextBoardWait,
  type BoardRefresh,
  type RunBoard,
  type RunBoardAnswer,
} from './runBoard'

const board = (fields: Partial<RunBoard> = {}): RunBoard => ({
  active: true, stage: 'build', head_commit: '3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3', not_applied: [], would_refuse: [],
  tickets: [{ id: 'T1', title: 'Dispatcher', stage: 'build', fail_count: 0, contract_commits: [], test_commands: [], last_check: null, not_applied: [] }],
  ...fields,
})

// One read as the page does it: the read starts, the answer arrives, the read ends.
function read(state: BoardRefresh, answer: RunBoardAnswer | null | undefined): BoardRefresh {
  const started = boardRefreshed(state, 'read')
  return boardRefreshed(boardRefreshed(started, boardReadResult(answer)), 'finished')
}

describe('a read whose answer has an error of the Dispatcher', () => {
  const failed: RunBoardAnswer = { board: null, error: 'the Dispatcher answered 500' }

  it('counts as a failed read: the count of failures goes up by one', () => {
    const once = read(BOARD_IDLE, failed)
    expect(once.failures).toBe(1)
    expect(read(once, failed).failures).toBe(2)
  })

  it('sets the notice and keeps the last board', () => {
    const last = board()
    const state = read(BOARD_IDLE, failed)
    expect(lastBoard(last, failed)).toBe(last)
    expect(boardNotice(last, failed, state)).toBe('The Dispatcher did not give the board: the Dispatcher answered 500')
  })

  it('makes the wait before the next poll longer than 5000 ms', () => {
    expect(nextBoardWait(BOARD_IDLE.failures)).toBe(BOARD_REFRESH_MS)
    const state = read(BOARD_IDLE, failed)
    expect(nextBoardWait(state.failures)).toBeGreaterThan(5000)
    expect(nextBoardWait(read(state, failed).failures)).toBeGreaterThan(nextBoardWait(state.failures))
  })

  it('also counts when the answer has an old board and an error', () => {
    const answer: RunBoardAnswer = { board: board(), error: 'timeout' }
    expect(read(BOARD_IDLE, answer).failures).toBe(1)
  })
})

describe('a read whose answer has a board and no error', () => {
  const ok: RunBoardAnswer = { board: board(), error: null }

  it('sets the count of failures to 0 and the wait to 5000 ms', () => {
    const failing = read(read(BOARD_IDLE, { board: null, error: 'timeout' }), { board: null, error: 'timeout' })
    expect(failing.failures).toBe(2)
    const state = read(failing, ok)
    expect(state.failures).toBe(0)
    expect(nextBoardWait(state.failures)).toBe(5000)
    expect(boardNotice(ok.board, ok, state)).toBeNull()
  })
})
