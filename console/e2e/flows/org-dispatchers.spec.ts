import { test, expect, type Page } from '@playwright/test'
import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { ADMIN, ORG } from '../support/data'
import { rails } from '../support/rails'
import { watchErrors } from '../support/screens'

type StubDispatcher = { server: Server; url: string; calls: string[] }

function stubDispatcher(version: string, project: string, repository: string): Promise<StubDispatcher> {
  const calls: string[] = []
  const server = createServer((request, response) => {
    calls.push(`${request.method} ${request.url} ${request.headers.authorization ? 'token' : 'no token'}`)
    const path = (request.url ?? '').split('?')[0]
    const answers: Record<string, unknown> = {
      '/api/v1/status': { version, solidtrace: { url: 'http://console', token_active: true } },
      '/api/v1/projects': { projects: [{ project, repository, folder: '', base_branch: '', connection: 'forge', routes: [] }] },
      '/api/v1/schedules': { schedules: [] },
      '/api/v1/connections': { connections: [] },
    }
    const body = answers[path]
    response.writeHead(body ? 200 : 404, { 'Content-Type': 'application/json' })
    response.end(JSON.stringify(body ?? { error: `no such path: ${path}` }))
  })
  return new Promise(done => server.listen(0, '127.0.0.1', () => {
    done({ server, url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`, calls })
  }))
}

const run = Date.now().toString(36)
const orgs = [
  { slug: `dispatch-a-${run}`, version: 'v9.1.0-a', repository: 'bitbucket.org/example/alpha' },
  { slug: `dispatch-b-${run}`, version: 'v9.2.0-b', repository: 'bitbucket.org/example/beta' },
]
const stubs: StubDispatcher[] = []

test.beforeAll(async () => {
  for (const org of orgs) stubs.push(await stubDispatcher(org.version, 'shop', org.repository))
  rails(`
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    ${JSON.stringify(orgs.map(org => org.slug))}.each do |slug|
      org = Organization.create!(name: slug, slug: slug)
      org.add_admin(admin)
      org.projects.create!(name: "Shop", slug: "shop")
    end
  `)
})

test.afterAll(async () => {
  rails(`Organization.where(slug: ${JSON.stringify(orgs.map(org => org.slug))}).each do |org|
    OrganizationUser.where(organization: org).delete_all
    org.destroy!
  end`)
  await Promise.all(stubs.map(stub => new Promise(done => stub.server.close(done))))
})

const row = (page: Page, slug: string) => page.getByTestId(`dispatcher-row-${slug}`)

function setUrls(urls: (string | null)[]) {
  rails(`${JSON.stringify(orgs.map(org => org.slug))}.zip([${urls.map(url => url === null ? 'nil' : JSON.stringify(url)).join(', ')}]).each do |slug, url|
    Organization.find_by!(slug: slug).update!(dispatcher_url: url, dispatcher_webhook_url: nil)
  end`)
}

function savedUrls(): string[][] {
  return JSON.parse(rails(`print Organization.where(slug: ${JSON.stringify(orgs.map(org => org.slug))}).order(:slug)
    .pluck(:dispatcher_url, :dispatcher_webhook_url).to_json`).split('\n').pop() ?? '[]')
}

test('an Instance admin sets a Dispatcher URL for each of two Organizations, and each Factory section reads its own Dispatcher', async ({ page }) => {
  setUrls([null, null])
  const errors = watchErrors(page)
  await page.goto(`/${ORG}/settings/instance`)
  await expect(page.getByTestId('dispatchers')).toContainText('Factory Dispatchers')
  for (const [i, org] of orgs.entries()) {
    await expect(row(page, org.slug).getByTestId('dispatcher-status')).toHaveCount(0)
    await row(page, org.slug).getByLabel('Dispatcher URL').fill(stubs[i].url)
  }
  await page.getByRole('button', { name: 'Save Dispatcher URLs' }).click()
  await expect(page.getByText('Dispatcher URLs saved')).toBeVisible()

  await page.reload()
  for (const [i, org] of orgs.entries()) {
    await expect(row(page, org.slug).getByLabel('Dispatcher URL')).toHaveValue(stubs[i].url)
    await expect(row(page, org.slug).getByTestId('dispatcher-status'))
      .toHaveText(`The Dispatcher answers (${org.version}), and SolidTrace accepts its token.`)
  }
  for (const stub of stubs) expect(stub.calls.filter(call => call.startsWith('GET /api/v1/status'))).toContain('GET /api/v1/status no token')

  for (const org of orgs) {
    await page.goto(`/${org.slug}/projects/shop`)
    await expect(page.getByLabel('Repository')).toHaveValue(org.repository)
  }
  for (const stub of stubs) expect(stub.calls.filter(call => call.startsWith('GET /api/v1/projects'))).toEqual(['GET /api/v1/projects token'])
  expect(errors).toEqual([])
})

test('a URL that is not http(s) is an error on its own row, and saves nothing', async ({ page }) => {
  setUrls(stubs.map(stub => stub.url))
  await page.goto(`/${ORG}/settings/instance`)
  const first = row(page, orgs[0].slug)
  await first.getByLabel('Dispatcher URL').fill('ftp://10.0.0.5')
  await row(page, orgs[1].slug).getByLabel('Dispatcher URL').fill('http://10.0.0.6:7600')
  await page.getByRole('button', { name: 'Save Dispatcher URLs' }).click()
  await expect(first.getByText('must be http:// or https:// and a host')).toBeVisible()
  await expect(row(page, orgs[1].slug).getByText('must be http:// or https://')).toHaveCount(0)
  expect(savedUrls()).toEqual(stubs.map(stub => [stub.url, null]))
})

test('a Save sends only the rows that the admin changed, and keeps a URL that changed after the page loaded', async ({ page }) => {
  setUrls([null, null])
  await page.goto(`/${ORG}/settings/instance`)
  await expect(row(page, orgs[1].slug).getByLabel('Dispatcher URL')).toHaveValue('')
  setUrls([null, stubs[1].url])
  await row(page, orgs[0].slug).getByLabel('Dispatcher URL').fill(stubs[0].url)
  await page.getByRole('button', { name: 'Save Dispatcher URLs' }).click()
  await expect(page.getByText('Dispatcher URLs saved')).toBeVisible()
  expect(savedUrls()).toEqual(stubs.map(stub => [stub.url, null]))
  await expect(row(page, orgs[1].slug).getByLabel('Dispatcher URL')).toHaveValue(stubs[1].url)
})
