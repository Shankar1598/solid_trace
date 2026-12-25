import { expect, test, type Page, type Request } from '@playwright/test'
import { ADMIN } from '../support/data'
import { FakeDispatcher, rowLike } from '../support/fakeDispatcher'
import { rails } from '../support/rails'
import { watchErrors } from '../support/screens'

const SLUG = `runs-board-${Date.now().toString(36)}`
const MOVES = 'runqueued0000001'
const LIMIT = 'runaccountlimit1'
const WAITS = 'runwaitsperson01'
const PR = 'runopenpr0000001'
const ESTIMATED = 'runfailed0000001'
const CRITERIA = 'runcriteria00001'
const TAKEN = 'runtakentask0001'
const NONE = 'runnostages00001'

const fake = new FakeDispatcher()

const mixedRows = () => [
  ...new FakeDispatcher().rows,
  rowLike('runtakenover0001', { id: 'runenvironment02' }),
  rowLike(LIMIT, { id: CRITERIA, state: 'running', reason: '', stage: 'criteria', title: 'Sort the search results' }),
  rowLike(LIMIT, { id: TAKEN, state: 'taken_over', reason: 'taken over by Ana', stage: 'final_review', title: 'Round the prices' }),
  rowLike(LIMIT, { id: NONE, state: 'running', reason: '', stage: '', title: 'Rename the cart button' }),
]

test.beforeAll(async () => {
  await fake.start()
  rails(`
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    org = Organization.create!(name: ${JSON.stringify(SLUG)}, slug: ${JSON.stringify(SLUG)}, dispatcher_url: ${JSON.stringify(fake.url)})
    org.add_admin(admin)
    org.projects.create!(name: "Shop", slug: "shop")
    result = AgentSessionsSettings.turn_on(organization: org, user: admin, entries: ["flows.example/${SLUG}/*"], confirmed: true)
    raise result.errors.inspect unless result.done?
  `)
})

test.afterAll(async () => {
  rails(`Organization.where(slug: ${JSON.stringify(SLUG)}).each do |org|
    ApiToken.where(organization_id: org.id).destroy_all
    OrganizationUser.where(organization: org).delete_all
    org.destroy!
  end`)
  await fake.stop()
})

test.beforeEach(async () => {
  fake.rows = mixedRows()
  fake.boards = {}
  await fake.start()
})

const path = (query = '') => `/${SLUG}/runs${query}`
const column = (page: Page, key: string) => page.locator(`[data-run-column="${key}"]`)
const card = (page: Page, id: string) => page.locator(`[data-run-card="${id}"]`)
const listRow = (page: Page, id: string) => page.locator(`tr[data-run="${id}"]`)
const viewButton = (page: Page, name: 'Board' | 'List') =>
  page.getByRole('group', { name: 'View', exact: true }).getByRole('button', { name, exact: true })
const param = (page: Page, name: string) => new URL(page.url()).searchParams.get(name)

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled', fullPage: true })
}

// The page's reads of its own URL after it loaded.
function watchReads(page: Page) {
  const reads = { sent: 0, ended: 0 }
  const isRead = (request: Request) => request.resourceType() !== 'document' && new URL(request.url()).pathname === path()
  page.on('request', request => { if (isRead(request)) reads.sent++ })
  page.on('requestfinished', request => { if (isRead(request)) reads.ended++ })
  page.on('requestfailed', request => { if (isRead(request)) reads.ended++ })
  return reads
}

// Opens the board and stops the page's clock, so that only `pass` moves its timers.
async function openWithStoppedClock(page: Page) {
  await page.clock.install()
  const reads = watchReads(page)
  await page.goto(path())
  await expect(card(page, MOVES)).toBeVisible()
  const readsEnd = async () => {
    await page.waitForTimeout(200)
    await expect.poll(() => reads.ended, 'each read ends').toBe(reads.sent)
    await page.waitForTimeout(100)
  }
  // `pauseAt` refuses a time in the past, so the margin must be more than a slow call takes.
  // The jump also fires the board's timer one time, and that read must end before a test counts.
  await page.clock.pauseAt(await page.evaluate(() => Date.now()) + 60_000)
  await readsEnd()
  return {
    // Moves the clock, waits for the reads that it started, and gives their number.
    async pass(ms: number) {
      const before = reads.sent
      await page.clock.runFor(ms)
      await readsEnd()
      return reads.sent - before
    },
  }
}

