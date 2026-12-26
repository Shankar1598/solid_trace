import { describe, expect, it } from 'vitest'
import { runBoardView, type RunBoard } from './runBoard'

const HEAD = '3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3'
const agent = { kind: 'agent', id: 'ex_9' }

type Ticket = RunBoard['tickets'][number]
type Check = NonNullable<Ticket['last_check']>

const check = (fields: Partial<Check> = {}): Check => ({
  command: 'go test ./dispatcher/', name: '', passed: true, exit_status: 0, started_at: '2026-12-21T15:00:00Z',
  head_commit: HEAD, clean: true, ...fields,
})

const ticket = (id: string, stage: string, fields: Partial<Ticket> = {}): Ticket => ({
  id, title: `Ticket ${id}`, stage, fail_count: 0, contract_commits: [], test_commands: [], last_check: null,
  not_applied: [], ...fields,
} as Ticket)

const board = (fields: Partial<RunBoard> = {}): RunBoard => ({
  active: true, stage: 'build', head_commit: HEAD, tickets: [ticket('T1', 'build')], not_applied: [], would_refuse: [],
  ...fields,
} as RunBoard)

const card = (b: RunBoard, id: string) => {
  const found = runBoardView(b)?.columns.flatMap(c => c.cards).find(c => c.id === id)
  expect(found, `the card of ${id}`).toBeDefined()
  return found!
}

describe('the board of a Run', () => {
  it('is not there with no answer or with no tickets and no rows of the PR gate, so the page is as before', () => {
    expect(runBoardView(null)).toBeNull()
    expect(runBoardView(undefined)).toBeNull()
    expect(runBoardView(board({ tickets: [] }))).toBeNull()
  })

  it('has one column for each ticket stage, in order, with each ticket in the column of its stage', () => {
    const view = runBoardView(board({
      tickets: [ticket('T1', 'review'), ticket('T2', 'contract'), ticket('T3', 'done'), ticket('T4', 'contract'),
        ticket('T5', 'dropped'), ticket('T6', 'clean_up')],
    }))!
    expect(view.columns.map(c => [c.stage, c.label, c.cards.map(k => k.id)])).toEqual([
      ['contract', 'Contract', ['T2', 'T4']],
      ['build', 'Build', []],
      ['verify', 'Verify', []],
      ['clean_up', 'Clean up', ['T6']],
      ['review', 'Review', ['T1']],
      ['fixing', 'Fixing', []],
      ['done', 'Done', ['T3']],
      ['dropped', 'Dropped', ['T5']],
    ])
  })

  it('has a strip with the five Run stages, with only the current stage lit', () => {
    const strip = (stage: string) => runBoardView(board({ stage }))!.stages.map(s => [s.stage, s.label, s.current])
    expect(strip('final_review')).toEqual([
      ['criteria', 'Criteria', false],
      ['design', 'Design', false],
      ['build', 'Build', false],
      ['final_review', 'Final review', true],
      ['pr', 'PR', false],
    ])
    expect(strip('').filter(([, , current]) => current)).toEqual([])
  })

  it('shows the id, the title and the fail count of each ticket on its card', () => {
    const b = board({ tickets: [ticket('T1', 'build', { title: 'Dispatcher', fail_count: 2 }), ticket('T2', 'verify')] })
    expect(card(b, 'T1')).toMatchObject({ id: 'T1', title: 'Dispatcher', fails: 'Fails 2' })
    expect(card(b, 'T2').fails).toBeNull()
  })

  it('shows the last check at the head commit, pass or fail, and not clean, or that there is none', () => {
    const text = (lastCheck: Check | null, head = HEAD) =>
      card(board({ head_commit: head, tickets: [ticket('T1', 'verify', { last_check: lastCheck })] }), 'T1').check
    expect(text(check())).toBe('Pass at 3f1c2ab')
    expect(text(check({ clean: false }))).toBe('Pass at 3f1c2ab, not clean')
    expect(text(check({ passed: false, exit_status: 1 }))).toBe('Fail at 3f1c2ab (exit 1)')
    expect(text(check({ passed: false, exit_status: 2, clean: false }))).toBe('Fail at 3f1c2ab (exit 2), not clean')
    expect(text(null)).toBe('No check at 3f1c2ab')
    expect(text(null, '')).toBe('No check')
  })

  it('shows the changes of a ticket that were not applied, oldest first', () => {
    const notApplied = [
      { event: 'guard', from: 'contract', to: '', reason: 'T1: guard is not legal in contract', actor: agent, at: '2026-12-21T15:01:00Z' },
      { event: 'done', from: 'contract', to: '', reason: 'T1: done is not legal in contract', actor: agent, at: '2026-12-21T15:02:00Z' },
    ]
    const b = board({ tickets: [ticket('T1', 'contract', { not_applied: notApplied } as Partial<Ticket>), ticket('T2', 'build')] })
    expect(card(b, 'T1').notApplied).toEqual(['T1: guard is not legal in contract', 'T1: done is not legal in contract'])
    expect(card(b, 'T2').notApplied).toEqual([])
  })

  it('says what the PR gate refused or would refuse at each pr call, with each missing item, oldest first', () => {
    const missing = {
      noHead: { item: 'no_head', text: 'the pr call has no head commit', repair: 'bake the agent VM image again' },
      undecided: { item: 'undecided', text: 'findings are not decided: 1.F1 (No cap)', repair: 'solidtrace review block' },
      open: { item: 'open_tickets', text: 'Build tickets are not done or dropped: T2 (contract), T3 (review)', repair: 'solidtrace ticket ID EVENT' },
    }
    const row = (fields: Record<string, unknown>) => ({
      execution_id: 'ex_9', head_commit: HEAD, open_tickets: [], no_check_passed: false, missing: [], refuses: true, refused: false,
      at: '2026-12-21T15:02:11Z', ...fields,
    })
    const rows = [
      row({ head_commit: '', missing: [missing.noHead], refused: true }),
      row({ missing: [missing.undecided, missing.open], refused: true }),
      row({ missing: [missing.undecided, missing.open] }),
      row({ missing: [missing.open], open_tickets: [{ id: 'T2', stage: 'contract' }] }),
      row({ refuses: false }),
    ]
    const texts = [
      'Refused the PR with no head commit: the pr call has no head commit',
      'Refused the PR at 3f1c2ab: findings are not decided: 1.F1 (No cap); Build tickets are not done or dropped: T2 (contract), T3 (review)',
      'Would refuse the PR at 3f1c2ab: findings are not decided: 1.F1 (No cap); Build tickets are not done or dropped: T2 (contract), T3 (review)',
      'Would refuse the PR at 3f1c2ab: Build tickets are not done or dropped: T2 (contract), T3 (review)',
      'Would not refuse the PR at 3f1c2ab',
    ]
    expect(runBoardView(board({ would_refuse: rows } as Partial<RunBoard>))?.wouldRefuse).toEqual(texts)
    expect(runBoardView(board({ tickets: [], would_refuse: rows } as Partial<RunBoard>))?.wouldRefuse, 'a Run with no tickets').toEqual(texts)
  })
})
