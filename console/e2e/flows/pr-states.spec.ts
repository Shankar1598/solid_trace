import { test, expect } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { resolve } from 'node:path'
import { shortSession, type FixtureSession } from '../support/agentTranscripts'
import { ADMIN, ORG } from '../support/data'
import { watchErrors } from '../support/screens'

// The PR states: the PR's title as the name of its record, the State column of the Review records list, the State
// line of the Review record page with the commits after the last review,
// and the forge tokens on Settings → Agent sessions. The flow uploads five
// Agent sessions with a Review record each,
// as the capture does, and puts in the PR states that PullRequestStatesJob
// keeps. The PRs are on a host that no forge adapter knows, so no run of the
// job calls a forge.

const RUN = Date.now().toString(36)
const ENTRY = 'flows.example/flowteam/*'
const REPOSITORY = `flows.example/flowteam/pr-states-${RUN}`
const TOKEN_NAME = `e2e pr states ${RUN}`
const INGEST_URL = process.env.E2E_INGEST_URL ?? 'http://localhost:4000'
const PR = (n: number) => `https://github.example/flowteam/pr-states-${RUN}/pull/${n}`
const MERGED_PR = PR(1)
const OPEN_PR = PR(2)
const NO_STATE_PR = PR(3)
const NO_HEAD_PR = PR(4)
const NO_NEW_COMMITS_PR = PR(5)
const MERGED_TITLE = `Fix the <b>cart</b> ${RUN}`
const REVIEWED = 'b'.repeat(40)
const MERGE = '0123456789abcdef0123456789abcdef01234567'
const ERROR = 'read PR 2: GitHub answered 404 (the PR is not there, or the token cannot read its repository)'
const consoleDir = resolve(__dirname, '../..')

const rails = (code: string) => execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', code], {
  cwd: consoleDir, stdio: 'pipe', timeout: 120_000,
}).toString().trim()

const usage = { input: 10, output: 20, cacheRead: 0, cacheWrite: 0 }
const sessions = [MERGED_PR, OPEN_PR, NO_STATE_PR, NO_HEAD_PR, NO_NEW_COMMITS_PR].map(pr => ({ pr, session: shortSession('/work/shop', `Open the PR ${pr}`, usage) }))
let token = ''

const findProject = `Organization.find_by!(slug: ${JSON.stringify(ORG)}).agent_project`

