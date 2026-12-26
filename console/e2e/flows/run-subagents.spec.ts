import { expect, test, type Page } from '@playwright/test'
import { ADMIN } from '../support/data'
import { FakeDispatcher, rowLike } from '../support/fakeDispatcher'
import { rails } from '../support/rails'
import { watchErrors } from '../support/screens'

const SLUG = `subagents-${Date.now().toString(36)}`
const RUN = 'runsubagents0001'
const HTML = 'Find <b>the price</b> rules'

const fake = new FakeDispatcher()

interface Subagent {
  execution_id: string
  description: string
  agent_type: string
  model: string
  ticket: string
  role: string
  started_at: string
  ended_at: string | null
  working: boolean
}

const subagent = (description: string, fields: Partial<Subagent> = {}): Subagent => ({
  execution_id: 'x1', description, agent_type: 'general-purpose', model: 'claude-opus-5-5', ticket: '', role: '',
  started_at: '2026-12-22T09:52:00Z', ended_at: null, working: true, ...fields,
})
const implementer = subagent('T2 implementer: add the tax line', { ticket: 'T2', role: 'implementer' })
const verifier = subagent('T2 verifier: run the tests', { ticket: 'T2', role: 'verifier', model: 'claude-haiku-5-5' })
const designer = subagent('branch designer: the price rules', { ticket: 'branch', role: 'designer' })
const search = subagent(HTML, { agent_type: 'Explore' })
const end = (s: Subagent): Subagent => ({ ...s, ended_at: '2026-12-22T09:58:00Z', working: false })

const ticket = (id: string, title: string, stage: string) => ({ id, title, stage, fail_count: 0, contract_commits: [], test_commands: [] })
const TICKETS = [ticket('T1', 'The price rules', 'done'), ticket('T2', 'The tax line', 'build')]

// As the Dispatcher does, the Run has all its subagents, and its row the ones that work now.
function dispatcherHas(subagents: Subagent[], tickets = TICKETS) {
  fake.boards[RUN] = { tickets, subagents }
  fake.change(RUN, { subagents: subagents.filter(s => s.working) })
}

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

test.beforeEach(() => {
  fake.rows = [rowLike('runaccountlimit1', { id: RUN, state: 'running', reason: '', stage: 'build', title: 'Add the tax line' })]
  fake.boards = {}
})

const nextRead = { timeout: 7_000 } // the wait of 5 s, and the time of the read

const markDocument = (page: Page) => page.evaluate(() => { document.body.dataset.sameDocument = 'yes' })
const sameDocument = (page: Page) => page.evaluate(() => document.body.dataset.sameDocument)

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled', fullPage: true })
}

test('the Run page shows the subagents that work now, on the card of their ticket and in a list, and moves with no page load', async ({ page }) => {
  const errors = watchErrors(page)
  dispatcherHas([])
  await page.goto(`/${SLUG}/runs/${RUN}`)
  const board = page.locator('[data-section="run-board"]')
  const lines = (id: string) => board.locator(`[data-ticket="${id}"] [data-subagent]`)
  const others = board.getByText('Other subagents that work now')
  await expect(board.locator('[data-ticket]')).toHaveCount(2)
  await expect(lines('T2')).toHaveCount(0)
  await expect(others).toHaveCount(0)
  await markDocument(page)

  dispatcherHas([implementer, verifier, designer, search])
  await expect(lines('T2')).toHaveCount(2, nextRead)
  await expect(lines('T2').nth(0)).toContainText('implementer')
  await expect(lines('T2').nth(0)).toContainText('claude-opus-5-5')
  await expect(lines('T2').nth(1)).toContainText('verifier')
  await expect(lines('T2').nth(1)).toContainText('claude-haiku-5-5')
  await expect(lines('T1')).toHaveCount(0)
  await expect(others).toBeVisible()
  await expect(board).toContainText('branch designer')
  await expect(board, 'the description is plain text').toContainText(HTML)
  await shot(page, 'run-page-subagents')

  dispatcherHas([implementer, end(verifier), end(designer), end(search)])
  await expect(lines('T2')).toHaveCount(1, nextRead)
  await expect(lines('T2')).toContainText('implementer')
  await expect(others).toHaveCount(0)

  dispatcherHas([end(implementer), end(verifier), end(designer), end(search)])
  await expect(lines('T2')).toHaveCount(0, nextRead)
  await expect(board.locator('[data-ticket]')).toHaveCount(2)

  dispatcherHas([end(implementer), verifier, end(designer), end(search)])
  await expect(lines('T2'), 'a resumed subagent shows again').toHaveCount(1, nextRead)
  await expect(lines('T2')).toContainText('verifier')

  expect(await sameDocument(page), 'the board moved with no page load').toBe('yes')
  expect(errors).toEqual([])
})

test('the Run page of a Run with no Build tickets has a board only while a subagent works', async ({ page }) => {
  const errors = watchErrors(page)
  dispatcherHas([end(search)], [])
  await page.goto(`/${SLUG}/runs/${RUN}`)
  await expect(page.getByRole('heading', { name: 'Add the tax line' })).toBeVisible()
  const board = page.locator('[data-section="run-board"]')
  await expect(board).toHaveCount(0)
  await markDocument(page)

  dispatcherHas([search], [])
  await expect(board.getByRole('heading', { name: 'Subagents', exact: true })).toBeVisible(nextRead)
  await expect(board).toContainText(HTML)
  await expect(board.locator('[data-run-stage], [data-stage-column]')).toHaveCount(0)
  await shot(page, 'run-page-no-tickets')

  dispatcherHas([end(search)], [])
  await expect(board).toHaveCount(0, nextRead)

  expect(await sameDocument(page), 'the board moved with no page load').toBe('yes')
  expect(errors).toEqual([])
})

test('a card of the Runs board has one line for the subagents that work now, with the count of the others', async ({ page }) => {
  const errors = watchErrors(page)
  dispatcherHas([])
  await page.goto(`/${SLUG}/runs`)
  const card = page.locator(`[data-run-card="${RUN}"]`)
  const line = card.locator('[data-subagents]')
  await expect(card).toBeVisible()
  await expect(line).toHaveCount(0)
  await markDocument(page)

  dispatcherHas([search, verifier, implementer])
  await expect(line).toHaveText('T2 verifier and 2 others', nextRead)
  await shot(page, 'runs-board-subagents')

  dispatcherHas([search, verifier, end(implementer)])
  await expect(line).toHaveText('T2 verifier and 1 other', nextRead)

  dispatcherHas([search, end(verifier), end(implementer)])
  await expect(line, 'the description is plain text').toHaveText(HTML, nextRead)

  dispatcherHas([end(search), end(verifier), end(implementer)])
  await expect(line).toHaveCount(0, nextRead)

  dispatcherHas([end(search), verifier, end(implementer)])
  await expect(line, 'a resumed subagent shows again').toHaveText('T2 verifier', nextRead)

  expect(await sameDocument(page), 'the board moved with no page load').toBe('yes')
  expect(errors).toEqual([])
})
