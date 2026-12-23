import { createElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import RunShow from './Show'

vi.mock('@inertiajs/react', () => ({
  Deferred: ({ children }: { children: ReactNode }) => children,
  Head: () => null,
  Link: ({ href, children }: { href: string; children: ReactNode }) => createElement('a', { href }, children),
  router: { reload: () => {}, post: () => {} },
}))
vi.mock('@/components/layouts/DashboardLayout', () => ({ default: ({ children }: { children: ReactNode }) => children }))

const ana = { kind: 'person', id: '7', name: 'Ana' }

const run = {
  id: 'runfrombefore001', time: '2026-12-10T15:00:00Z', time_estimated: true, state: 'done', reason: '', project: 'shop',
  repository: 'bitbucket.org/example/shop', folder: 'web', base_branch: 'main', trigger: 'person', title: 'Show the delivery date', run_kind: 'task',
  model: 'sonnet', effort: 'low', actor: ana, pr: { url: '', outcome: '' }, executions: 1, stage: '', tickets: null, tickets_done: null,
  active: false, closed: true,
}

const report = {
  time: null, outcome: 'done', summary: 'The page shows the date.', question: null, cause_report: null, checks: [], artifacts: [], no_artifacts: false,
  report_md: null, report_md_error: 'The Agent session of this report is not recorded, so artifacts/report.md cannot show.',
}

const message = {
  seq: 13, time: '2026-12-22T09:05:00Z', kind: 'message_accepted', state: 'running', reason: null, actor: ana, intervention: true, detail: 'Also fix the tax line',
}

const view = {
  event_store: { available: true }, dispatcher: { state: 'ok', title: null, message: null }, run, project: { name: 'Shop', slug: 'shop' },
  executions: [{
    id: 'o1', start: '2026-12-10T10:01:00Z', end: '2026-12-10T10:11:00Z', reason: 'reported', exit_code: 0, account: 'team-1', vm: 'agent-7', form: 'headless',
    attach: null, duration_seconds: 600, live: false,
  }],
  events_missing: 12, events: [], interventions: [], report, agent_sessions: [], take_over: null, environment: null, logs: null,
  commands: { message: 'solidtrace message runfrombefore001 "<your message>"' }, list_path: '/acme/runs', stop: { can: false, path: '/stop', sent_state: null },
}

// The text of each section of the page, by its name.
function sections(fields: object) {
  const props = { run: { ...view, ...fields } } as unknown as Parameters<typeof RunShow>[0]
  const markup = renderToStaticMarkup(createElement(RunShow, props))
  const text = (part: string) => part.replace(/<[^>]*>/g, ' ').replace(/&#x27;/g, "'").replace(/\s+/g, ' ')
  const [, ...parts] = markup.split(/data-section="/)
  return { page: text(markup), ...Object.fromEntries(parts.map(part => [part.slice(0, part.indexOf('"')), text(part.slice(part.indexOf('>') + 1))])) } as Record<string, string>
}

const MISSING = 'The first 12 events are not recorded: they are from before the Dispatcher v0.36.0.'

describe('the Run page', () => {
  it('says that the events and the interventions of an old Run are not recorded, and not that there are none', () => {
    const { events, interventions } = sections({})

    expect(events).toContain(MISSING)
    expect(events).not.toContain('No events.')
    expect(interventions).toContain(MISSING)
    expect(interventions).not.toContain('No person steered this Run.')
  })

  it('shows the recorded events of a Run that was live during the upgrade, with the count of the ones before', () => {
    const { events, interventions } = sections({ events: [message], interventions: [message] })

    for (const section of [events, interventions]) {
      expect(section).toContain(MISSING)
      expect(section).toContain('Also fix the tax line')
    }
  })

  it('says that no person steered a Run whose events are all recorded', () => {
    const { page, interventions } = sections({ events_missing: 0, events: [{ ...message, seq: 1, kind: 'created', intervention: false, detail: null }] })

    expect(interventions).toContain('No person steered this Run.')
    expect(page).not.toContain('not recorded: they are from before')
  })

  it('says when the time and the Agent session of the report are not recorded', () => {
    const old = sections({}).report
    const exact = sections({ report: { ...report, time: '2026-12-10T10:10:00Z', report_md: '# Report', report_md_error: null } }).report

    expect(old).toContain('Time not recorded')
    expect(old).toContain('The Agent session of this report is not recorded, so artifacts/report.md cannot show.')
    expect(exact).toContain('Dec 10')
    expect(exact).not.toContain('not recorded')
  })

  it('shows the facts of an old Run that are recorded', () => {
    const { page, executions } = sections({})

    expect(page).toContain('sonnet')
    expect(executions).toContain('reported')
    expect(executions).toContain('10m')
  })

  it('shows each section of the Run while EventStore is down', () => {
    const shown = Object.keys(sections({ event_store: { available: false, error: "EventStore can't read the Run: down" } }))

    expect(shown).toEqual(Object.keys(sections({})))
    expect(shown).toEqual(expect.arrayContaining(['report', 'run', 'executions', 'interventions', 'events']))
  })

  it('shows why the Dispatcher gives no Run in place of each section, with the id of the Run', () => {
    const { page, ...rest } = sections({
      dispatcher: { state: 'unreachable', title: 'Kitchen is unreachable', message: 'The Dispatcher at http://10.0.0.3:8080 did not answer in time.' },
      run: { ...run, state: '', title: '', repository: '', actor: { kind: '', id: '', name: '' }, active: false, closed: false },
      executions: [], events_missing: 0, report: null, project: null,
    })

    expect(page).toContain('Kitchen is unreachable')
    expect(page).toContain('The Dispatcher at http://10.0.0.3:8080 did not answer in time.')
    expect(page).toContain('runfrombefore001')
    expect(Object.keys(rest)).toEqual([])
  })
})
