import { test, expect, type Browser, type Page } from '@playwright/test'
import { existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { MEMBER, ORG, PROJECT } from '../support/data'
import { factoryFlow, signedInPage } from '../support/factoryFlow'
import { watchErrors } from '../support/screens'

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('run-artifacts', ENTRY)
const REPOSITORY = `bitbucket.org/example/${PROJECT}`
const CAPTION = `The cart ${flow.run}`
const NEW_CAPTION = `The cart after the fix ${flow.run}`
const FIRST = { width: 320, height: 180 }
const SECOND = { width: 400, height: 240 }

const { solidtrace, signIn, control } = flow
const admin = () => flow.machine('admin')
const member = () => flow.machine('member')

const line = (o: unknown) => JSON.stringify(o)
const awaitMessage = line({ fake: 'await_message' })
const init = line({ type: 'system', subtype: 'init', session_id: '', uuid: '', cwd: '', permissionMode: '', model: 'claude-haiku-5-5', tools: ['Bash'] })

const file = (name: string) => join(flow.work, name)
const runToFile = (name: string, command: string) =>
  line({ fake: 'run', args: ['sh', '-c', `cd '${flow.work}' && { ${command}; echo "exit $?"; } > ${name}.txt 2>&1`] })

test.describe.configure({ mode: 'serial' })

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  await flow.stop()
})

async function printed(name: string): Promise<string> {
  const read = () => (existsSync(file(`${name}.txt`)) ? readFileSync(file(`${name}.txt`), 'utf8') : '')
  await expect.poll(read, { message: `the agent runs the command of ${name}\n${flow.log()}`, timeout: 90_000 }).toMatch(/^exit \d+\n$/m)
  return read()
}

async function drawing(browser: Browser, size: { width: number; height: number }, text: string): Promise<Buffer> {
  const page = await browser.newPage({ viewport: size })
  await page.setContent(`<body style="margin:0;height:100vh;display:grid;place-items:center;background:#123;color:#fff;font:32px monospace">${text}</body>`)
  const png = await page.screenshot()
  await page.close()
  return png
}

async function expectImage(page: Page, link: string, caption: string, width: number) {
  await page.goto(link)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Screenshot: ${caption}`)
  const image = page.locator('img[data-artifact="image"]')
  await expect.poll(() => image.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth)).toBe(width)
}

const shot = (page: Page, name: string) => page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled' })

test('the agent of a Run adds an image, changes it and deletes it, and Console shows each step at the printed link', async ({ page, browser, baseURL }) => {
  test.setTimeout(300_000)
  const errors = watchErrors(page)
  const memberPage = await signedInPage(browser, MEMBER)
  const memberErrors = watchErrors(memberPage)
  const origin = new URL(baseURL!).origin
  const dispatcher = ['--dispatcher', flow.stack().dispatcher_url]
  await page.goto('/')
  await signIn(page, admin(), origin)
  await memberPage.goto('/')
  await signIn(memberPage, member(), origin)
  let r = solidtrace(admin(), ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], flow.stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  r = solidtrace(admin(), ['projects', 'set', PROJECT, '--repository', REPOSITORY, '--connection', 'forge', ...dispatcher])
  expect(r.code, r.out + r.err).toBe(0)

  writeFileSync(file('cart.png'), await drawing(browser, FIRST, 'Total 40'))
  writeFileSync(file('fixed.png'), await drawing(browser, SECOND, 'Total 36'))
  const link = `"$(sed -n 's/ image.*//p' added.txt)"`
  await control('POST', '/agent', {
    lines: [
      awaitMessage, init,
      runToFile('no-socket', 'env -u SOLIDTRACE_AGENT_SOCKET solidtrace artifact add cart.png'),
      runToFile('added', `solidtrace artifact add cart.png --caption '${CAPTION}'`),
      awaitMessage,
      runToFile('updated', `solidtrace artifact update ${link} fixed.png --caption '${NEW_CAPTION}'`),
      awaitMessage,
      runToFile('deleted', `solidtrace artifact delete ${link}`),
      awaitMessage,
    ],
  })
  const started = solidtrace(member(), ['start', '--project', PROJECT, ...dispatcher, `Prove the cart ${flow.run}`])
  expect(started.code, started.out + started.err + flow.log()).toBe(0)
  const runId = started.out.match(/^Run (\S+) is queued\.$/m)![1]
  const next = (text: string) => {
    const sent = solidtrace(member(), ['message', ...dispatcher, runId, text])
    expect(sent.code, sent.out + sent.err + flow.log()).toBe(0)
  }

  expect(await printed('no-socket'), 'the agent has no sign-in').toMatch(/not signed in[^]*^exit 1\n$/m)
  const added = await printed('added')
  expect(added).toMatch(/^\S+ image\/png \d+ K?B\nexit 0\n$/)
  const url = added.split(' ')[0]
  expect(url).toMatch(new RegExp(`^${origin}/${ORG}/artifacts/[0-9a-f-]{36}$`))
  await expectImage(memberPage, url, CAPTION, FIRST.width)
  await memberPage.getByRole('button', { name: 'Details' }).click()
  const facts = memberPage.locator('[data-section="artifact-facts"]')
  const session = (await flow.childTokens()).find(t => t.agent_session_ids?.length)!.agent_session_ids[0]
  await expect(facts).toContainText(session)
  await expect(facts.locator('dt:text-is("Uploaded by") + dd'), 'the uploader is the Admin who made the token of the Dispatcher, not the MEMBER who started the Run').toHaveText('Admin User')
  await shot(memberPage, 'artifact-added')

  next('Show the cart after the fix')
  const updated = await printed('updated')
  expect(updated).toMatch(/^\S+ image\/png \d+ K?B\nexit 0\n$/)
  expect(updated.split(' ')[0], 'the link stays the same').toBe(url)
  await expectImage(memberPage, url, NEW_CAPTION, SECOND.width)
  await shot(memberPage, 'artifact-updated')

  next('Delete the image')
  expect(await printed('deleted')).toBe(`${url} deleted\nexit 0\n`)
  await memberPage.goto(url)
  await expect(memberPage.locator('[data-notice="artifact-deleted"]')).toContainText('This Artifact was deleted on')
  await expect(memberPage.locator('img[data-artifact="image"]')).toHaveCount(0)
  await shot(memberPage, 'artifact-deleted')

  r = solidtrace(member(), ['stop', ...dispatcher, runId])
  expect(r.code, r.out + r.err).toBe(0)
  const interventions = memberPage.locator('[data-section="interventions"]')
  const byMember = `by ${MEMBER.email}`
  await expect(async () => {
    await memberPage.goto(`/${ORG}/runs/${runId}`)
    await expect(interventions.locator('[data-event="stop"]')).toContainText(byMember, { timeout: 1_000 })
  }).toPass({ timeout: 60_000, intervals: [1_000, 2_000] })
  await expect(interventions.locator('[data-event="message_accepted"]')).toContainText([byMember, byMember])
  await memberPage.context().close()
  expect(errors).toEqual([])
  expect(memberErrors).toEqual([])
})
