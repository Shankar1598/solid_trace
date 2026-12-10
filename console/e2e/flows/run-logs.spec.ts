import { test, expect } from '@playwright/test'
import { ORG, PROJECT } from '../support/data'
import { factoryFlow } from '../support/factoryFlow'
import { rails } from '../support/rails'
import { watchErrors } from '../support/screens'

// The flow stack's wrappers start this Vector, with no Docker program: the
// flow proves the file source and the end's drain.
const VECTOR = process.env.FACTORYTEST_VECTOR

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('run-logs', ENTRY)
const LOGS_PROJECT = `run-logs-${flow.run}`
const LINES = [`run logs flow ${flow.run}: the cart test starts`, `run logs flow ${flow.run}: the cart test passes`]

const { solidtrace, signIn, control } = flow
const admin = () => flow.machine('admin')

test.skip(!VECTOR, 'FACTORYTEST_VECTOR names no Vector program')
test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
  rails(`Project.find_by(slug: ${JSON.stringify(LOGS_PROJECT)})&.destroy`)
})

type Log = { message: string; service?: string; file?: string; attributes?: Record<string, unknown> }

const field = (log: Log, name: string) => log.attributes?.[name] ?? (log as Record<string, unknown>)[name]

test('a Run with [logs] sends the lines of its listed file to the Logs Project, and its Run page links to them', async ({ page, baseURL }) => {
  test.setTimeout(300_000)
  const errors = watchErrors(page)
  const origin = new URL(baseURL!).origin

  await page.goto(`/${ORG}/projects/new`)
  await page.getByLabel('Name').fill(`Run logs ${flow.run}`)
  await page.getByRole('button', { name: 'Create project' }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/projects$`))
  await page.goto(`/${ORG}/projects/${LOGS_PROJECT}/logs?range=1h`)
  const shown = page.getByRole('tabpanel').and(page.locator(':not([inert])'))
  await expect(shown).toContainText(/Authorization: Bearer [0-9a-f]{32}/)
  const key = (await shown.textContent())!.match(/Authorization: Bearer ([0-9a-f]{32})/)![1]

  await signIn(page, admin(), origin)
  const dispatcher = ['--dispatcher', flow.stack().dispatcher_url]
  const cli = (args: string[], input = '') => {
    const r = solidtrace(admin(), [...args, ...dispatcher], input)
    expect(r.code, `solidtrace ${args.join(' ')}\n${r.out}${r.err}`).toBe(0)
    return r
  }
  cli(['connections', 'set', 'forge', '--kind', 'bitbucket'], flow.stack().forge_token)
  cli(['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/${PROJECT}`, '--connection', 'forge'])
  cli(['projects', 'secrets', 'set', PROJECT, 'RUN_LOGS_KEY'], key + '\n')
  await control('POST', '/push', { repo: `example/${PROJECT}`, message: 'Send the Run Logs', files: {
    '.solidtrace/factory.toml': `[logs]\nproject = "${LOGS_PROJECT}"\nkey = "\${RUN_LOGS_KEY}"\nfiles = ["log/test.log"]\n`,
  } })

  const line = (o: unknown) => JSON.stringify(o)
  await control('POST', '/agent', { lines: [
    line({ fake: 'await_message' }),
    line({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash'] }),
    line({ fake: 'run', args: ['sh', '-c', `mkdir -p log && printf '%s\\n' '${LINES[0]}' '${LINES[1]}' >>log/test.log`] }),
    line({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'done', '--summary', 'The cart test passes'] }),
    line({ type: 'result', subtype: 'success', is_error: false, num_turns: 1, result: 'Done.', stop_reason: 'end_turn',
      session_id: '', uuid: '', total_cost_usd: 0 }),
    line({ fake: 'await_message' }),
  ] })
  const started = cli(['start', '--project', PROJECT, `Run the cart test ${flow.run}`])
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  await expect.poll(() => solidtrace(admin(), ['runs', 'get', ...dispatcher, runId]).out,
    { message: `Run ${runId} is done\n${flow.log()}`, timeout: 120_000, intervals: [1_000] }).toMatch(/^State:\s+done$/m)

  const query = `where run_id == "${runId}"`
  let logs: Log[] = []
  await expect.poll(() => {
    logs = JSON.parse(rails(`
      project = Project.find_by!(slug: ${JSON.stringify(LOGS_PROJECT)})
      print EventStore.query_logs(project_id: project.id, query: ${JSON.stringify(query)}, from: 1.hour.ago, to: 1.minute.from_now)["logs"].to_json
    `))
    return logs.map(l => l.message).sort()
  }, { message: `the Run Logs of ${runId} in ${LOGS_PROJECT}\n${flow.log()}`, timeout: 90_000, intervals: [2_000] }).toEqual(LINES)
  const execution = (await control('GET', '/executions') as { executions: string[] }).executions.at(-1)
  for (const log of logs) {
    console.log(`Log: ${JSON.stringify(log)}`)
    expect([field(log, 'run_id'), field(log, 'execution_id'), field(log, 'file'), field(log, 'service')])
      .toEqual([runId, execution, 'log/test.log', 'file'])
  }

  await expect(async () => {
    await page.goto(`/${ORG}/runs/${runId}`)
    await expect(page.locator('[data-section="events"] [data-event="logs_stopped"]')).toHaveCount(1, { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(page.locator('[data-section="events"] [data-event="logs_started"]')).toHaveCount(1)
  await expect(page.locator('[data-section="events"] [data-event="logs_stopped"]')).toContainText(/Vector stopped after [\d.]+ s/)
  await expect(page.locator('[data-section="events"] [data-event="logs_not_sent"]')).toHaveCount(0)

  await page.getByRole('link', { name: `Run Logs in ${LOGS_PROJECT}` }).click()
  await expect(page).toHaveURL(new RegExp(`/${ORG}/projects/${LOGS_PROJECT}/logs\\?.*q=where`))
  for (const text of LINES) await expect(page.getByText(text).first()).toBeVisible({ timeout: 30_000 })
  await page.screenshot({ path: test.info().outputPath('run-logs-explorer.png') })
  expect(errors).toEqual([])
})
