import { describe, expect, it } from 'vitest'
import { runBoardView, type RunBoard } from './runBoard'
import type { RunRow, Subagent } from './runs'
import { runsBoardView } from './runsBoard'

const subagent = (fields: Partial<Subagent>): Subagent => ({
  execution_id: 'x4', description: '', agent_type: 'general-purpose', model: 'claude-opus-5-5', ticket: '', role: '',
  started_at: '2026-12-22T09:52:00Z', ended_at: null, working: true, ...fields,
})
const search = subagent({ description: 'Find the price rules', agent_type: 'Explore', model: 'claude-haiku-5-5' })
const designer = subagent({ description: 'branch designer: the price rules', ticket: 'branch', role: 'designer' })

describe('the other subagents that work now, on the board of the Run page', () => {
  it('each have their own model', () => {
    const board: RunBoard = {
      active: true, stage: 'design', head_commit: '', tickets: [], not_applied: [], would_refuse: [],
      subagents: [designer, search],
    }

    expect(runBoardView(board)?.otherSubagents).toEqual([
      { name: 'branch designer', model: 'claude-opus-5-5' },
      { name: 'Find the price rules', model: 'claude-haiku-5-5' },
    ])
  })
})

describe('the line of the subagents on a card of the Runs board', () => {
  it('names a subagent on branch before an earlier one with no ticket', () => {
    const run: RunRow = {
      id: 'r1', time: '2026-12-22T10:00:00Z', time_estimated: false, state: 'running', reason: '', project: 'shop',
      repository: 'bitbucket.org/example/shop', folder: 'web', trigger: 'person', title: 'Fix the cart total', run_kind: 'task',
      actor: { kind: 'person', id: '7', name: 'Ana' }, pr: { url: '', outcome: '' }, executions: 1,
      stage: 'design', tickets: null, tickets_done: null, active: true, closed: false, subagents: [search, designer],
    }

    const cards = runsBoardView([run]).columns.flatMap(column => column.cards)

    expect(cards.map(card => card.subagentsLine)).toEqual([{ name: 'branch designer', others: 'and 1 other' }])
  })
})
