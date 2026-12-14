import { test, expect } from '@playwright/test'
import { writeFileSync } from 'node:fs'
import { ORG, PROJECT } from '../support/data'
import { factoryFlow } from '../support/factoryFlow'
import { watchErrors } from '../support/screens'

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('repo-plugins', ENTRY)
const WORD = `PLUGIN-OK-${flow.run}`

const { solidtrace, signIn, control } = flow
const admin = () => flow.machine('admin')

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
})

// The repository has a marketplace in its folder mkt, with the plugin hello
// and its skill greet, and its .claude/settings.json enables that plugin
// and one of a marketplace that it does not name.
const repository = {
  '.claude/settings.json': JSON.stringify({
    enabledPlugins: { 'hello@team-mkt': true, 'off@team-mkt': false, 'missing@nowhere': true },
    extraKnownMarketplaces: { 'team-mkt': { source: { source: 'directory', path: './mkt' } } },
  }),
  'mkt/.claude-plugin/marketplace.json': JSON.stringify({ name: 'team-mkt', plugins: [{ name: 'hello', source: './plugins/hello' }] }),
  'mkt/plugins/hello/.claude-plugin/plugin.json': JSON.stringify({ name: 'hello', version: '1.0.0' }),
  'mkt/plugins/hello/skills/greet/SKILL.md': `---\nname: greet\ndescription: Greet.\n---\nSay ${WORD}.\n`,
}

test('a task Run loads the plugin that its repository enables, runs its skill, and its event names the plugin that failed', async ({ page, baseURL }) => {
  test.setTimeout(300_000)
  const errors = watchErrors(page)
  await signIn(page, admin(), new URL(baseURL!).origin)
  const dispatcher = ['--dispatcher', flow.stack().dispatcher_url]
  const cli = (args: string[], input = '') => {
    const r = solidtrace(admin(), [...args, ...dispatcher], input)
    expect(r.code, `solidtrace ${args.join(' ')}\n${r.out}${r.err}`).toBe(0)
    return r
  }
  cli(['connections', 'set', 'forge', '--kind', 'bitbucket'], flow.stack().forge_token)
  cli(['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/${PROJECT}`, '--connection', 'forge'])
  await control('POST', '/push', { repo: `example/${PROJECT}`, message: 'Enable the hello plugin', files: repository })

  const line = (o: unknown) => JSON.stringify(o)
  await control('POST', '/agent', { lines: [
    line({ fake: 'await_message' }),
    line({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash', 'Skill'] }),
    line({ fake: 'skill', name: 'hello:greet' }),
    line({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'done', '--summary', 'Greeted'] }),
    line({ type: 'result', subtype: 'success', is_error: false, num_turns: 1, result: 'Done.', stop_reason: 'end_turn',
      session_id: '', uuid: '', total_cost_usd: 0 }),
    line({ fake: 'await_message' }),
  ] })
  const started = cli(['start', '--project', PROJECT, `Greet ${flow.run}`])
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  await expect.poll(() => solidtrace(admin(), ['runs', 'get', ...dispatcher, runId]).out,
    { message: `Run ${runId} ends\n${flow.log()}`, timeout: 120_000, intervals: [1_000] }).toMatch(/^State:\s+(done|failed)$/m)
  const execution = (await control('GET', '/executions') as { executions: string[] }).executions.at(-1)
  const output = await (await fetch(`${flow.stack().control_url}/executions/${execution}/output`)).text()
  writeFileSync(test.info().outputPath('wrapper.log'), output)
  expect(solidtrace(admin(), ['runs', 'get', ...dispatcher, runId]).out, output).toMatch(/^State:\s+done$/m)
  expect(output).toContain('wrapper: the harness loads the repository\'s plugins [hello@team-mkt]')

  const event = page.locator('[data-section="events"] [data-event="plugins"]')
  await expect(async () => {
    await page.goto(`/${ORG}/runs/${runId}`)
    await expect(event).toHaveCount(1, { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(event).toContainText('loaded hello@team-mkt; failed missing@nowhere: the marketplace nowhere is not in extraKnownMarketplaces')
  await event.screenshot({ path: test.info().outputPath('run-page-plugins-event.png') })

  const session = (await flow.childTokens()).at(-1)!.agent_session_ids[0]
  await expect(async () => {
    await page.goto(`/${ORG}/agent_sessions/${session}`)
    await expect(page.getByText(`Say ${WORD}.`).first()).toBeVisible({ timeout: 2_000 })
  }).toPass({ timeout: 90_000, intervals: [2_000] })
  await page.screenshot({ path: test.info().outputPath('agent-session-skill.png') })
  expect(errors).toEqual([])
})
