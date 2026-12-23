import { expect, test, type Page } from '@playwright/test'
import { ADMIN } from '../support/data'
import { FakeDispatcher } from '../support/fakeDispatcher'
import { rails } from '../support/rails'
import { watchErrors } from '../support/screens'

const SLUG = `machines-${Date.now().toString(36)}`
const ANA = 'env-ana-runtakenover0001'
const BEN = 'env-ben-runenvironment02'
const BUSY = 'agent-standard-1'
const IDLE = 'agent-standard-2'
const NEXT_READ = { timeout: 7_000 } // the wait of 5 s, and the time of the read

const fake = new FakeDispatcher()

test.beforeAll(async () => {
  await fake.start()
  rails(`
    admin = User.find_by!(email: ${JSON.stringify(ADMIN.email)})
    org = Organization.create!(name: ${JSON.stringify(SLUG)}, slug: ${JSON.stringify(SLUG)}, dispatcher_url: ${JSON.stringify(fake.url)})
    org.add_admin(admin)
    result = AgentSessionsSettings.turn_on(organization: org, user: admin, entries: ["flows.example/${SLUG}/*"], confirmed: true)
    raise result.errors.inspect unless result.done?
  `)
})

test.afterAll(async () => {
  rails(`Organization.where(slug: ${JSON.stringify(SLUG)}).each do |org|
    ApiToken.where(organization_id: org.id).destroy_all
    OrganizationUser.where(organization: org).delete_all
    org.destroy!
  end`)
  await fake.stop()
})

test.beforeEach(() => {
  const fresh = new FakeDispatcher()
  fake.machines = fresh.machines
  fake.runnerError = ''
  fake.noMachines = false
})

const path = `/${SLUG}/machines`
const section = (page: Page, name: string) => page.getByRole('region', { name })
const machine = (page: Page, vm: string) => page.locator(`tr[data-machine="${vm}"]`)

async function shot(page: Page, name: string) {
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), animations: 'disabled', fullPage: true })
}

async function groups(page: Page, name: string) {
  return section(page, name).locator('[data-group]').evaluateAll(bodies => bodies.map(body => [
    body.getAttribute('data-group'), ...[...body.querySelectorAll('[data-machine]')].map(row => row.getAttribute('data-machine')),
  ]))
}

test('Machines shows the VMs of each person and of the factory, with the state, the Run, the branch, the kind and the age', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto(`/${SLUG}/runs`)
  await page.getByRole('navigation').getByRole('link', { name: 'Machines' }).click()
  await expect(page).toHaveURL(new RegExp(`${path}$`))
  await expect(page.getByRole('heading', { name: 'Machines', level: 1 })).toBeVisible()

  expect(await groups(page, 'Dev environments')).toEqual([['Ana', ANA], ['Ben', BEN]])
  expect(await groups(page, 'Factory')).toEqual([['standard', BUSY, IDLE]])

  await expect(machine(page, ANA)).toContainText('In use')
  await expect(machine(page, ANA)).toContainText('dev-us-east1')
  await expect(machine(page, ANA)).toContainText('us-east1-b')
  await expect(machine(page, ANA).locator('[data-text="branch"]')).toHaveText('main')
  await expect(machine(page, ANA).locator('time')).toHaveText(/ ago$/)
  await expect(machine(page, BEN)).toContainText('Failed')
  await expect(machine(page, BEN).locator('[data-text="error"]')).toHaveText('the zone has no capacity')
  await expect(machine(page, BUSY)).toContainText('In use')
  await expect(machine(page, BUSY)).toContainText('Started by Ana')
  await expect(machine(page, IDLE)).toContainText('Idle')
  await expect(machine(page, IDLE)).toContainText('No Run')
  await expect(machine(page, IDLE).getByRole('link')).toHaveCount(0)
  await expect(page.getByRole('alert')).toHaveCount(0)
  await shot(page, 'machines-wide')

  await page.setViewportSize({ width: 390, height: 844 })
  await expect(machine(page, ANA)).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), 'a narrow page does not scroll to the side').toBe(true)
  await shot(page, 'machines-narrow')

  await machine(page, ANA).getByRole('link', { name: 'Dev environment on dev-us-east1 from main' }).click()
  await expect(page).toHaveURL(new RegExp(`/${SLUG}/runs/runtakenover0001$`))
  expect(errors).toEqual([])
})

test('a VM changes its state and leaves within 5 seconds, with no page load', async ({ page }) => {
  const errors = watchErrors(page)
  await page.goto(path)
  await expect(machine(page, IDLE)).toContainText('Idle')
  await page.evaluate(() => { document.body.dataset.sameDocument = 'yes' })

  fake.changeMachine(ANA, { state: 'deleting' })
  await expect(machine(page, ANA)).toContainText('Deleting', NEXT_READ)

  fake.machines = []
  await expect(page.locator('[data-notice="no-machines"]')).toContainText('No VM runs now', NEXT_READ)
  await expect(page.locator('tr[data-machine]')).toHaveCount(0)
  expect(await page.evaluate(() => document.body.dataset.sameDocument)).toBe('yes')
  expect(errors).toEqual([])
})

test('the page says that idle VMs are missing when the Runner does not answer', async ({ page }) => {
  fake.machines = fake.machines.filter(m => m.vm !== IDLE)
  fake.runnerError = 'read the Nomad nodes: connection refused'
  await page.goto(path)
  const notice = page.getByRole('alert')
  await expect(notice).toContainText('The idle VMs are missing')
  await expect(notice).toContainText('read the Nomad nodes: connection refused')
  await expect(machine(page, ANA)).toBeVisible()
  await expect(machine(page, BUSY)).toBeVisible()
  await shot(page, 'machines-runner-error')

  fake.machines = []
  await expect(page.locator('tr[data-machine]')).toHaveCount(0, NEXT_READ)
  await expect(page.locator('[data-notice="no-machines"]'), 'the page does not say that no VM runs').toHaveCount(0)
})

test('an older Dispatcher gives the upgrade notice', async ({ page }) => {
  fake.noMachines = true
  await page.goto(path)
  const notice = page.getByRole('alert')
  await expect(notice).toContainText('The Dispatcher needs an upgrade')
  await expect(notice).toContainText('This page needs the release with the Machines page, or a later one.')
  await expect(page.locator('[data-machine-section]')).toHaveCount(0)
})

test('after a failed read the page keeps its last machines', async ({ page }) => {
  await page.goto(path)
  await expect(machine(page, ANA)).toBeVisible()
  await fake.stop()
  await expect(page.getByRole('alert')).toContainText('Kitchen is unreachable', NEXT_READ)
  await expect(machine(page, ANA)).toBeVisible()
  await fake.start()
  await expect(page.getByRole('alert')).toHaveCount(0, { timeout: 25_000 })
})
