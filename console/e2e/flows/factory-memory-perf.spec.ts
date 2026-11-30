import { test, expect, type Page } from '@playwright/test'
import { writeFileSync } from 'node:fs'
import { ADMIN, ORG, PROJECT } from '../support/data'
import { factoryFlow } from '../support/factoryFlow'
import { rails } from '../support/rails'

// A probe, not a regular flow: the server time of the Factory memory list
// with 3 Projects × 200 files, against the Review records page on the same
// stack. It fails above 300 ms. An absolute time is not stable on a loaded
// runner, so the probe runs only with FACTORY_MEMORY_PERF=1:
//
//   FACTORY_MEMORY_PERF=1 .claude/skills/verify-solidtrace/bin/verify flow -- e2e/flows/factory-memory-perf.spec.ts
//
// It makes the Projects <PROJECT>-memory-2 and -memory-3, and deletes them
// at the end. The memory files are in the flow stack's Dispatcher, which
// stops with the probe.

const ENTRY = 'flows.example/flowteam/*'
const flow = factoryFlow('factory-memory-perf', ENTRY)
const SLUGS = [PROJECT, `${PROJECT}-memory-2`, `${PROJECT}-memory-3`]
const { solidtrace, signIn } = flow
const admin = () => flow.machine('admin')
const stack = () => flow.stack()

test.skip(process.env.FACTORY_MEMORY_PERF !== '1', 'a probe: set FACTORY_MEMORY_PERF=1')

test.beforeAll(async ({ baseURL }) => {
  test.setTimeout(420_000)
  await flow.start(baseURL!)
})

test.afterAll(async () => {
  rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    org.projects.where(slug: ${JSON.stringify(SLUGS.slice(1))}).destroy_all
  `)
  await flow.stop()
})

// The time of Console's controller action, from its Server-Timing header.
async function serverTime(page: Page, path: string): Promise<number> {
  const response = await page.request.get(path)
  expect(response.status(), path).toBe(200)
  const timing = response.headers()['server-timing'] ?? ''
  const action = timing.split(',').map(s => s.trim()).find(s => s.startsWith('process_action.action_controller'))
  return Number(action!.match(/dur=([\d.]+)/)![1])
}

const median = (values: number[]) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)]

test('the list page answers within 300 ms with 3 Projects of 200 files each', async ({ page, baseURL }, testInfo) => {
  test.setTimeout(240_000)
  const dispatcher = ['--dispatcher', stack().dispatcher_url]
  await page.goto(`/${ORG}/runs`)
  await signIn(page, admin(), new URL(baseURL!).origin)
  let r = solidtrace(admin(), ['connections', 'set', 'forge', '--kind', 'bitbucket', ...dispatcher], stack().forge_token)
  expect(r.code, r.out + r.err).toBe(0)
  rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    ${JSON.stringify(SLUGS.slice(1))}.each { |slug| org.projects.find_or_create_by!(slug: slug) { |p| p.name = slug } }
  `)
  for (const slug of SLUGS) {
    r = solidtrace(admin(), ['projects', 'set', slug, '--repository', `bitbucket.org/example/${slug}`, '--connection', 'forge', ...dispatcher])
    expect(r.code, r.out + r.err).toBe(0)
  }
  // 600 files through the Dispatcher's API, 8 at a time, with one factory token of the admin.
  const made = rails(`
    org = Organization.find_by!(slug: ${JSON.stringify(ORG)})
    token = Oauth::ConsoleToken.issue(user: User.find_by!(email: ${JSON.stringify(ADMIN.email)}), organization: org)
    base = InstanceSetting.current.dispatcher_url.chomp("/")
    jobs = Queue.new
    ${JSON.stringify(SLUGS)}.each { |slug| 200.times { |i| jobs << [slug, format("note-%03d.md", i)] } }
    jobs.close
    codes = Queue.new
    Array.new(8) do
      Thread.new do
        Net::HTTP.start(URI(base).host, URI(base).port) do |http|
          while (job = jobs.pop)
            slug, name = job
            text = "---\\nname: #{name}\\ndescription: Fact #{name} of #{slug}, which a Run learned\\n---\\n" + ("A line of the memory.\\n" * 40)
            request = Net::HTTP::Post.new("/api/v1/projects/#{slug}/memory", "Authorization" => "Bearer #{token}", "Content-Type" => "application/json")
            request.body = { name: name, text: text }.to_json
            codes << http.request(request).code
          end
        end
      end
    end.each(&:join)
    print Array.new(codes.size) { codes.pop }.tally.to_json
  `)
  writeFileSync(testInfo.outputPath('creates.json'), made)
  expect(JSON.parse(made)).toEqual({ 201: 600 })

  await page.goto(`/${ORG}/factory_memory`)
  await expect(page.locator('tr[data-memory]')).toHaveCount(600)

  // The baseline first: the Review records page on the same stack.
  const times = async (path: string) => {
    await serverTime(page, path)
    const all: number[] = []
    for (let i = 0; i < 5; i++) all.push(await serverTime(page, path))
    return all
  }
  const reviewRecords = await times(`/${ORG}/review_records`)
  const memoryList = await times(`/${ORG}/factory_memory`)
  const memoryFiltered = await times(`/${ORG}/factory_memory?project=${PROJECT}`)
  const report = { review_records_ms: reviewRecords, factory_memory_ms: memoryList, factory_memory_filtered_ms: memoryFiltered,
    medians: { review_records: median(reviewRecords), factory_memory: median(memoryList), factory_memory_filtered: median(memoryFiltered) } }
  writeFileSync(testInfo.outputPath('perf.json'), JSON.stringify(report, null, 2))
  console.log(`perf: ${JSON.stringify(report)}`)
  expect(median(memoryList)).toBeLessThan(300)
  expect(median(memoryFiltered)).toBeLessThan(300)
})
