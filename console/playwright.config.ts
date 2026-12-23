import { defineConfig, devices } from '@playwright/test'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { homedir } from 'node:os'
import { join } from 'node:path'
import { ADMIN_STATE } from './e2e/support/data'
import { video } from './e2e/support/video'

const baseURL = process.env.E2E_BASE_URL ?? 'http://localhost:4001'

const libs = process.env.PW_LIBS ?? join(homedir(), '.cache/solid-trace/pw/libs/usr/lib/x86_64-linux-gnu')
const launchEnv: Record<string, string> = existsSync(libs)
  ? { ...(process.env as Record<string, string>), LD_LIBRARY_PATH: [libs, process.env.LD_LIBRARY_PATH].filter(Boolean).join(':') }
  : (process.env as Record<string, string>)

const screens = [
  { name: 'screens-desktop-dark', viewport: { width: 1440, height: 900 }, colorScheme: 'dark' as const },
  { name: 'screens-desktop-light', viewport: { width: 1440, height: 900 }, colorScheme: 'light' as const },
  { name: 'screens-phone-dark', viewport: { width: 390, height: 844 }, colorScheme: 'dark' as const },
  { name: 'screens-phone-light', viewport: { width: 390, height: 844 }, colorScheme: 'light' as const },
]

const ALONE = [
  'agent-sessions', 'dashboard-sql', 'demo', 'dispatcher-down', 'email-settings', 'factory-integration', 'instance-settings',
  'factory-memory', 'factory-memory-perf', 'factory-memory-sync', 'machines', 'make-organization', 'mcp-oauth', 'mcp-oauth-client', 'palette', 'passkeys', 'repo-plugins', 'run-artifacts', 'run-board', 'run-logs', 'run-secrets', 'runs', 'runs-board', 'sign-up-closed',
  'trace-retention', 'ui-pass',
  ...(process.env.E2E_QUERY_PORT_SWITCH ? ['monitor-status'] : []),
].map(name => `${name}.spec.ts`)

const changesInstall = /InstanceSetting|instance_settings:set|setSqlQueries\(|support\/factoryFlow|factory-demo/
const flowsDir = join(__dirname, 'e2e/flows')
const notAlone = readdirSync(flowsDir).filter(file => !ALONE.includes(file) && changesInstall.test(readFileSync(join(flowsDir, file), 'utf8')))
if (notAlone.length) throw new Error(`playwright.config.ts: add ${notAlone.join(', ')} to ALONE, as it changes the install`)
const fileNames = (files: string[]) => new RegExp(`flows/(${files.map(f => f.replace(/[\\^$.*+?()[\]{}|]/g, '\\$&')).join('|')})$`)
const alone = fileNames(ALONE)

// The main process decides from its command line, and the workers, which load
// this config again with another command line, inherit the decision.
process.env.E2E_UI_PASS ??= process.argv.some(arg => arg.includes('ui-pass')) ? '1' : '0'
const onRequest = process.env.E2E_UI_PASS === '1' ? [] : ['ui-pass.spec.ts']
const notRequested = onRequest.length ? fileNames(onRequest) : []

export default defineConfig({
  testDir: './e2e',
  workers: Number(process.env.E2E_WORKERS ?? 3),
  fullyParallel: false,
  retries: 0,
  timeout: 60_000,
  expect: { timeout: 15_000 },
  reporter: [['list']],
  globalSetup: './e2e/support/global-setup.ts',
  outputDir: './tmp/playwright',
  use: {
    baseURL,
    headless: true,
    storageState: ADMIN_STATE,
    trace: 'retain-on-failure',
    video,
    // Playwright's --disable-dev-shm-usage puts Chromium's shared memory in
    // /tmp, on the dev box's nearly full disk (e2e/flows/browser-shared-memory.spec.ts).
    launchOptions: { env: launchEnv, ignoreDefaultArgs: ['--disable-dev-shm-usage'] },
  },
  webServer: {
    command: 'cd .. && PORT=4001 foreman start -f Procfile.dev',
    url: `${baseURL}/login`,
    reuseExistingServer: true,
    timeout: 180_000,
  },
  projects: [
    {
      name: 'flows',
      testMatch: /flows\/.*\.spec\.ts/,
      testIgnore: alone,
      use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 }, colorScheme: 'dark' },
    },
    {
      name: 'flows-alone',
      testMatch: alone,
      testIgnore: notRequested,
      workers: 1,
      outputDir: './tmp/playwright/alone',
      use: { ...devices['Desktop Chrome'], viewport: { width: 1440, height: 900 }, colorScheme: 'dark' },
    },
    ...screens.map(s => ({
      name: s.name,
      testMatch: /screens\/.*\.spec\.ts/,
      use: { viewport: s.viewport, colorScheme: s.colorScheme },
    })),
  ],
})
