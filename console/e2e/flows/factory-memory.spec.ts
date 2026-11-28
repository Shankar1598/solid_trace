import { test, expect, type Page } from '@playwright/test'
import { writeFileSync } from 'node:fs'
import { ADMIN, ORG, PROJECT } from '../support/data'
import { factoryFlow, rails } from '../support/factoryFlow'

// Coding agents › Factory memory, with the real Dispatcher and the real
// wrapper (the flow stack) against this stack's Console and EventStore.
// A Run's scripted Claude Code saves db.md in its memory folder. Then a
// person opens the sidebar entry, filters to the Project, sees db.md with
// the Run's link, edits it (version 2 by the person) and deletes it (it
// leaves the list, and its history stays). The Run page lists db.md.
// The second test times the list page with 3 Projects × 200 files against
// the Review records page.

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('factory-memory', ENTRY)
const REPOSITORY = `bitbucket.org/example/${PROJECT}`
const DB = '---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz before the tests.\n'
const EDITED = '---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz, then make test.\n'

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
  await expect(history).toHaveCount(3)
  await expect(history.nth(0)).toContainText('Deleted')

  // The Run page lists the version that the Run wrote, with its link.
  await page.goto(`/${ORG}/runs/${runId}`)
  const memory = page.locator('[data-section="memory"]')
  await expect(memory.getByRole('link', { name: 'db.md' })).toHaveAttribute('href', `/${ORG}/factory_memory/${PROJECT}/db.md?version=1`)
  await memory.getByRole('link', { name: 'db.md' }).click()
  await expect(page.locator('[data-section="version"]')).toHaveAttribute('data-version-open', '1')
})

// The time of Console's controller action, from its Server-Timing header.
async function serverTime(page: Page, path: string): Promise<number> {
  const response = await page.request.get(path)
  expect(response.status(), path).toBe(200)
  const timing = response.headers()['server-timing'] ?? ''
  const action = timing.split(',').map(s => s.trim()).find(s => s.startsWith('process_action.action_controller'))
  return Number(action!.match(/dur=([\d.]+)/)![1])
}

const median = (values: number[]) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)]

test('the list page answers within 300 ms with 3 Projects of 200 files each', async ({ page }, testInfo) => {
  test.setTimeout(180_000)
  const dispatcher = ['--dispatcher', stack().dispatcher_url]
  const slugs = [PROJECT, `${PROJECT}-memory-2`, `${PROJECT}-memory-3`]
  rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    ${JSON.stringify(slugs.slice(1))}.each { |slug| org.projects.find_or_create_by!(slug: slug) { |p| p.name = slug } }
  `)
  for (const slug of slugs.slice(1)) {
    const r = solidtrace(admin(), ['projects', 'set', slug, '--repository', `bitbucket.org/example/${slug}`, '--connection', 'forge', ...dispatcher])
    expect(r.code, r.out + r.err).toBe(0)
  }
  // 600 files through the Dispatcher's API, 8 at a time, with one factory token of the admin.
  const made = rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    token = Oauth::ConsoleToken.issue(user: User.find_by!(email: ${JSON.stringify(ADMIN.email)}), organization: org)
    base = InstanceSetting.current.dispatcher_url.chomp("/")
    jobs = Queue.new
    ${JSON.stringify(slugs)}.each { |slug| 200.times { |i| jobs << [slug, format("note-%03d.md", i)] } }
    jobs.close
    codes = Queue.new
    Array.new(8) do
      Thread.new do
        Net::HTTP.start(URI(base).host, URI(base).port) do |http|
          while (job = jobs.pop)
            slug, name = job
            text = "---\\nname: #{name}\\ndescription: Fact #{name} of #{slug}, which a Run learned\\n---\\n" + ("A line of the memory.\\n" * 40)
            request = Net::HTTP::Post.new("/api/v1/projects/#{slug}/memory", "Authorization" => "Bearer #{token}", "Content-Type" => "application/json")
            request.body = { name: name, text: text }.to_json
            codes << http.request(request).code
          end
        end
      end
    end.each(&:join)
    print Array.new(codes.size) { codes.pop }.tally.to_json
  `)
  writeFileSync(testInfo.outputPath('creates.json'), made)
  expect(JSON.parse(made)).toEqual({ 201: 600 })

  await page.goto(`/${ORG}/factory_memory`)
  await expect(page.locator('tr[data-memory]')).toHaveCount(600)
  await shot(page, 'list-600')

  // The baseline first: the Review records page on the same stack.
  const times = async (path: string) => {
    await serverTime(page, path)
    const all: number[] = []
    for (let i = 0; i < 5; i++) all.push(await serverTime(page, path))
    return all
  }
  const reviewRecords = await times(`/${ORG}/review_records`)
  const memoryList = await times(`/${ORG}/factory_memory`)
  const memoryFiltered = await times(`/${ORG}/factory_memory?project=${PROJECT}`)
  const report = { review_records_ms: reviewRecords, factory_memory_ms: memoryList, factory_memory_filtered_ms: memoryFiltered,
    medians: { review_records: median(reviewRecords), factory_memory: median(memoryList), factory_memory_filtered: median(memoryFiltered) } }
  writeFileSync(testInfo.outputPath('perf.json'), JSON.stringify(report, null, 2))
  console.log(`perf: ${JSON.stringify(report)}`)
  expect(median(memoryList)).toBeLessThan(300)
  expect(median(memoryFiltered)).toBeLessThan(300)
})
