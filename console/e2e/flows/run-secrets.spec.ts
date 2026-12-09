import { test, expect } from '@playwright/test'
import { MEMBER, PROJECT } from '../support/data'
import { factoryFlow, signedInPage } from '../support/factoryFlow'

// The Run secrets of a Project, with the real `solidtrace` CLI and the
// real Dispatcher against this stack's Console, which checks each token
// with its real role. The Admin sets a Run secret with the value on
// stdin, and the list shows its name, who set it and when, never the
// value. The member lists the names, and the Dispatcher refuses the
// member's set and delete. The Admin deletes it.

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('run-secrets', ENTRY)
const VALUE = `lin_api_flow-secret-${flow.run}`

const { solidtrace, signIn } = flow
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