async function setHidden(page: Page, hidden: boolean) {
  await page.evaluate(value => {
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => value })
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => (value ? 'hidden' : 'visible') })
    document.dispatchEvent(new Event('visibilitychange'))
  }, hidden)
}

test('the Runs page opens on a board that has each active Run in exactly one column', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto(path())
  await expect(card(page, MOVES)).toBeVisible()

  const board = await page.locator('[data-run-column]').evaluateAll(columns => columns.map(c => [
    c.getAttribute('data-run-column'), [...c.querySelectorAll('[data-run-card]')].map(e => e.getAttribute('data-run-card')),
  ]))
  expect(board).toEqual([
    ['needs_you', [WAITS]], ['queued', [MOVES]], ['criteria', [CRITERIA]], ['design', [LIMIT]], ['build', []],
    ['final_review', [TAKEN]], ['pr_open', [PR]], ['no_stages', [NONE]],
  ])
  await expect(page.locator('[data-run-card]'), 'no card is outside the columns').toHaveCount(7)
  for (const [key, label] of [['needs_you', 'Needs you'], ['queued', 'Queued'], ['criteria', 'Criteria'], ['design', 'Design'], ['build', 'Build'],
    ['final_review', 'Final review'], ['pr_open', 'PR open'], ['no_stages', 'No stages']]) {
    await expect(column(page, key).getByRole('heading', { name: label })).toBeVisible()
  }
  await expect(page.getByText('2 dev environments are in Machines.').getByRole('link', { name: 'Machines' })).toHaveAttribute('href', `/${SLUG}/machines`)

  await expect(card(page, WAITS)).toContainText('Fix the cart total')
  await expect(card(page, WAITS)).toContainText('Started by Ana')
  await expect(card(page, WAITS)).toContainText('2 of 6 tickets done')
  await expect(card(page, WAITS)).toContainText('Which rule wins?')
  await expect(card(page, WAITS)).toContainText('Build')
  await expect(card(page, TAKEN)).toContainText('Taken over')
  await expect(card(page, LIMIT)).toContainText('Waits on an account limit')
  await expect(card(page, MOVES)).toContainText('Tracker: Ben')
  await expect(card(page, MOVES)).not.toContainText(/tickets done|Taken over|Waits on/)

  await expect(viewButton(page, 'Board')).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('combobox', { name: 'Project' })).toBeVisible()
  await expect(page.getByRole('combobox', { name: 'State' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^Time range:/ })).toHaveCount(0)
  await shot(page, 'board')
  expect(errors).toEqual([])
})

test('a Run appears on an empty board, moves from Queued to Build and leaves, each within 5 seconds and with no page load', async ({ page }) => {
  const errors = watchErrors(page)
  const nextRead = { timeout: 7_000 } // the wait of 5 s, and the time of the read
  fake.rows = []
  await page.goto(path())
  await expect(column(page, 'queued')).toBeVisible()
  await expect(page.locator('[data-run-card]')).toHaveCount(0)
  await page.evaluate(() => { document.body.dataset.sameDocument = 'yes' })

  fake.rows = [rowLike(MOVES)]
  await expect(column(page, 'queued').locator(`[data-run-card="${MOVES}"]`)).toBeVisible(nextRead)

  fake.change(MOVES, { state: 'running', stage: 'build', ticket_count: 4, tickets_done: 1 })
  await expect(column(page, 'build').locator(`[data-run-card="${MOVES}"]`)).toBeVisible(nextRead)
  await expect(card(page, MOVES)).toHaveCount(1)
  await expect(card(page, MOVES)).toContainText('1 of 4 tickets done')

  fake.change(MOVES, { state: 'stopped', active: false })
  await expect(card(page, MOVES)).toHaveCount(0, nextRead)

  expect(await page.evaluate(() => document.body.dataset.sameDocument), 'the board moved with no page load').toBe('yes')
  expect(errors).toEqual([])
})

