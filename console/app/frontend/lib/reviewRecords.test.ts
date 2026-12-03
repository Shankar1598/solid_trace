import { describe, expect, it } from 'vitest'
import {
  afterReviewLine, decisionsOf, eventWords, foundByText, givenText, missedByTheReviews, prHref, prStateLabel, prStateLine, recordName, recordPath, reviewersText, runHasNoData,
  sessionRecordPath,
} from './reviewRecords'

describe('the state of a PR', () => {
  const none = { title: null, state: null, base: null, merge_commit: null, closed_at: null, checked_at: null, error: null, after_review: null }
  const time = (iso: string) => `<${iso}>`

  it('names a record by the title of its PR, else by the PR', () => {
    const pr = 'https://github.com/acme/shop/pull/7'
    expect(recordName(pr, { ...none, title: 'Fix the cart' })).toBe('Fix the cart')
    expect(recordName(pr, none)).toBe(pr)
    expect(recordName('local:/work/pr.md', null)).toBe('local:/work/pr.md')
    expect(recordName('', null)).toBe('')
  })

  it('is a label of the list, and none when no state is known', () => {
    expect(prStateLabel({ ...none, state: 'merged' })).toBe('Merged')
    expect(prStateLabel({ ...none, state: 'open' })).toBe('Open')
    expect(prStateLabel({ ...none, state: 'closed' })).toBe('Closed')
    expect(prStateLabel({ ...none, error: 'read PR 7: GitHub answered 404' })).toBe('')
    expect(prStateLabel(null)).toBe('')
  })

  it('is one line of the record page', () => {
    expect(prStateLine({ ...none, state: 'merged', base: 'main', closed_at: '2026-11-30T10:00:00Z', merge_commit: '0123456789abcdef0123' }, time))
      .toBe('Merged into main at <2026-11-30T10:00:00Z> as 0123456789ab')
    expect(prStateLine({ ...none, state: 'merged' }, time)).toBe('Merged')
    expect(prStateLine({ ...none, state: 'closed', closed_at: '2026-11-29T09:00:00Z' }, time)).toBe('Closed at <2026-11-29T09:00:00Z>')
    expect(prStateLine({ ...none, state: 'open', checked_at: '2026-12-01T09:00:00Z' }, time)).toBe('Open (checked <2026-12-01T09:00:00Z>)')
    expect(prStateLine({ ...none, error: 'boom' }, time)).toBeNull()
  })
})

describe('the commits after the last review', () => {
  const none = { title: null, state: null, base: null, merge_commit: null, closed_at: null, checked_at: null, error: null, after_review: null }
  const reviewed = 'b'.repeat(40)
  const commit = (hash: string) => ({ hash, at: '2026-12-01T09:00:00Z', subject: 'Fix the list' })

  it('adds the count to the State column only when commits came after the review', () => {
    const known = (n: number) => ({ status: 'known' as const, reviewed_head: reviewed, commits: Array.from({ length: n }, (_, i) => commit(String(i).repeat(40))) })
    expect(prStateLabel({ ...none, state: 'open', after_review: known(3) })).toBe('Open · 3 after review')
    expect(prStateLabel({ ...none, state: 'merged', after_review: known(0) })).toBe('Merged')
    expect(prStateLabel({ ...none, state: 'open', after_review: { status: 'head_not_in_pr', reviewed_head: reviewed, commits: [] } })).toBe('Open')
    expect(prStateLabel({ ...none, state: 'open' })).toBe('Open')
  })

  it('is one line of the record page for each case, and none before the first read', () => {
    expect(afterReviewLine({ status: 'known', reviewed_head: reviewed, commits: [] })).toBe('no new commits')
    expect(afterReviewLine({ status: 'known', reviewed_head: reviewed, commits: [commit('c'.repeat(40))] })).toBe('1 commit that no review saw')
    expect(afterReviewLine({ status: 'known', reviewed_head: reviewed, commits: [commit('c'.repeat(40)), commit('d'.repeat(40))] }))
      .toBe('2 commits that no review saw')
    expect(afterReviewLine({ status: 'head_not_in_pr', reviewed_head: reviewed, commits: [] }))
      .toBe('the PR no longer has the reviewed head bbbbbbbbbbbb: a rebase or a force-push after the review')
    expect(afterReviewLine({ status: 'no_reviewed_head', reviewed_head: null, commits: [] })).toBe('not known: the Review record has no reviewed head')
    expect(afterReviewLine(null)).toBeNull()
  })
})

describe('the link of a PR', () => {
  it('is the PR\'s web address', () => {
    expect(prHref('https://github.com/acme/shop/pull/7')).toBe('https://github.com/acme/shop/pull/7')
    expect(prHref('http://git.example.com/acme/shop/pull-requests/7')).toBe('http://git.example.com/acme/shop/pull-requests/7')
  })

  it('is none for a PR file in local mode, a script URL or text', () => {
    expect(prHref('local:/work/shop/.git/solidtrace-pr/cart.md')).toBeNull()
    expect(prHref('javascript:alert(1)')).toBeNull()
    expect(prHref('data:text/html,<b>x</b>')).toBeNull()
    expect(prHref('no PR')).toBeNull()
    expect(prHref('')).toBeNull()
  })
})

