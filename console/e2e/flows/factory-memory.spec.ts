import { test, expect, type Page } from '@playwright/test'
import { ADMIN, ORG, PROJECT } from '../support/data'
import { factoryFlow } from '../support/factoryFlow'

// Coding agents › Factory memory, with the real Dispatcher and the real
// wrapper (the flow stack) against this stack's Console and EventStore.
// A Run's scripted Claude Code saves db.md in its memory folder. Then a
// person opens the sidebar entry, filters to the Project, sees db.md with
// the Run's link, and edits it (version 2 by the person). A save from a
// version that another tab changed is refused, and the form keeps its
// text. Then the person deletes the file (it leaves the list, and its
// history stays). The Run page lists db.md.
// factory-memory-perf.spec.ts times the list page with 600 files.

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('factory-memory', ENTRY)
const REPOSITORY = `bitbucket.org/example/${PROJECT}`
const DB = '---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz before the tests.\n'
const EDITED = '---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz, then make test.\n'
const OTHER_TAB = '---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz, then make test -j4.\n'
const STALE = '---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz, then make test -v.\n'

const { solidtrace, signIn, control } = flow
const admin = () => flow.machine('admin')
const stack = () => flow.stack()

const awaitMessage = JSON.stringify({ fake: 'await_message' })
const init = JSON.stringify({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Read'] })
const reply = JSON.stringify({
  type: 'assistant', session_id: '', uuid: '', parent_tool_use_id: null,
  message: { id: 'msg_01Memory', type: 'message', role: 'assistant', model: 'claude-haiku-5-5', stop_reason: 'end_turn',
    content: [{ type: 'text', text: 'Done.' }] },
})
const result = JSON.stringify({ type: 'result', subtype: 'success', is_error: false, num_turns: 1, result: 'Done.',
  stop_reason: 'end_turn', session_id: '', uuid: '', total_cost_usd: 0 })
const done = (summary: string) => JSON.stringify({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'done', '--summary', summary] })
const sh = (command: string) => JSON.stringify({ fake: 'run', args: ['sh', '-c', command] })

let runId = ''

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
})

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled', fullPage: true })
}

