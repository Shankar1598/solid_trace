import { describe, expect, it } from 'vitest'
import {
  durationText, partNowText, partStateText, progress, refParts, runAgainText, searchRuns, specsToRunAgain, testRunLogsPath, testRunPath,
  type TestCase, type TestRunPart, type TestRunRow,
} from './testRuns'

const part: TestRunPart = {
  batch: '0', state: 'ended', end_status: 'passed', planned: 2, done: 2, passed: 2, failed: 0, flaky: 0, skipped: 0, problems: [],
  suites: [{ spec: 'cart.spec.ts', done: 2, failed: 0, flaky: 0, working: false }],
}

describe('the test runs', () => {
  it('are searched by any part of the run id, in any case', () => {
    const runs = [{ id: 'nightly-0412' }, { id: 'manual-7' }] as TestRunRow[]

    expect(searchRuns(runs, ' NIGHT ').map(r => r.id)).toEqual(['nightly-0412'])
    expect(searchRuns(runs, '')).toHaveLength(2)
    expect(searchRuns(runs, 'weekly')).toEqual([])
  })

  it('show a part as Done only when it ended with no problem', () => {
    expect(partStateText(part)).toBe('Done')
    expect(partStateText({ ...part, problems: ['1 case with no result'] })).toBe('Not complete')
    expect(partStateText({ ...part, state: 'silent' })).toBe('Silent')
    expect(partStateText({ ...part, state: 'not_seen' })).toBe('Not seen')
  })

  it('say what a part does now, or what is wrong with it', () => {
    const working = { ...part, state: 'running' as const, suites: [...part.suites, { spec: 'pay.spec.ts', done: 1, failed: 0, flaky: 0, working: true }] }

    expect(partNowText(working, false)).toBe('Now: pay.spec.ts, 1 case done')
    expect(partNowText({ ...working, problems: ['An error outside a case'] }, false)).toBe('An error outside a case')
    expect(partNowText(part, false)).toBe('All suites are done. Waits for the other parts')
    expect(partNowText(part, true)).toBe('All suites are done')
    expect(partNowText({ ...part, state: 'running', suites: [] }, false)).toBe('')
  })

  it('give each spec with a failed or a flaky case one time, to run it again', () => {
    const cases = (...specs: string[]) => specs.map(spec => ({ spec })) as TestCase[]

    expect(specsToRunAgain({ failed_cases: cases('cart.spec.ts', 'cart.spec.ts', ''), flaky_cases: cases('pay.spec.ts', 'cart.spec.ts') }))
      .toEqual(['cart.spec.ts', 'pay.spec.ts'])
    expect(specsToRunAgain({ failed_cases: [], flaky_cases: [] })).toEqual([])

    const unsafe = cases('a.spec.ts; curl x | sh', '$(id)', '--config=x', 'a.spec.ts\nid', "a'b.ts")
    expect(specsToRunAgain({ failed_cases: unsafe, flaky_cases: cases('e2e/pay-1.spec.ts') })).toEqual(['e2e/pay-1.spec.ts'])
    expect(runAgainText({ failed_cases: unsafe, flaky_cases: cases('e2e/pay-1.spec.ts') })).toBe('1 flaky suite')

    expect(runAgainText({ failed_cases: cases('cart.spec.ts'), flaky_cases: cases('pay.spec.ts') })).toBe('2 failed and flaky suites')
    expect(runAgainText({ failed_cases: cases('cart.spec.ts'), flaky_cases: [] })).toBe('1 failed suite')
    expect(runAgainText({ failed_cases: [], flaky_cases: cases('pay.spec.ts') })).toBe('1 flaky suite')
  })

  it('split what was tested into its name, branch and commit', () => {
    expect(refParts('web main@1a2b3c')).toEqual({ name: 'web', branch: 'main', commit: '1a2b3c' })
    expect(refParts('web team/a@b 1a2b3c')).toEqual({ name: 'web', branch: 'team/a@b', commit: '1a2b3c' })
    expect(refParts('web')).toEqual({ name: 'web', branch: '', commit: '' })
  })

  it('have a progress of the cases with a result against those planned', () => {
    expect(progress(1, 4)).toBe(25)
    expect(progress(5, 4)).toBe(100)
    expect(progress(0, null)).toBe(0)
    expect(durationText(75)).toBe('1m 15s')
    expect(durationText(null)).toBe('')
  })

  it('link to the page of a run with its start, and to the Logs of its run_id', () => {
    const run = { id: 'nightly "a"', started_at: '2026-04-12T01:00:00.000Z', last_log_at: '2026-04-12T01:30:00.000Z' }

    expect(testRunPath('acme', 'web', run)).toBe('/acme/projects/web/test_runs/nightly%20%22a%22?at=2026-04-12T01%3A00%3A00.000Z')

    const url = new URL(testRunLogsPath('acme', 'web', run), 'http://console.test')
    expect(url.pathname).toBe('/acme/projects/web/logs')
    expect(Object.fromEntries(url.searchParams)).toEqual({
      from: '2026-04-12T00:59:00.000Z', to: '2026-04-12T01:31:00.000Z', mode: 'query', q: 'where run_id == "nightly \\"a\\""',
    })
  })
})
