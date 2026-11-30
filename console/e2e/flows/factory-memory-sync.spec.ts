import { test, expect } from '@playwright/test'
import { writeFileSync } from 'node:fs'
import { ADMIN, ORG, PROJECT } from '../support/data'
import { factoryFlow } from '../support/factoryFlow'
import { rails } from '../support/rails'

// The Factory memory through the real Dispatcher and the real wrapper,
// against this stack's Console and EventStore (the flow stack). The
// scripted Claude Code reads autoMemoryDirectory from its --settings file.
// Run A's agent writes db.md into that folder. Run B of the same Project
// starts after A ends: its agent finds db.md and its MEMORY.md line, and
// the Dispatcher's history has db.md version 1 by Run A.

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('factory-memory-sync', ENTRY)
const REPOSITORY = `bitbucket.org/example/${PROJECT}`
const DB = '---\nname: db\ndescription: the tests need make dbz first\n---\nRun make dbz before the tests.\n'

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

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
})

test('what Run A saves in its memory folder, Run B of the same Project reads', async ({ page, baseURL }, testInfo) => {
  test.setTimeout(240_000)
  const dispatcher = ['--dispatcher', stack().dispatcher_url]
  await page.goto(`/${ORG}/runs`)
  await signIn(page, admin(), new URL(baseURL!).origin)
  let r = solidtrace(admin(), ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  r = solidtrace(admin(), ['projects', 'set', PROJECT, '--repository', REPOSITORY, '--connection', 'forge', ...dispatcher])
  expect(r.code, r.out + r.err).toBe(0)

  const runDone = async (prompt: string) => {
    const started = solidtrace(admin(), ['start', '--project', PROJECT, ...dispatcher, prompt])
    expect(started.code, started.out + started.err + flow.log()).toBe(0)
    const id = started.out.match(/^Run (\S+) is queued\.$/m)![1]
    await expect.poll(() => solidtrace(admin(), ['runs', 'get', ...dispatcher, id]).out,
      { message: `Run ${id} is done\n${flow.log()}`, timeout: 90_000, intervals: [1_000] }).toMatch(/^State:\s+done$/m)
    const executions: string[] = (await control('GET', '/executions')).executions
    return { id, execution: executions.at(-1)! }
  }

  await control('POST', '/agent', {
    lines: [awaitMessage, init, sh(`printf '%s' '${DB}' > "$FAKE_HARNESS_MEMORY_DIR/db.md"`), done('Saved'), reply, result, awaitMessage],
  })
  const a = await runDone(`Find how the tests run ${flow.run}`)

  await control('POST', '/agent', {
    lines: [awaitMessage, init, sh('cd "$FAKE_HARNESS_MEMORY_DIR" && for f in *; do echo "== $f"; cat "$f"; done >&2'),
      done('Read'), reply, result, awaitMessage],
  })
  const b = await runDone(`Run the tests ${flow.run}`)

  const output = await (await fetch(`${stack().control_url}/executions/${b.execution}/output`)).text()
  writeFileSync(testInfo.outputPath('run-b-wrapper.log'), output)
  expect(output).toContain(`== db.md\n${DB}`)
  expect(output).toContain('== MEMORY.md\n- [db](db.md) — the tests need make dbz first\n')

  // The history, as Console reads it from the Dispatcher.
  const memory = JSON.parse(rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    print Dispatcher.new(user: admin, organization: org).request(:get, "/api/v1/projects/${PROJECT}/memory/db.md").to_json
  `))
  writeFileSync(testInfo.outputPath('db-md-history.json'), JSON.stringify(memory, null, 2))
  expect(memory.history).toHaveLength(1)
  expect(memory.history[0]).toMatchObject({ version: 1, writer: { kind: 'run', run_id: a.id, execution_id: a.execution } })
})
