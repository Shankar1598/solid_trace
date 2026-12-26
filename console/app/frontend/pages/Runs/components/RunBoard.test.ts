import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { runBoardView, type RunBoard as RunBoardData } from '@/lib/runBoard'
import { RunBoard } from './RunBoard'

const HEAD = '3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3'
const refused = {
  execution_id: 'ex_9', head_commit: HEAD, open_tickets: [], no_check_passed: true, refuses: true, refused: true, at: '2026-12-21T15:02:11Z',
  missing: [{ item: 'no_check', text: 'no clean check passed', repair: 'run solidtrace check COMMAND' }],
}
const ticket = {
  id: 'T1', title: 'Dispatcher', stage: 'build', fail_count: 0, contract_commits: [], test_commands: [], last_check: null, not_applied: [],
}

function markup(tickets: RunBoardData['tickets']): string {
  const view = runBoardView({ active: true, stage: 'build', head_commit: HEAD, tickets, not_applied: [], would_refuse: [refused] })
  expect(view, 'the Run has a board').not.toBeNull()
  return renderToStaticMarkup(createElement(RunBoard, { view: view!, notice: null }))
}

describe('the board of a Run with a row of the PR gate', () => {
  it('has only the rows, with the title PR gate, when the Run has no Build tickets', () => {
    const html = markup([])
    expect(html).toContain('>PR gate<')
    expect(html).toContain('>Refused the PR at 3f1c2ab: no clean check passed<')
    expect(html).not.toContain('Build tickets')
    expect(html).not.toContain('data-run-stage')
    expect(html).not.toContain('data-stage-column')
  })

  it('has the stage strip, the columns and the rows when the Run has Build tickets', () => {
    const html = markup([ticket])
    expect(html).toContain('>Build tickets<')
    expect(html).toContain('data-run-stage="build"')
    expect(html).toContain('data-stage-column="build"')
    expect(html).toContain('>Refused the PR at 3f1c2ab: no clean check passed<')
  })
})