describe('the page of a record', () => {
  it('names the PR by its key, or one record by its id', () => {
    expect(recordPath('/acme/review_records', { key: 'https://github.com/acme/shop/pull/7' }))
      .toBe('/acme/review_records/record?key=https%3A%2F%2Fgithub.com%2Facme%2Fshop%2Fpull%2F7')
    expect(recordPath('/acme/review_records', { id: '6f1e3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e' }))
      .toBe('/acme/review_records/record?id=6f1e3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e')
  })

  it('of an Agent session is the round that the session made, by its id', () => {
    expect(sessionRecordPath('acme', { id: '6f1e3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e', pr: 'https://github.com/acme/shop/pull/7', round: 1 }))
      .toBe('/acme/review_records/record?id=6f1e3a5c-2b4d-4f6a-8c0e-3d5b7f9a1c4e')
  })
})

describe('the decisions on a finding', () => {
  it('are its events in order, without the one that found it', () => {
    expect(decisionsOf({
      id: '3.F8', events: [
        { type: 'found' },
        { type: 'triage', decision: 'trivial' },
        { type: 'verify', verdict: 'CONFIRMED', pushed_back: true },
        { type: 'person', said: 'Fix it anyway', asks: 'fix' },
        { type: 'fix', files: ['otlp.go'] },
      ],
    })).toEqual(['trivial', 'verifier pushed back', 'person asks fix', 'fixed'])
  })

  it('name a verdict with no push back, a refound run and what the agent did', () => {
    expect(decisionsOf({
      id: 'P1', events: [
        { type: 'verify', verdict: 'REFUTED', pushed_back: false },
        { type: 'refound', run: 4 },
        { type: 'agent', found: 'only partly verified', changed: ['bin/otel-dev'] },
        { type: 'agent', found: 'it was fine', changed: [] },
      ],
    })).toEqual(['verifier refuted', 'found again in run 4', 'agent changed it', 'agent answered'])
  })

  it('are none for a finding with no events', () => {
    expect(decisionsOf({ id: 'T1-1' })).toEqual([])
    expect(decisionsOf({ id: 'T1-2', events: null })).toEqual([])
  })
})

describe('a finding\'s finder', () => {
  it('names the kind and the name', () => {
    expect(foundByText({ id: 'F1', found_by: { kind: 'reviewer', name: 'tests' } })).toBe('reviewer tests')
    expect(foundByText({ id: 'P1', found_by: { kind: 'person' } })).toBe('person')
    expect(foundByText({ id: 'X' })).toBe('unknown')
  })

  it('missed the reviews when a person, an agent or a test run found it', () => {
    expect(['person', 'agent', 'test', 'reviewer', undefined].map(kind => missedByTheReviews({ id: 'F', found_by: { kind } })))
      .toEqual([true, true, true, false, false])
  })
})

describe('the words of an event', () => {
  it('quote the person, and give the why, what the agent found and the files', () => {
    expect(eventWords({ type: 'person', said: 'Leave it', asks: 'ignore' })).toEqual(['“Leave it”'])
    expect(eventWords({ type: 'triage', decision: 'dispute', why: 'The caller checks it' })).toEqual(['The caller checks it'])
    expect(eventWords({ type: 'agent', found: 'Partly verified', changed: ['a.go', 'b.go'] })).toEqual(['Partly verified', 'a.go, b.go'])
    expect(eventWords({ type: 'found' })).toEqual([])
  })
})

describe('a confirmation and a run', () => {
  it('say whether the confirmation was given', () => {
    expect([true, false, null, undefined].map(givenText)).toEqual(['Given', 'Not given', 'Not known', 'Not known'])
  })

  it('name each reviewer with its model and effort', () => {
    expect(reviewersText({ run: 1, reviewers: [{ name: 'bugs-and-spec', model: 'opus', effort: 'xhigh' }, { name: 'code-quality', model: 'sonnet' }, { name: 'tests' }] }))
      .toBe('bugs-and-spec (opus, xhigh), code-quality (sonnet), tests')
    expect(reviewersText({ run: 2, reviewers: null })).toBe('')
  })

  it('has no data when an earlier record made it from a findings block that could not be read', () => {
    expect(runHasNoData({ run: 3, skill: null, trigger: null, stage: null, step: null, skipped: null, reviewers: null, verifier: null })).toBe(true)
    expect(runHasNoData({ run: 3 })).toBe(true)
  })

  it('has data when its block gives only its run number, with no skill', () => {
    expect(runHasNoData({ run: 1, block_run: 1, skill: null, stage: null, step: null, skipped: null, reviewers: null, verifier: null })).toBe(false)
  })

  it('has data when it has a skill, a stage, a step, a reviewer, a verifier or a skip', () => {
    for (const part of [{ skill: 'solidtrace:code-review' }, { stage: 'final' }, { step: 'parser-01' }, { reviewers: [{ name: 'bugs' }] },
      { verifier: { model: 'opus' } }, { skipped: 'docs only' }]) {
      expect(runHasNoData({ run: 1, ...part })).toBe(false)
    }
  })
})
