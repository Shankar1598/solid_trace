import { describe, expect, it } from 'vitest'
import type { RunRow } from './runs'
import { runColumn, runsBoardView, type RunColumn } from './runsBoard'

const row = (fields: Partial<RunRow> = {}): RunRow => ({
  id: 'r1', time: '2026-12-22T10:00:00Z', time_estimated: false, state: 'running', reason: '', project: 'shop',
  repository: 'bitbucket.org/example/shop', folder: 'web', trigger: 'person', title: 'Fix the cart total', run_kind: 'task',
  actor: { kind: 'person', id: '7', name: 'Ana' }, pr: { url: '', outcome: '' }, executions: 1,
  stage: '', tickets: null, tickets_done: null, active: true, closed: false,
  ...fields,
})

const openPr = { url: 'https://bitbucket.org/example/shop/pull-requests/9', outcome: '' }

describe('the column of a Run', () => {
  it('is Needs you for a Run that waits on a person, at each Run stage, with an open PR and with none', () => {
    for (const stage of ['', 'criteria', 'design', 'build', 'final_review', 'pr']) {
      for (const pr of [{ url: '', outcome: '' }, openPr]) {
        expect(runColumn(row({ state: 'waiting_on_person', stage, pr })), `${stage} ${pr.url}`).toBe('needs_you')
      }
    }
  })

  it('is Queued for a queued Run, with or with no Run stage', () => {
    expect(runColumn(row({ state: 'queued' }))).toBe('queued')
    expect(runColumn(row({ state: 'queued', stage: 'build' }))).toBe('queued')
  })

  it('is Queued for a queued Run with an open PR', () => {
    expect(runColumn(row({ state: 'queued', pr: openPr, stage: 'pr' }))).toBe('queued')
  })

  it('is PR open for each other Run with an open PR, at each Run stage and with none', () => {
    for (const state of ['running', 'waiting_on_account_limit', 'taken_over', 'done', 'failed', 'stopped']) {
      expect(runColumn(row({ state, pr: openPr })), state).toBe('pr_open')
    }
    for (const stage of ['criteria', 'design', 'build', 'final_review', 'pr']) {
      expect(runColumn(row({ stage, pr: openPr })), stage).toBe('pr_open')
    }
  })

  it('is PR open for a Run at the stage pr that has no PR', () => {
    expect(runColumn(row({ stage: 'pr' }))).toBe('pr_open')
  })

  it('is the Run stage for each other Run, in each state', () => {
    for (const stage of ['criteria', 'design', 'build', 'final_review'] as const) {
      for (const state of ['running', 'waiting_on_account_limit', 'taken_over']) {
        expect(runColumn(row({ state, stage })), `${state} at ${stage}`).toBe(stage)
      }
    }
  })

  it('is No stages for a Run with no Run stage, or with one that Console does not know', () => {
    expect(runColumn(row({ stage: '' }))).toBe('no_stages')
    expect(runColumn(row({ stage: 'something_new' }))).toBe('no_stages')
  })
})

