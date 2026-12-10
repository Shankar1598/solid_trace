import { test, type Browser, type BrowserContext, type BrowserContextOptions } from '@playwright/test'

const on = process.env.E2E_VIDEO === 'on'
const size = { width: 1440, height: 900 }
const actions = { cursor: 'pointer' as const, duration: 800, position: 'top-right' as const }

export const video = on
  ? { mode: 'on' as const, size, show: { actions, test: { level: 'title' as const, position: 'bottom-left' as const } } }
  : 'off' as const

export function newContext(browser: Browser, options: BrowserContextOptions = {}): Promise<BrowserContext> {
  const recordVideo = on ? { recordVideo: { dir: test.info().outputDir, size, showActions: actions } } : {}
  return browser.newContext({ ...recordVideo, ...options })
}
