import { describe, expect, it } from 'vitest'
import { runBoardView, type RunBoard } from './runBoard'

describe('the board of a Run from an older Dispatcher', () => {
  // F38: its rows of the PR gate have no missing list.
  it('says why the PR gate would refuse, from the open tickets and the check', () => {
    const board = {
      active: true, stage: 'build', head_commit: '', tickets: [], not_applied: [],
      would_refuse: [{
        execution_id: 'ex_9', head_commit: '3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3', at: '2026-12-21T15:02:11Z',
        open_tickets: [{ id: 'T2', stage: 'contract' }, { id: 'T3', stage: 'review' }], no_check_passed: true,
        refuses: true,
      }],
    } as unknown as RunBoard
    let texts: string[] | string | undefined
    try {
      texts = runBoardView(board)?.wouldRefuse
    } catch (error) {
      texts = String(error)
    }
    expect(texts).toEqual(['Would refuse the PR at 3f1c2ab: open tickets T2 (contract), T3 (review); no clean check passed'])
  })
})