describe('the Runs board', () => {
  const COLUMNS: [RunColumn, string][] = [
    ['needs_you', 'Needs you'], ['queued', 'Queued'], ['criteria', 'Criteria'], ['design', 'Design'], ['build', 'Build'],
    ['final_review', 'Final review'], ['pr_open', 'PR open'], ['no_stages', 'No stages'],
  ]
  const idsByColumn = (rows: RunRow[]) =>
    Object.fromEntries(runsBoardView(rows).columns.map(c => [c.column, c.cards.map(card => card.id)]))

  it('has the eight columns in their order, also with no Run', () => {
    expect(runsBoardView([]).columns.map(c => [c.column, c.label])).toEqual(COLUMNS)
    expect(runsBoardView([]).columns.flatMap(c => c.cards)).toEqual([])
  })

  it('puts each active Run in exactly one column, in the order of the rows', () => {
    const rows = [
      row({ id: 'build-1', stage: 'build' }),
      row({ id: 'queued-pr', state: 'queued', pr: openPr }),
      row({ id: 'none', stage: '' }),
      row({ id: 'pr', state: 'done', stage: 'pr', pr: openPr }),
      row({ id: 'criteria', stage: 'criteria' }),
      row({ id: 'build-2', stage: 'build' }),
      row({ id: 'waits', stage: 'build', state: 'waiting_on_person' }),
      row({ id: 'review', stage: 'final_review' }),
      row({ id: 'design', stage: 'design', state: 'taken_over' }),
      row({ id: 'queued', state: 'queued' }),
    ]
    expect(idsByColumn(rows)).toEqual({
      needs_you: ['waits'], queued: ['queued-pr', 'queued'], criteria: ['criteria'], design: ['design'], build: ['build-1', 'build-2'],
      final_review: ['review'], pr_open: ['pr'], no_stages: ['none'],
    })
  })

  it('leaves out a Run that is not active', () => {
    const rows = [row({ id: 'live' }), row({ id: 'failed', state: 'failed', active: false }), row({ id: 'merged', state: 'done', active: false, closed: true })]
    expect(runsBoardView(rows).columns.flatMap(c => c.cards).map(c => c.id)).toEqual(['live'])
  })

  it('leaves out the active dev environments, and counts them', () => {
    const rows = [
      row({ id: 'task' }),
      row({ id: 'env-1', run_kind: 'environment', state: 'taken_over' }),
      row({ id: 'env-2', run_kind: 'environment', state: 'queued' }),
      row({ id: 'env-3', run_kind: 'environment', state: 'stopped', active: false }),
    ]
    const view = runsBoardView(rows)
    expect(view.columns.flatMap(c => c.cards).map(c => c.id)).toEqual(['task'])
    expect(view.environments).toBe(2)
    expect(runsBoardView([row(), row({ run_kind: 'environment' })]).environments).toBe(1)
  })
})

describe('a card of the Runs board', () => {
  const card = (fields: Partial<RunRow>) => runsBoardView([row(fields)]).columns.flatMap(c => c.cards)[0]

  it('has the title and who started the Run', () => {
    expect(card({})).toMatchObject({ id: 'r1', title: 'Fix the cart total', started: 'Started by Ana' })
    expect(card({ trigger: 'schedule', actor: { kind: 'schedule', id: 'sch-1', name: 'Nightly fixes' } }))
      .toMatchObject({ started: 'Schedule: Nightly fixes' })
  })

  it('counts the Build tickets that are done only when the Run has tickets', () => {
    expect(card({ tickets: 6, tickets_done: 2 })?.tickets).toBe('2 of 6 tickets done')
    expect(card({ tickets: 3, tickets_done: 0 })?.tickets).toBe('0 of 3 tickets done')
    expect(card({ tickets: null, tickets_done: null })?.tickets).toBeNull()
  })

  it('has the question and the stage of a Run that waits on a person, and no badge', () => {
    const waits = { state: 'waiting_on_person', question: 'Which rule wins?' }
    expect(card({ ...waits, stage: 'final_review' })).toMatchObject({ question: 'Which rule wins?', stage: 'Final review', badges: [] })
    expect(card({ ...waits, stage: 'build', pr: openPr })?.stage).toBe('PR open')
  })

  it('has no stage for a waiting Run with No stages, and no question when the agent asked none', () => {
    expect(card({ state: 'waiting_on_person', stage: '' })).toMatchObject({ stage: null, question: null })
  })

  it('has no stage and no question when the Run does not wait on a person', () => {
    expect(card({ stage: 'build', question: 'Which rule wins?' })).toMatchObject({ stage: null, question: null })
  })

  it('has a badge for a Run that is taken over, or waits on an account limit', () => {
    expect(card({ state: 'taken_over' })?.badges).toEqual(['Taken over'])
    expect(card({ state: 'waiting_on_account_limit' })?.badges).toEqual(['Waits on an account limit'])
  })

  it('has no badge in each other state', () => {
    for (const state of ['queued', 'running', 'done']) expect(card({ state, pr: openPr })?.badges, state).toEqual([])
  })
})
