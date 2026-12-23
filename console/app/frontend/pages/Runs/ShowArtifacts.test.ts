import { createElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import RunShow from './Show'

vi.mock('@inertiajs/react', () => ({
  Head: () => null,
  Link: ({ href, children }: { href: string; children: ReactNode }) => createElement('a', { href }, children),
  router: { reload: () => {}, post: () => {} },
}))
vi.mock('@/components/layouts/DashboardLayout', () => ({ default: ({ children }: { children: ReactNode }) => children }))

const NOTE = 'The Agent session of this report is not recorded, so its files cannot open.'

function page(url: (name: string) => string | null, note: string | null) {
  const report = {
    time: null, outcome: 'done', summary: null, question: null, cause_report: null, checks: [], no_artifacts: false,
    artifacts: [{ path: 'artifacts/before.png', url: url('before.png'), image: true }, { path: 'artifacts/notes.txt', url: url('notes.txt'), image: false }],
    artifacts_note: note, report_md: null, report_md_error: null,
  }
  const view = {
    dispatcher: { state: 'ok', title: null, message: null },
    run: { id: 'run1', state: 'done', reason: '', repository: '', trigger: '', title: '', run_kind: 'task', actor: { kind: '', id: '', name: '' }, pr: { url: '', outcome: '' }, active: false, closed: true },
    project: null, executions: [], events_missing: 0, events: [], interventions: [], report, agent_sessions: [], take_over: null,
    environment: null, logs: null, commands: {}, list_path: '/acme/runs', stop: { can: false, path: '/stop' },
  }
  const props = { run: view } as unknown as Parameters<typeof RunShow>[0]
  return renderToStaticMarkup(createElement(RunShow, props))
}

describe('the Run page, the files of the report', () => {
  it('shows the names with no link and no image when the Agent session is not recorded', () => {
    const markup = page(() => null, NOTE)

    expect(markup).toContain('artifacts/before.png')
    expect(markup).toContain('artifacts/notes.txt')
    expect(markup).toContain(NOTE)
    expect(markup).not.toContain('<img')
    expect(markup).not.toMatch(/<a [^>]*href="[^"]*(before|notes)/)
  })

  it('shows the image and the link of each file with the Agent session', () => {
    const markup = page(name => `/files/${name}`, null)

    expect(markup).toContain('<img src="/files/before.png"')
    expect(markup).toContain('href="/files/notes.txt"')
    expect(markup).not.toContain('not recorded, so its files')
  })
})
