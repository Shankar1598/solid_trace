import { test, expect, type Page } from '@playwright/test'
import { execFileSync } from 'node:child_process'
import { resolve } from 'node:path'
import { ADMIN, ORG } from '../support/data'
import { INGEST_URL } from '../support/rails'
import { watchErrors } from '../support/screens'

test.use({ permissions: ['clipboard-read', 'clipboard-write'] })

const rails = (code: string) =>
  execFileSync('mise', ['exec', '--', 'bin/rails', 'runner', code], {
    cwd: resolve(__dirname, '../..'), stdio: 'pipe', timeout: 120_000,
  })

test.beforeAll(() => {
  rails(`org = Organization.find_by!(slug: ${JSON.stringify(ORG)}); ` +
    `org.agent_project || AgentSessionsSettings.turn_on(organization: org, ` +
    `user: User.find_by!(email: ${JSON.stringify(ADMIN.email)}), entries: ["flows.example/flowteam/*"], confirmed: true)`)
})

const clipboard = (page: Page) => page.evaluate(() => navigator.clipboard.readText())

test('an engineer copies the one setup command, the install prompt and the page link', async ({ page, baseURL }) => {
  const errors = watchErrors(page)
  const origin = new URL(baseURL!).origin
  await page.goto(`/${ORG}/settings/agent_sessions/setup`)

  const command = page.getByRole('region', { name: 'Run one command' })
  const prompt = page.getByRole('region', { name: 'If the command fails, ask Claude Code' })
  await expect(command).toBeVisible()
  await expect(command.getByText('Recommended')).toBeVisible()
  await expect(prompt).toBeVisible()

  await page.evaluate(() => navigator.clipboard.writeText(''))
  await command.getByRole('button', { name: 'Copy command' }).click()
  await expect(page.getByText('Setup command copied')).toBeVisible()
  const setup = await clipboard(page)
  expect(setup).toMatch(/^curl -fsSL https:\/\/raw\.githubusercontent\.com\/Shankar1598\/solid_trace\/[^/]+\/cli\/setup-claude-code\.sh \| /)
  expect(setup).toContain(` SOLIDTRACE_CONSOLE_URL=${origin} SOLIDTRACE_INGEST_URL=${INGEST_URL} sh`)
  await expect(command.locator('pre')).toHaveText(setup)

  await prompt.getByRole('button', { name: 'Copy prompt' }).click()
  await expect(page.getByText('Install prompt copied')).toBeVisible()
  const text = await clipboard(page)
  expect(text).toMatch(/https:\/\/raw\.githubusercontent\.com\/Shankar1598\/solid_trace\/[^/]+\/cli\/plugin\/INSTALL\.md/)
  expect(text).toContain(`Console URL ${origin}, Ingest URL ${INGEST_URL} `)
  await expect(prompt.getByText(text)).toBeVisible()

  await page.getByRole('button', { name: 'Copy link' }).click()
  expect(await clipboard(page)).toBe(`${origin}/${ORG}/settings/agent_sessions/setup`)

  const login = page.getByText(`solidtrace login --ingest-url ${INGEST_URL} ${origin}`, { exact: true })
  await expect(login).toBeHidden()
  await page.getByText('Install step by step', { exact: true }).click()
  await expect(login).toBeVisible()
  expect(errors).toEqual([])
})