test('a Run that waits on a person is in Needs you with its question, and goes back to its stage after the answer', async ({ page }) => {
  const errors = watchErrors(page)
  const nextRead = { timeout: 7_000 }
  const needsYou = column(page, 'needs_you')
  const question = card(page, PR).locator('[data-text="question"]')
  const long = `Must the price use <b>the buyer's</b> currency?\n${'Two price rules fit this cart. '.repeat(20)}`.trim()
  await page.goto(path())
  await expect(needsYou.locator('[data-run-card]')).toHaveCount(1)
  await expect(column(page, 'pr_open').locator(`[data-run-card="${PR}"]`)).toBeVisible()

  fake.change(PR, { state: 'waiting_on_person', reason: 'needs a person', question: long })
  await expect(needsYou.locator(`[data-run-card="${PR}"]`)).toBeVisible(nextRead)
  await expect(card(page, PR)).toHaveCount(1)
  await expect(question).toContainText("Must the price use <b>the buyer's</b> currency?")
  await expect(question.locator('b'), 'the question is plain text').toHaveCount(0)
  await expect(question).toHaveAttribute('title', long)
  expect(await question.evaluate(e => e.scrollHeight > e.clientHeight), 'a long question is cut to a few lines').toBe(true)
  await expect(card(page, PR).locator('[data-run-stage]')).toHaveText('PR open')
  await shot(page, 'needs-you')

  fake.change(PR, { state: 'running', reason: '', question: undefined })
  await expect(column(page, 'pr_open').locator(`[data-run-card="${PR}"]`)).toBeVisible(nextRead)
  await expect(question).toHaveCount(0)
  expect(errors).toEqual([])
})

test('a hidden tab sends no request, and the board reads again when the tab shows', async ({ page }) => {
  const { pass } = await openWithStoppedClock(page)
  expect(await pass(5_000)).toBe(1)

  await setHidden(page, true)
  const lists = fake.lists.length
  expect(await pass(120_000)).toBe(0)
  expect(fake.lists.length, 'the Dispatcher gets no read').toBe(lists)

  await setHidden(page, false)
  fake.change(MOVES, { state: 'running', stage: 'build' })
  expect(await pass(5_000)).toBeGreaterThan(0)
  await expect(column(page, 'build').locator(`[data-run-card="${MOVES}"]`)).toBeVisible()
})

test('after failed reads the waits grow to 60 seconds, and the board keeps its last cards', async ({ page }) => {
  const errors = watchErrors(page)
  const { pass } = await openWithStoppedClock(page)
  const unreachable = page.getByRole('alert').filter({ hasText: 'Kitchen is unreachable' })
  await expect(unreachable).toHaveCount(0)

  await fake.stop()
  expect(await pass(5_000)).toBe(1)
  await expect(unreachable).toContainText(fake.url)
  await expect(card(page, MOVES)).toBeVisible()
  await expect(page.locator('[data-run-card]')).toHaveCount(7)
  await shot(page, 'board-unreachable')

  for (const seconds of [10, 20, 40, 60, 60]) {
    expect(await pass((seconds - 1) * 1_000), `no read before ${seconds} s`).toBe(0)
    expect(await pass(1_500), `one read after ${seconds} s`).toBe(1)
  }
  await expect(page.locator('[data-run-card]')).toHaveCount(7)

  await fake.start()
  fake.change(MOVES, { state: 'running', stage: 'build' })
  expect(await pass(60_000)).toBe(1)
  await expect(column(page, 'build').locator(`[data-run-card="${MOVES}"]`)).toBeVisible()
  await expect(unreachable).toHaveCount(0)
  expect(await pass(5_000), 'the wait is 5 s again').toBe(1)
  expect(errors).toEqual([])
})

test('when Console does not answer, the board keeps its cards, says so, and waits longer', async ({ page }) => {
  const { pass } = await openWithStoppedClock(page)
  await page.route(url => url.pathname === path(), route => route.abort())
  expect(await pass(5_000)).toBe(1)
  await expect(page.getByRole('alert').filter({ hasText: 'The board did not refresh. It shows the last answer.' })).toBeVisible()
  await expect(page.locator('[data-run-card]')).toHaveCount(7)
  expect(await pass(9_000)).toBe(0)
  expect(await pass(1_500)).toBe(1)
})

