import { test, expect, type Page } from '@playwright/test'
import { shortSession, type FixtureSession } from '../support/agentTranscripts'
import { ADMIN, MEMBER, ORG } from '../support/data'
import { INGEST_URL, rails } from '../support/rails'
import { failedLoad, watchErrors } from '../support/screens'
import { newContext } from '../support/video'

const RUN = Date.now().toString(36)
const ENTRY = 'flows.example/flowteam/*'
const REPOSITORY = `flows.example/flowteam/by-session-${RUN}`
const TOKEN_NAME = `e2e evidence by session ${RUN}`

const REPORT = `# Flow report ${RUN}

- **3** flows passed
- No error

| Flow | Result |
| --- | --- |
| list | passed |

<b data-raw>raw HTML</b>
`

const usage = { input: 10, output: 20, cacheRead: 0, cacheWrite: 0 }
const older = shortSession('/work/shop', 'Prove the cart page', usage)
const newer = shortSession('/work/shop', 'Prove the flow report', usage)
let token = ''

test.beforeAll(() => {
  token = rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    project = org.agent_project
    result = if project
      AgentSessionsSettings.save(project: project, user: admin, entries: project.captured_repositories | [${JSON.stringify(ENTRY)}], confirmed: true)
    else
      AgentSessionsSettings.turn_on(organization: org, user: admin, entries: [${JSON.stringify(ENTRY)}], confirmed: true)
    end
    raise result.errors.inspect unless result.done?
    print ApiToken.issue!(user: admin, name: ${JSON.stringify(TOKEN_NAME)}, scopes: ["sessions:write"], organization_id: org.id).last
  `)
})

test.afterAll(() => {
  rails(`ApiToken.where(name: ${JSON.stringify(TOKEN_NAME)}).delete_all`)
})

async function ingest(session: FixtureSession, path: string, query: Record<string, string>, body: Buffer) {
  const answer = await fetch(`${INGEST_URL}/api/agent/v1/agent-sessions/${session.id}/${path}?${new URLSearchParams(query)}`, {
    method: 'POST', headers: { Authorization: `Bearer ${token}` }, body: new Uint8Array(body),
  })
  const text = await answer.text()
  expect(answer.status, text).toBeLessThan(300)
  return JSON.parse(text)
}

async function upload(session: FixtureSession, caption: string, body: Buffer) {
  const [transcript, lines] = Object.entries(session.files)[0]
  await ingest(session, 'files', { path: transcript, version: '1', offset: '0', harness: 'claude-code', repository: REPOSITORY }, Buffer.from(lines))
  return ingest(session, 'evidence', { caption }, body)
}

const shot = (page: Page, name: string) => page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled' })

test('the Evidence files page shows one block for each Agent session, and a Markdown file as Markdown', async ({ browser }) => {
  test.setTimeout(120_000)
  const maker = await browser.newContext({ viewport: { width: 320, height: 200 } })
  const canvas = await maker.newPage()
  await canvas.setContent('<body style="margin:0;background:#235;height:100vh"></body>')
  const png = await canvas.screenshot()
  await maker.close()

  const cart = await upload(older, 'Cart page', png)
  const report = await upload(newer, 'Flow report', Buffer.from(REPORT))
  const list = await upload(newer, 'List after the change', png)
  expect([cart.content_type, report.content_type, list.content_type]).toEqual(['image/png', 'text/markdown', 'image/png'])

  const member = await newContext(browser, { storageState: { cookies: [], origins: [] } })
  const page = await member.newPage()
  const errors = watchErrors(page, [failedLoad(500)])
  await page.goto('/login')
  await page.fill('input[type=email]', MEMBER.email)
  await page.fill('input[type=password]', MEMBER.password)
  await page.click('button[type=submit]')
  await expect(page).not.toHaveURL(/\/login/)

  const blockOf = (session: FixtureSession) => page.locator(`[data-session="${session.id}"]`)
  // EventStore parses the transcripts after the upload, so the facts of a session can come later.
  await expect(async () => {
    await page.goto(`/${ORG}/evidence`)
    await expect(blockOf(newer).locator('[data-session-facts]')).toContainText(REPOSITORY, { timeout: 1_000 })
    await expect(blockOf(older).locator('[data-session-facts]')).toContainText(REPOSITORY, { timeout: 1_000 })
  }).toPass({ timeout: 30_000 })

  const order = await page.locator('[data-session]').evaluateAll(blocks => blocks.map(b => b.getAttribute('data-session')))
  expect(order.indexOf(newer.id)).toBeGreaterThanOrEqual(0)
  expect(order.indexOf(newer.id)).toBeLessThan(order.indexOf(older.id))
  const newerTiles = blockOf(newer).locator('[data-evidence-file]')
  expect(await newerTiles.evaluateAll(tiles => tiles.map(t => t.getAttribute('data-evidence-file')))).toEqual([report.id, list.id])
  await expect(blockOf(newer).locator('[data-session-facts]')).toContainText('2 files')
  await expect(blockOf(older).locator('[data-session-facts]')).toContainText('1 file')
  await expect(blockOf(newer).locator(`[data-evidence-file="${report.id}"] [data-mark="text"]`)).toBeVisible()
  await expect(blockOf(newer).getByRole('link', { name: 'Text: Flow report' })).toBeVisible()
  await shot(page, 'evidence-by-session-desktop')

  await blockOf(newer).getByRole('link', { name: 'Text: Flow report' }).click()
  const dialog = page.getByRole('dialog', { name: 'Text: Flow report' })
  await expect(dialog).toBeVisible()
  const text = dialog.locator('[data-evidence="text"]')
  await expect(text.getByRole('heading', { level: 1 })).toHaveText(`Flow report ${RUN}`)
  await expect(text.locator('strong')).toHaveText('3')
  await expect(text.getByRole('cell', { name: 'passed' })).toBeVisible()
  await expect(text.locator('[data-raw]')).toHaveCount(0)
  const width = await text.evaluate(el => {
    const probe = document.createElement('div')
    probe.style.width = '72ch'
    el.appendChild(probe)
    const limit = probe.getBoundingClientRect().width
    probe.remove()
    return { panel: el.getBoundingClientRect().width, limit }
  })
  expect(width.panel).toBeLessThanOrEqual(width.limit + 1)
  await expect(dialog.locator('[data-position]')).toHaveText('1 of 2')
  await shot(page, 'evidence-markdown-popup')
  // In the focused text panel, the arrows scroll the text and do not move to another file.
  await text.focus()
  await page.keyboard.press('ArrowRight')
  await expect(dialog.locator('[data-position]')).toHaveText('1 of 2')

  // The popup keeps its height and its buttons in place when Next moves from the text to a small image.
  // The popup zooms in when it opens, so it is measured after its animations end.
  const place = async (popup: typeof dialog) => {
    await popup.evaluate(el => Promise.all(el.getAnimations({ subtree: true }).map(a => a.finished.catch(() => undefined))))
    return {
      box: await popup.boundingBox(),
      next: (await popup.getByRole('button', { name: 'Next Evidence file' }).boundingBox())?.y,
    }
  }
  const onText = await place(dialog)
  // Previous and Next are in the centre of the popup, and More info is at its right edge, inside the padding.
  const footer = await dialog.evaluate(popup => {
    const style = getComputedStyle(popup)
    const PADDING = parseFloat(style.paddingRight) + parseFloat(style.borderRightWidth)
    const box = (el: Element | null) => el!.getBoundingClientRect()
    const popupBox = box(popup)
    const nav = box(popup.querySelector('[data-evidence-nav]'))
    const info = box(popup.querySelector('[data-open-page]'))
    return {
      centred: Math.abs((nav.left + nav.right) / 2 - (popupBox.left + popupBox.right) / 2) <= 1,
      infoAtRight: Math.abs(popupBox.right - PADDING - info.right) <= 1,
    }
  })
  expect(footer).toEqual({ centred: true, infoAtRight: true })
  await expect(dialog.locator('[data-open-page]')).toHaveText('More info')
  await dialog.getByRole('button', { name: 'Next Evidence file' }).click()
  const last = page.getByRole('dialog', { name: 'Screenshot: List after the change' })
  await expect(last.locator('[data-position]')).toHaveText('2 of 2')
  await expect(last.locator('[data-evidence="image"]')).toBeVisible()
  expect(await place(last)).toEqual(onText)
  await expect(last.getByRole('button', { name: 'Next Evidence file' })).toBeDisabled()
  await page.keyboard.press('ArrowRight')
  await expect(last.locator('[data-position]')).toHaveText('2 of 2')
  await expect(page.getByRole('dialog', { name: 'Screenshot: Cart page' })).toHaveCount(0)
  await page.keyboard.press('Escape')

  // A text taller than the popup scrolls in its panel, above Previous and Next.
  const long = Array.from({ length: 200 }, (_, n) => `- line ${n}`).join('\n')
  await page.route(`**/${ORG}/evidence/${report.id}/file`, route => route.fulfill({ status: 200, contentType: 'text/markdown; charset=utf-8', body: long }))
  await blockOf(newer).getByRole('link', { name: 'Text: Flow report' }).click()
  const tall = dialog.locator('[data-evidence="text"]')
  await expect(tall).toContainText('line 199')
  const fit = await dialog.evaluate(popup => {
    const panel = popup.querySelector('[data-evidence="text"]')!
    const next = popup.querySelector('[aria-label="Next Evidence file"]')!
    return { scrolls: panel.scrollHeight > panel.clientHeight, aboveButtons: panel.getBoundingClientRect().bottom <= next.getBoundingClientRect().top, popupScrolls: popup.scrollHeight > popup.clientHeight }
  })
  expect(fit).toEqual({ scrolls: true, aboveButtons: true, popupScrolls: false })
  expect(await place(dialog)).toEqual(onText)
  await page.keyboard.press('Escape')
  await page.unroute(`**/${ORG}/evidence/${report.id}/file`)

  await page.goto(`/${ORG}/evidence/${report.id}`)
  await expect(page.locator('[data-evidence="text"]').getByRole('heading', { level: 1 })).toHaveText(`Flow report ${RUN}`)
  await shot(page, 'evidence-markdown-page')

  // When Console cannot give the text, the page says so and shows no Markdown.
  await page.route(`**/${ORG}/evidence/${report.id}/file`, route => route.fulfill({ status: 500, body: 'boom' }))
  await page.reload()
  await expect(page.locator('[data-evidence-text="error"]')).toHaveText('Console cannot read the text of this file. Try again shortly.')
  await expect(page.locator('[data-evidence="text"]')).toHaveCount(0)
  await page.unroute(`**/${ORG}/evidence/${report.id}/file`)

  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(`/${ORG}/evidence`)
  await expect(blockOf(newer)).toBeVisible()
  const phone = await page.evaluate(id => {
    const block = document.querySelector(`[data-session="${id}"]`)!
    const title = block.querySelector('[data-session-title]')!.getBoundingClientRect()
    const time = block.querySelector('[data-newest]')!.getBoundingClientRect()
    const tiles = [...block.querySelectorAll('[data-evidence-file]')].map(t => t.getBoundingClientRect().top)
    return { sideways: document.documentElement.scrollWidth - document.documentElement.clientWidth, timeBelowTitle: time.top >= title.bottom, tilesInOneRow: tiles[0] === tiles[1] }
  }, newer.id)
  expect(phone).toEqual({ sideways: 0, timeBelowTitle: true, tilesInOneRow: true })
  await shot(page, 'evidence-by-session-phone')
  expect(errors).toEqual([])
  await member.close()
})

test('a member pages to older Agent sessions and back to the newest', async ({ page }) => {
  // 21 old sessions, so the 20 of a page leave at least one for an older page. Each has one
  // Markdown file, whose tile fetches no bytes: EventStore has none for these rows.
  const KEY = `evidence/paging-${RUN}/`
  rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    rows = Array.new(21) do |n|
      { id: SecureRandom.uuid, organization_id: org.id, agent_session_id: SecureRandom.uuid, sha256: SecureRandom.hex(32),
        content_type: "text/markdown", byte_size: 84, storage_key: ${JSON.stringify(KEY)} + "#{n}.md", created_at: Time.utc(2001, 1, 1) + n.minutes }
    end
    EvidenceFile.insert_all!(rows)
  `)
  try {
    const errors = watchErrors(page)
    await page.goto(`/${ORG}/evidence`)
    await expect(page.locator('[data-session]')).toHaveCount(20)
    const first = await page.locator('[data-session]').evaluateAll(blocks => blocks.map(b => b.getAttribute('data-session')))
    await expect(page.locator('[data-notice="older-page"]')).toHaveCount(0)

    await page.locator('[data-action="older-sessions"]').click()
    await expect(page).toHaveURL(/[?&]before=/)
    await expect(page.locator('[data-notice="older-page"]')).toContainText('Agent sessions with their newest upload at or before')
    const second = await page.locator('[data-session]').evaluateAll(blocks => blocks.map(b => b.getAttribute('data-session')))
    expect(second.length).toBeGreaterThan(0)
    expect(second.filter(id => first.includes(id))).toEqual([])
    await shot(page, 'evidence-older-page')

    await page.locator('[data-notice="older-page"]').getByRole('link', { name: 'Newest sessions' }).click()
    await expect(page.locator('[data-notice="older-page"]')).toHaveCount(0)
    await expect(page.locator('[data-session]').first()).toHaveAttribute('data-session', first[0]!)

    // A cursor older than every upload: the page says so, and shows no first-run help.
    await page.goto(`/${ORG}/evidence?before=2000-01-01T00:00:00.000000Z_00000000-0000-4000-8000-000000000000`)
    await expect(page.locator('[data-notice="no-older-sessions"]')).toHaveText('No older Agent sessions.')
    await expect(page.locator('[data-notice="no-evidence-files"]')).toHaveCount(0)
    expect(errors).toEqual([])
  } finally {
    rails(`EvidenceFile.where("storage_key LIKE ?", ${JSON.stringify(KEY + '%')}).delete_all`)
  }
})
