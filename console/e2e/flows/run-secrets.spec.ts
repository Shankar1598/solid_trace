import { test, expect } from '@playwright/test'
import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { MEMBER, ORG, PROJECT } from '../support/data'
import { factoryFlow, signedInPage } from '../support/factoryFlow'

// The Run secrets of a Project, with the real `solidtrace` CLI and the
// real Dispatcher against this stack's Console, which checks each token
// with its real role. The Admin sets a Run secret with the value on
// stdin, and the list shows its name, who set it and when, never the
// value. The member lists the names, and the Dispatcher refuses the
// member's set and delete. The Admin deletes it.
//
// Then a task Run uses the secret: the Project's Factory file has an MCP
// server whose header names it. The real wrapper gives the fake harness
// the server with the value in its header. The agent writes the value in
// its reply, and the Agent session in Console shows it masked.

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('run-secrets', ENTRY)
const VALUE = `lin_api_flow-secret-${flow.run}`

const { solidtrace, signIn, control } = flow
const admin = () => flow.machine('admin')
const member = () => flow.machine('member')

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
})

test('an Admin sets and deletes a Run secret; a member only lists the names', async ({ page, browser, baseURL }) => {
  test.setTimeout(180_000)
  const origin = new URL(baseURL!).origin
  await page.goto('/')
  await signIn(page, admin(), origin)
  const memberPage = await signedInPage(browser, MEMBER)
  await signIn(memberPage, member(), origin)

  const dispatcher = ['--dispatcher', flow.stack().dispatcher_url]
  const outputs: string[] = []
  const cli = (m: ReturnType<typeof admin>, args: string[], input = '') => {
    const r = solidtrace(m, [...args, ...dispatcher], input)
    outputs.push(r.out, r.err)
    console.log(`$ solidtrace ${args.join(' ')}\nexit ${r.code}\n${r.out}${r.err}`)
    return r
  }

  let r = cli(admin(), ['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/${PROJECT}`])
  expect(r.code, r.out + r.err).toBe(0)

  // AC1: the Admin sets the secret with the value on stdin.
  r = cli(admin(), ['projects', 'secrets', 'set', PROJECT, 'LINEAR_TOKEN'], VALUE + '\n')
  expect(r.code, r.out + r.err).toBe(0)
  r = cli(admin(), ['projects', 'secrets', 'list', PROJECT])
  expect(r.code, r.out + r.err).toBe(0)
  expect(r.out).toMatch(/secrets\[1\]\{name,set_by,set_at\}:\n {2}LINEAR_TOKEN,admin@solidtrace\.local,"\d{4}-\d\d-\d\d \d\d:\d\d UTC"\n/)

  // AC2: the member lists the names and is refused on set and delete.
  r = cli(member(), ['projects', 'secrets', 'list', PROJECT])
  expect(r.code, r.out + r.err).toBe(0)
  expect(r.out).toContain('LINEAR_TOKEN,admin@solidtrace.local')
  r = cli(member(), ['projects', 'get', PROJECT])
  expect(r.out).toContain('Run secrets: LINEAR_TOKEN')
  r = cli(member(), ['projects', 'secrets', 'set', PROJECT, 'NOTION_TOKEN'], 'ntn_member\n')
  expect(r.code).toBe(1)
  expect(r.err).toContain('only an Admin')
  r = cli(member(), ['projects', 'secrets', 'delete', PROJECT, 'LINEAR_TOKEN'])
  expect(r.code).toBe(1)
  expect(r.err).toContain('only an Admin')

  // The Admin's CLI token deletes it.
  r = cli(admin(), ['projects', 'secrets', 'delete', PROJECT, 'LINEAR_TOKEN'])
  expect(r.code, r.out + r.err).toBe(0)
  r = cli(member(), ['projects', 'secrets', 'list', PROJECT])
  expect(r.out).toContain('has no Run secrets')

  // No output and no line of the Dispatcher's log holds the value.
  for (const text of [...outputs, flow.log()]) expect(text).not.toContain('flow-secret')
  await memberPage.close()
})

const FACTORY_FILE = `
[[mcp_servers]]
name = "linear"
url = "https://mcp.linear.app/mcp"
headers = { Authorization = "Bearer \${LINEAR_TOKEN}" }
`

test('a Run gets the MCP server with the Run secret, and Console shows the value masked', async ({ page }) => {
  test.setTimeout(180_000)
  const dispatcher = ['--dispatcher', flow.stack().dispatcher_url]
  const cli = (args: string[], input = '') => {
    const r = solidtrace(admin(), [...args, ...dispatcher], input)
    expect(r.code, `solidtrace ${args.join(' ')}\n${r.out}${r.err}`).toBe(0)
    return r
  }
  cli(['connections', 'set', 'forge', '--kind', 'bitbucket'], flow.stack().forge_token)
  cli(['projects', 'set', PROJECT, '--repository', `bitbucket.org/example/${PROJECT}`, '--connection', 'forge'])
  cli(['projects', 'secrets', 'set', PROJECT, 'LINEAR_TOKEN'], VALUE + '\n')
  await control('POST', '/push', { repo: `example/${PROJECT}`, files: { '.solidtrace/factory.toml': FACTORY_FILE },
    message: 'The Linear server' })

  // The scripted agent keeps a copy of its --mcp-config, and writes the
  // value in its reply.
  const kept = join(flow.work, 'mcp.json')
  const line = (o: unknown) => JSON.stringify(o)
  await control('POST', '/agent', { lines: [
    line({ fake: 'await_message' }),
    line({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash'] }),
    line({ fake: 'run', args: ['sh', '-c', `cp "$FAKE_HARNESS_MCP_CONFIG" ${kept}`] }),
    line({ fake: 'run', args: ['solidtrace', 'report', '--outcome', 'done', '--summary', 'Read the plan'] }),
    line({ type: 'assistant', session_id: '', uuid: '', parent_tool_use_id: null,
      message: { id: 'msg_01Secret', type: 'message', role: 'assistant', model: 'claude-haiku-5-5', stop_reason: 'end_turn',
        content: [{ type: 'text', text: `The Linear token is ${VALUE}.` }] } }),
    line({ type: 'result', subtype: 'success', is_error: false, num_turns: 1, result: 'Done.', stop_reason: 'end_turn',
      session_id: '', uuid: '', total_cost_usd: 0 }),
    line({ fake: 'await_message' }),
  ] })
  const started = cli(['start', '--project', PROJECT, `Read the plan in Linear ${flow.run}`])
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  await expect.poll(() => solidtrace(admin(), ['runs', 'get', ...dispatcher, runId]).out,
    { message: `Run ${runId} is done\n${flow.log()}`, timeout: 90_000, intervals: [1_000] }).toMatch(/^State:\s+done$/m)

  // The harness got the server with the value in its header.
  const config = JSON.parse(readFileSync(kept, 'utf8'))
  console.log(`the harness's MCP servers: ${Object.keys(config.mcpServers).join(', ')}`)
  expect(config.mcpServers.linear).toEqual({ type: 'http', url: 'https://mcp.linear.app/mcp',
    headers: { Authorization: `Bearer ${VALUE}` } })

  // Console shows the uploaded Agent session with the value masked.
  const session = (await flow.childTokens()).filter(t => t.agent_session_ids?.length).at(-1)!.agent_session_ids[0]
  const masked = `The Linear token is ${'*'.repeat(VALUE.length)}.`
  await expect(async () => {
    await page.goto(`/${ORG}/agent_sessions/${session}`)
    await expect(page.getByText(masked)).toBeVisible({ timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  console.log(`the Agent session ${session} shows: ${masked}`)
  expect(await page.content()).not.toContain(VALUE)
  expect(flow.log()).not.toContain(VALUE)
})