test('a person sees what a Run saved in the Factory memory, edits it and deletes it', async ({ page, baseURL }) => {
  test.setTimeout(240_000)
  const dispatcher = ['--dispatcher', stack().dispatcher_url]
  await page.goto(`/${ORG}/runs`)
  await signIn(page, admin(), new URL(baseURL!).origin)
  let r = solidtrace(admin(), ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  r = solidtrace(admin(), ['projects', 'set', PROJECT, '--repository', REPOSITORY, '--connection', 'forge', ...dispatcher])
  expect(r.code, r.out + r.err).toBe(0)

  await control('POST', '/agent', {
    lines: [awaitMessage, init, sh(`printf '%s' '${DB}' > "$FAKE_HARNESS_MEMORY_DIR/db.md"`), done('Saved'), reply, result, awaitMessage],
  })
  const started = solidtrace(admin(), ['start', '--project', PROJECT, ...dispatcher, `Find how the tests run ${flow.run}`])
  expect(started.code, started.out + started.err + flow.log()).toBe(0)
  runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  await expect.poll(() => solidtrace(admin(), ['runs', 'get', ...dispatcher, runId]).out,
    { message: `Run ${runId} is done\n${flow.log()}`, timeout: 90_000, intervals: [1_000] }).toMatch(/^State:\s+done$/m)

  // The sidebar entry, in the Coding agents group after Evidence files.
  await page.goto(`/${ORG}/issues`)
  const nav = page.getByRole('navigation', { name: 'Main' })
  const group = nav.getByRole('button', { name: 'Coding agents' })
  if ((await group.getAttribute('aria-expanded')) === 'false') await group.click()
  const entries = nav.locator('a').filter({ hasText: /^(Agent sessions|Review records|Evidence files|Factory memory)$/ })
  await expect(entries).toHaveText(['Agent sessions', 'Review records', 'Evidence files', 'Factory memory'])
  await nav.getByRole('link', { name: 'Factory memory' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/factory_memory$`))
  await expect(page).toHaveTitle('Factory memory · SolidTrace')
  await expect(nav.getByRole('link', { name: 'Factory memory' })).toHaveAttribute('aria-current', 'page')

  // The filter, with the Project's made MEMORY.md.
  await page.getByRole('combobox', { name: 'Project' }).click()
  await page.getByRole('option', { name: 'SolidTrace Project', exact: true }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/factory_memory\\?project=${PROJECT}$`))
  const row = page.locator(`tr[data-memory="${PROJECT}/db.md"]`)
  await expect(row).toContainText('the tests need make dbz first')
  const runLink = row.locator('[data-cell="last-writer"]').getByRole('link', { name: `Run ${runId}` })
  await expect(runLink).toHaveAttribute('href', `/${ORG}/runs/${runId}`)
  await expect(page.locator('[data-section="memory-index"] pre')).toHaveText('- [db](db.md) — the tests need make dbz first')
  await shot(page, 'list-filtered')

  // Edit: version 2 by the person.
  await row.getByRole('link', { name: 'db.md' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/factory_memory/${PROJECT}/db\\.md$`))
  await expect(page.locator('[data-memory-text]')).toHaveText(DB.trimEnd())
  await page.getByRole('button', { name: 'Edit' }).click()
  await page.getByRole('textbox', { name: 'Text' }).fill(EDITED)
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Version 2', { exact: true }).first()).toBeVisible()
  await expect(page.locator('[data-memory-text]')).toHaveText(EDITED.trimEnd())
  const history = page.locator('[data-section="history"] tbody tr')
  await expect(history).toHaveCount(2)
  // The Dispatcher names a person writer as Console's token names the person: by email.
  await expect(history.nth(0).locator('[data-cell="writer"]')).toHaveText(ADMIN.email)
  await expect(history.nth(1).locator('[data-cell="writer"]')).toHaveText(`Run ${runId}`)
  await expect(page.locator('[data-diff] [data-line="removed"]')).toHaveText(['-Run make dbz before the tests.'])
  await expect(page.locator('[data-diff] [data-line="added"]')).toHaveText(['+Run make dbz, then make test.'])
  await shot(page, 'file-with-history')

  // A save from a version that is not current: another tab saved version 3 after this tab opened version 2.
  await page.getByRole('button', { name: 'Edit' }).click()
  const other = await page.context().newPage()
  await other.goto(page.url())
  await other.getByRole('button', { name: 'Edit' }).click()
  await other.getByRole('textbox', { name: 'Text' }).fill(OTHER_TAB)
  await other.getByRole('button', { name: 'Save' }).click()
  await expect(other.locator('[data-memory-text]')).toHaveText(OTHER_TAB.trimEnd())
  await other.close()
  await page.getByRole('textbox', { name: 'Text' }).fill(STALE)
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.locator('[data-error="memory"]')).toHaveText('The file changed since you opened it: version 3 is current')
  await expect(page.getByRole('textbox', { name: 'Text' })).toHaveValue(STALE)
  await expect(history).toHaveCount(3)
  await page.getByRole('button', { name: 'Cancel' }).click()
  await expect(page.locator('[data-memory-text]')).toHaveText(OTHER_TAB.trimEnd())

  // The version that a URL opens.
  await page.goto(`/${ORG}/factory_memory/${PROJECT}/db.md?version=1`)
  await expect(page.locator('[data-section="version"]')).toHaveAttribute('data-version-open', '1')
  await expect(page.locator('[data-diff] [data-line="removed"]')).toHaveCount(0)

  // Delete: it leaves the list, and its history stays.
  page.once('dialog', dialog => dialog.accept())
  await page.getByRole('button', { name: 'Delete' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/factory_memory\\?project=${PROJECT}$`))
  await expect(page.getByText('Deleted db.md. Its history stays.')).toBeVisible()
  await expect(page.locator(`tr[data-memory="${PROJECT}/db.md"]`)).toHaveCount(0)
  await page.goto(`/${ORG}/factory_memory/${PROJECT}/db.md`)
  await expect(page.locator('[data-mark="deleted"]')).toBeVisible()
  await expect(history).toHaveCount(4)
  await expect(history.nth(0)).toContainText('Deleted')

  // The Run page lists the version that the Run wrote, with its link.
  await page.goto(`/${ORG}/runs/${runId}`)
  const memory = page.locator('[data-section="memory"]')
  await expect(memory.getByRole('link', { name: 'db.md' })).toHaveAttribute('href', `/${ORG}/factory_memory/${PROJECT}/db.md?version=1`)
  await memory.getByRole('link', { name: 'db.md' }).click()
  await expect(page.locator('[data-section="version"]')).toHaveAttribute('data-version-open', '1')
})
