import { expect, test, type Page } from '@playwright/test'
import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { ADMIN } from '../support/data'
import { rails } from '../support/rails'
import { watchErrors } from '../support/screens'

// The Factory settings of one Project of a Dispatcher, which keeps what a save sends.
const SLUG = `pr-gate-${Date.now().toString(36)}`
let settings: Record<string, unknown> = {
  project: 'shop', repository: 'bitbucket.org/example/shop', folder: '', base_branch: 'develop',
  connection: '', task_list: false, pr_gate: 'record', orphaned: false, routes: [],
}
const saves: Record<string, unknown>[] = []
let dispatcher: Server

test.beforeAll(async () => {
  dispatcher = createServer(async (request, response) => {
    let text = ''
    for await (const chunk of request) text += chunk
    const path = new URL(request.url ?? '/', 'http://dispatcher').pathname
    const answers: Record<string, () => unknown> = {
      'GET /api/v1/projects': () => ({ projects: [settings] }),
      'GET /api/v1/schedules': () => ({ schedules: [] }),
      'GET /api/v1/connections': () => ({ connections: [] }),
      'PUT /api/v1/projects/shop/settings': () => {
        const save = JSON.parse(text) as Record<string, unknown>
        saves.push(save)
        settings = { ...settings, ...save }
        return settings
      },
    }
    const body = answers[`${request.method} ${path}`]?.()
    response.writeHead(body ? 200 : 404, { 'Content-Type': 'application/json' })
    response.end(JSON.stringify(body ?? { error: `no such path: ${request.method} ${path}` }))
  })
  await new Promise<void>(done => dispatcher.listen(0, '127.0.0.1', done))
  const url = `http://127.0.0.1:${(dispatcher.address() as AddressInfo).port}`
  rails(`
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    org = Organization.create!(name: ${JSON.stringify(SLUG)}, slug: ${JSON.stringify(SLUG)}, dispatcher_url: ${JSON.stringify(url)})
    org.add_admin(admin)
    org.projects.create!(name: "Shop", slug: "shop")
  `)
})

test.afterAll(async () => {
  rails(`Organization.where(slug: ${JSON.stringify(SLUG)}).each do |org|
    OrganizationUser.where(organization: org).delete_all
    org.destroy!
  end`)
  // With bun, closeAllConnections before close hangs the run after a failed test.
  const closed = new Promise(done => dispatcher.close(done))
  dispatcher.closeAllConnections()
  await closed
})

const prGate = (page: Page) => page.getByRole('combobox', { name: 'PR gate' })

test('an Admin selects Enforce, and the save sends it to the Dispatcher', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto(`/${SLUG}/projects/shop`)
  await expect(prGate(page)).toHaveText('Record')

  await prGate(page).click()
  await page.getByRole('option', { name: 'Enforce' }).click()
  await expect(prGate(page)).toHaveText('Enforce')
  await page.locator('[data-section="factory"]').getByRole('button', { name: 'Save' }).click()

  await expect(page.getByText('Factory settings saved')).toBeVisible()
  expect(saves.map(save => save.pr_gate)).toEqual(['enforce'])
  await page.reload()
  await expect(prGate(page)).toHaveText('Enforce')
  await page.locator('[data-section="factory"]').screenshot({ path: test.info().outputPath('pr-gate.png'), animations: 'disabled' })
  expect(errors).toEqual([])
})