test('a click on a card opens the Run page', async ({ page }) => {
  await page.goto(path())
  await expect(card(page, WAITS)).toBeVisible()
  await card(page, WAITS).click()
  await expect(page).toHaveURL(new RegExp(`${path(`/${WAITS}`)}$`))
  await expect(page.getByRole('heading', { name: 'Fix the cart total' })).toBeVisible()

  await page.goBack()
  await expect(card(page, WAITS)).toBeVisible()
})

test('the Run page of a Run with no Build tickets shows what the PR gate refused and would refuse', async ({ page }) => {
  const errors = watchErrors(page)
  const head = '3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3'
  const row = {
    execution_id: 'x1', head_commit: head, open_tickets: [], no_check_passed: true, refuses: true, at: '2026-12-22T09:44:30Z',
    missing: [{ item: 'no_check', text: `no clean check passed at commit ${head}`, repair: 'run solidtrace check COMMAND with a clean work tree' }],
  }
  await page.goto(path(`/${NONE}`))
  await expect(page.getByRole('heading', { name: 'Rename the cart button' })).toBeVisible()
  const board = page.locator('[data-section="run-board"]')
  await expect(board, 'a Run with no tickets and no pr call has no board').toHaveCount(0)

  fake.boards[NONE] = { head_commit: head, would_refuse: [{ ...row, refused: false }, { ...row, refused: true }] }
  await page.reload()

  await expect(board.getByRole('heading', { name: 'PR gate', exact: true })).toBeVisible()
  await expect(board.locator('[data-would-refuse]')).toHaveText([
    `Would refuse the PR at 3f1c2ab: no clean check passed at commit ${head}`,
    `Refused the PR at 3f1c2ab: no clean check passed at commit ${head}`,
  ])
  await expect(board.locator('[data-run-stage], [data-stage-column]')).toHaveCount(0)
  await shot(page, 'pr-gate')
  expect(errors).toEqual([])
})

test('the URL keeps the view and the filters, and the List view says when a time is an estimate', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto(path())
  await expect(viewButton(page, 'Board')).toHaveAttribute('aria-pressed', 'true')
  await page.getByRole('combobox', { name: 'Project' }).click()
  await page.getByRole('option', { name: 'Shop', exact: true }).click()
  await expect.poll(() => param(page, 'project')).toBe('shop')
  expect(param(page, 'view'), 'a filter of the board keeps the board').toBe('board')
  await expect(viewButton(page, 'Board')).toHaveAttribute('aria-pressed', 'true')
  await expect(card(page, MOVES)).toBeVisible()
  await viewButton(page, 'List').click()
  await expect(listRow(page, ESTIMATED)).toBeVisible()
  expect(param(page, 'view')).toBe('list')
  await expect(page.locator('[data-run-card]')).toHaveCount(0)
  await expect(listRow(page, 'runtakenover0001'), 'the List view has the dev environments').toContainText('Dev environment')

  await expect(listRow(page, ESTIMATED).locator('time')).toHaveText(/^about .+ ago$/)
  await expect(listRow(page, ESTIMATED).locator('time')).toHaveAttribute('title', 'The exact time is not recorded')
  await expect(listRow(page, MOVES).locator('time')).toHaveText(/^(?!about ).+ ago$/)
  await expect(listRow(page, MOVES).locator('time')).not.toHaveAttribute('title', 'The exact time is not recorded')

  await page.reload()
  await expect(viewButton(page, 'List')).toHaveAttribute('aria-pressed', 'true')
  await expect(listRow(page, ESTIMATED)).toBeVisible()

  await page.goto(path('?project=shop&state=waiting_on_person&range=90d'))
  await expect(listRow(page, WAITS)).toBeVisible()
  await expect(page.locator('tr[data-run]')).toHaveCount(1)
  await viewButton(page, 'Board').click()
  await expect(card(page, MOVES), 'the board does not use the state').toBeVisible()
  const kept = () => ['view', 'project', 'state', 'range'].map(name => param(page, name))
  expect(kept()).toEqual(['board', 'shop', 'waiting_on_person', '90d'])

  await page.reload()
  await expect(card(page, MOVES)).toBeVisible()
  await viewButton(page, 'List').click()
  await expect(listRow(page, WAITS)).toBeVisible()
  await expect(page.locator('tr[data-run]')).toHaveCount(1)
  expect(kept()).toEqual(['list', 'shop', 'waiting_on_person', '90d'])
  expect(errors).toEqual([])
})
