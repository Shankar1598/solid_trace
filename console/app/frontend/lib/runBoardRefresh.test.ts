import { describe, expect, it } from 'vitest'
import {
  BOARD_FAILED,
  BOARD_IDLE,
  BOARD_REFRESH_MS,
  boardIsActive,
  boardNotice,
  boardRefreshed,
  canReadBoard,
  lastBoard,
  runBoardView,
  type RunBoard,
} from './runBoard'

const HEAD = '3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3'

const board = (fields: Partial<RunBoard> = {}): RunBoard => ({
  active: true, stage: 'build', head_commit: HEAD, not_applied: [], would_refuse: [],
  tickets: [{ id: 'T1', title: 'Dispatcher', stage: 'build', fail_count: 0, contract_commits: [], test_commands: [], last_check: null, not_applied: [] }],
  ...fields,
})

const change = (ticket: string, reason: string) => ({
  ticket, event: 'ticket_stage', from: 'contract', to: 'done', reason, actor: { kind: 'agent', id: 'ex_9' }, at: '2026-12-21T15:00:00Z',
})

describe('the refresh of the board', () => {
  it('is every 5000 ms', () => {
    expect(BOARD_REFRESH_MS).toBe(5000)
  })

  it('reads only while the board is active and the page is visible', () => {
    expect(canReadBoard(BOARD_IDLE, true, false)).toBe(true)
    expect(canReadBoard(BOARD_IDLE, false, false)).toBe(false)
    expect(canReadBoard(BOARD_IDLE, true, true)).toBe(false)
  })

  it('never reads twice at once', () => {
    const reading = boardRefreshed(BOARD_IDLE, 'read')
    expect(canReadBoard(reading, true, false)).toBe(false)
    expect(canReadBoard(boardRefreshed(reading, 'finished'), true, false)).toBe(true)
  })

  it('keeps the last board when an answer has none', () => {
    const last = board()
    expect(lastBoard(last, { board: null, error: 'timeout' })).toBe(last)
    expect(lastBoard(last, undefined)).toBe(last)
    expect(lastBoard(last, null)).toBe(last)
    const next = board({ stage: 'final_review' })
    expect(lastBoard(last, { board: next, error: null })).toBe(next)
  })

  it('follows the last board while there is one, also when the Run is not active', () => {
    expect(boardIsActive(board({ active: true }), null, false)).toBe(true)
    expect(boardIsActive(board({ active: false }), { board: null, error: 'timeout' }, true)).toBe(false)
  })

  it('falls back to the Run when no board has arrived but the Dispatcher answered with an error', () => {
    const failed = { board: null, error: 'timeout' }
    expect(boardIsActive(null, failed, true)).toBe(true)
    expect(boardIsActive(null, failed, false)).toBe(false)
  })

  it('does not read before the first answer arrives, and not with no Dispatcher', () => {
    expect(boardIsActive(null, undefined, true)).toBe(false)
    expect(boardIsActive(null, null, true)).toBe(false)
  })

  it('sets a notice when a read fails, and clears it when the next read succeeds', () => {
    const last = board()
    let state = boardRefreshed(boardRefreshed(boardRefreshed(BOARD_IDLE, 'read'), 'failed'), 'finished')
    expect(boardNotice(last, { board: last, error: null }, state)).toBe(BOARD_FAILED)
    expect(canReadBoard(state, true, false)).toBe(true)
    state = boardRefreshed(boardRefreshed(boardRefreshed(state, 'read'), 'succeeded'), 'finished')
    expect(boardNotice(last, { board: last, error: null }, state)).toBeNull()
  })

  it('names the error of the Dispatcher in the notice, and shows it only with a board', () => {
    const last = board()
    expect(boardNotice(last, { board: null, error: 'timeout' }, BOARD_IDLE)).toBe('The Dispatcher did not give the board: timeout')
    expect(boardNotice(null, { board: null, error: 'timeout' }, BOARD_IDLE)).toBeNull()
    expect(boardNotice(last, { board: last, error: null }, BOARD_IDLE)).toBeNull()
  })
})

describe('the view of a board with changes that no ticket owns', () => {
  it('keeps the Run-level not-applied rows: the Run stage rows and the rows of an unknown ticket', () => {
    const view = runBoardView(board({
      not_applied: [change('', 'the Run stage is build: it does not move back to criteria'), change('T9', 'T9 is not a ticket of this Run')],
    }))
    expect(view?.notApplied).toEqual(['the Run stage is build: it does not move back to criteria', 'T9 is not a ticket of this Run'])
    expect(view?.columns.flatMap(c => c.cards).flatMap(c => c.notApplied)).toEqual([])
  })

  it('has the Run stage in the view', () => {
    expect(runBoardView(board({ stage: 'final_review' }))?.stage).toBe('final_review')
  })
})