test.beforeAll(() => {
  token = rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    project = org.agent_project
    result = if project
      AgentSessionsSettings.save(project: project, user: admin, entries: project.captured_repositories | [${JSON.stringify(ENTRY)}], confirmed: true)
    else
      AgentSessionsSettings.turn_on(organization: org, user: admin, entries: [${JSON.stringify(ENTRY)}], confirmed: true)
    end
    raise result.errors.inspect unless result.done?
    project = result.project
    reviewed = ${JSON.stringify(REVIEWED)}
    project.pull_request_states.create!(url: PullRequestState.url_key(${JSON.stringify(MERGED_PR)}), title: ${JSON.stringify(MERGED_TITLE)}, state: "merged", base: "main",
      merge_commit: ${JSON.stringify(MERGE)}, closed_at: Time.utc(2026, 11, 30, 10), checked_at: Time.current,
      after_review: { status: "known", reviewed_head: reviewed, commits: [
        { hash: "c" * 40, at: "2026-11-30T08:00:00Z", subject: "Fix the cart total" },
        { hash: "d" * 40, at: "2026-11-30T09:00:00Z", subject: "Fix the <b>cart</b> page" },
      ] })
    project.pull_request_states.create!(url: PullRequestState.url_key(${JSON.stringify(OPEN_PR)}), state: "open", base: "main",
      checked_at: Time.utc(2026, 12, 1, 9), error: ${JSON.stringify(ERROR)},
      after_review: { status: "head_not_in_pr", reviewed_head: reviewed, commits: [] })
    project.pull_request_states.create!(url: PullRequestState.url_key(${JSON.stringify(NO_HEAD_PR)}), state: "open", base: "main",
      checked_at: Time.current, after_review: { status: "no_reviewed_head", reviewed_head: nil, commits: [] })
    project.pull_request_states.create!(url: PullRequestState.url_key(${JSON.stringify(NO_NEW_COMMITS_PR)}), state: "closed",
      closed_at: Time.utc(2026, 11, 29, 9), checked_at: Time.current,
      after_review: { status: "known", reviewed_head: reviewed, commits: [] })
    print ApiToken.issue!(user: admin, name: ${JSON.stringify(TOKEN_NAME)}, scopes: ["sessions:write"], organization_id: org.id).last
  `)
})

test.afterAll(() => {
  rails(`
    ApiToken.where(name: ${JSON.stringify(TOKEN_NAME)}).delete_all
    project = ${findProject}
    project.pull_request_states.where("url LIKE ?", "%pr-states-${RUN}%").delete_all
    project.update!(bitbucket_token: nil, bitbucket_email: nil, github_token: nil)
  `)
})

async function ingest(session: FixtureSession, query: Record<string, string>, body: string) {
  const answer = await fetch(`${INGEST_URL}/api/agent/v1/agent-sessions/${session.id}/files?${new URLSearchParams(query)}`, {
    method: 'POST', headers: { Authorization: `Bearer ${token}` }, body,
  })
  expect(answer.status, await answer.text()).toBeLessThan(300)
}

const fileQuery = (path: string) => ({ path, version: '1', offset: '0', harness: 'claude-code', repository: REPOSITORY })

/** Uploads the session's transcript, and the record as the file that solidtrace review final writes. */
async function uploadWithRecord(session: FixtureSession, pr: string) {
  const [transcript, lines] = Object.entries(session.files)[0]
  await ingest(session, fileQuery(transcript), lines)
  const record = JSON.stringify({
    version: 2, sessions: [{ id: session.id, title: `PR states ${RUN}` }], pr, round: 1,
    story: { started_from: 'The person asked for a cart page.', changes: [], reviews: [], after_review: [], sessions: [] },
    reviews: [], findings: [], confirmations: [],
  })
  const path = `${session.id}/solidtrace/review-records/round-1-${createHash('sha256').update(pr).digest('hex').slice(0, 12)}.json`
  await ingest(session, { ...fileQuery(path), content_hash: createHash('sha256').update(record).digest('hex') }, record)
}

test('the Review records pages show the PR state, and an Admin saves the forge tokens', async ({ page }) => {
  test.setTimeout(120_000)
  const errors = watchErrors(page)
  for (const { pr, session } of sessions) await uploadWithRecord(session, pr)

  // The list: a State column, empty for a PR with no state.
  const row = (pr: string) => page.locator(`[data-review-record="${pr}"]`)
  await expect(async () => {
    await page.goto(`/${ORG}/review_records`)
    for (const { pr } of sessions) await expect(row(pr)).toBeVisible({ timeout: 1_000 })
  }).toPass({ timeout: 30_000 })
  await expect(page.getByRole('columnheader', { name: 'State' })).toBeVisible()
  // " · N after review" only when commits came after the last review.
  await expect(row(MERGED_PR).locator('[data-cell="state"]')).toHaveText('Merged · 2 after review')
  await expect(row(OPEN_PR).locator('[data-cell="state"]')).toHaveText('Open')
  await expect(row(NO_STATE_PR).locator('[data-cell="state"]')).toHaveText('')
  await expect(row(NO_HEAD_PR).locator('[data-cell="state"]')).toHaveText('Open')
  await expect(row(NO_NEW_COMMITS_PR).locator('[data-cell="state"]')).toHaveText('Closed')
  await page.screenshot({ path: test.info().outputPath('list.png') })

  // The record page: one State line, the error of the last read, and the commits after the last review.
  const afterReview = page.locator('[data-fact="pr-after-review"]')
  // The name of a record is its PR's title, as text, else the PR.
  await expect(row(OPEN_PR).getByRole('link', { name: OPEN_PR })).toBeVisible()
  await row(MERGED_PR).getByRole('link', { name: MERGED_TITLE }).click()
  await expect(page.locator('[data-title]')).toHaveText(MERGED_TITLE)
  await expect(page.locator('[data-section="review-record-header"]').getByRole('link', { name: MERGED_PR })).toBeVisible()
  await expect(page.locator('[data-fact="pr-state"]')).toHaveText(/^Merged into main at .+ as 0123456789ab/)
  await expect(afterReview).toContainText('After the last review: 2 commits that no review saw')
  const commits = afterReview.locator('[data-fact="pr-after-review-commits"] li')
  await expect(commits).toHaveCount(2)
  await expect(commits.nth(0)).toHaveText(/^cccccccccccc .+ Fix the cart total$/)
  // A subject is text, never HTML.
  await expect(commits.nth(1)).toHaveText(/^dddddddddddd .+ Fix the <b>cart<\/b> page$/)
  await page.screenshot({ path: test.info().outputPath('record-after-review.png') })
  await page.goto(`/${ORG}/review_records/record?${new URLSearchParams({ key: OPEN_PR })}`)
  await expect(page.locator('[data-fact="pr-state"]')).toContainText('Open (checked ')
  await expect(page.locator('[data-fact="pr-state-error"]')).toHaveText(ERROR)
  await expect(afterReview).toHaveText('After the last review: the PR no longer has the reviewed head bbbbbbbbbbbb: a rebase or a force-push after the review')
  await page.screenshot({ path: test.info().outputPath('record.png') })
  await page.goto(`/${ORG}/review_records/record?${new URLSearchParams({ key: NO_HEAD_PR })}`)
  await expect(afterReview).toHaveText('After the last review: not known: the Review record has no reviewed head')
  await page.goto(`/${ORG}/review_records/record?${new URLSearchParams({ key: NO_NEW_COMMITS_PR })}`)
  await expect(afterReview).toHaveText('After the last review: no new commits')
  await expect(page.locator('[data-fact="pr-after-review-commits"]')).toHaveCount(0)
  await page.goto(`/${ORG}/review_records/record?${new URLSearchParams({ key: NO_STATE_PR })}`)
  await expect(page.locator('[data-section="review-record-header"]')).toBeVisible()
  await expect(page.locator('[data-fact="pr-state"]')).toHaveCount(0)

  // Settings → Agent sessions: the tokens are saved, and the page says only whether each is set.
  await page.goto(`/${ORG}/settings/agent_sessions`)
  const section = page.locator('[data-section="pr-states"]')
  await expect(section.locator('[data-fact="pr-states-read"]')).toContainText(/Last good read: .+\. \d+ PRs? ha(s|ve) an error\./)
  const github = section.locator('[data-forge="github"]')
  const bitbucket = section.locator('[data-forge="bitbucket"]')
  await expect(github.locator('[data-fact="token-status"]')).toHaveText('Not set. Console reads the PRs of public repositories only.')

  await github.getByLabel('Token', { exact: true }).fill(`gh-flow-secret-${RUN}`)
  await github.getByRole('button', { name: 'Save' }).click()
  await expect(github.locator('[data-fact="token-status"]')).toHaveText('Set.')
  await expect(github.getByLabel('New token')).toHaveValue('')

  await bitbucket.getByLabel('Email (only for a person\'s API token)').fill('ada@flows.example')
  await bitbucket.getByLabel('Token', { exact: true }).fill(`bb-flow-secret-${RUN}`)
  await bitbucket.getByRole('button', { name: 'Save' }).click()
  await expect(bitbucket.locator('[data-fact="token-status"]')).toHaveText('Set. With the email ada@flows.example (Basic auth).')
  await page.screenshot({ path: test.info().outputPath('settings.png') })

  await page.reload()
  expect(await page.content()).not.toContain('flow-secret')
  expect(rails(`p = ${findProject}; print [p.github_token, p.bitbucket_token, p.bitbucket_email].join(" ")`))
    .toBe(`gh-flow-secret-${RUN} bb-flow-secret-${RUN} ada@flows.example`)

  await bitbucket.getByRole('button', { name: 'Remove' }).click()
  await expect(bitbucket.locator('[data-fact="token-status"]')).toHaveText('Not set. Console does not read the Bitbucket PRs.')
  await expect(github.locator('[data-fact="token-status"]')).toHaveText('Set.')
  expect(errors).toEqual([])
})
