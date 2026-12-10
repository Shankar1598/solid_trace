import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { lineKindText, type FleetRow, type TaskList } from '@/lib/fleet'
import { FleetTable, QUIET_SHOWN } from './FleetTable'

const SESSION = '0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41'
const now = new Date('2026-12-02T12:00:00Z')
const fields = { title: 'Fix the cart', person: null, run: null, repository: 'github.com/acme/shop', folder: '', last: '2026-12-02T11:55:00Z' }
const run: FleetRow = {
  ...fields, kind: 'run', id: 'run_1', run: { id: 'run_1', project: 'shop' }, state: 'waiting_on_person', reason: 'needs a person',
  question: 'Which rule wins?', current_step: { agent_text: 'I read the price rules.' },
}
const session: FleetRow = { ...fields, kind: 'agent_session', id: SESSION, person: { id: 3, name: 'Ada' } }
const html = (row: FleetRow, factoryOn = true) => renderToStaticMarkup(createElement(FleetTable, { rows: [row], slug: 'acme', factoryOn, now }))

const groupHtml = (page: string, group: string) => page.match(new RegExp(`<tbody[^>]*data-group="${group}".*?</tbody>`, 's'))?.[0]
const old = { last: '2026-12-02T08:00:00Z' }

describe('the Fleet table', () => {
  it('puts a Run that waits on a person in "Needs you" with its question first, its title and its links', () => {
    const page = html(run)
    const needsYou = groupHtml(page, 'needs_you')!
    for (const text of ['Which rule wins?', 'Fix the cart', 'needs a person', 'href="/acme/runs/run_1"', 'Run in shop', '5 minutes ago']) {
      expect(needsYou).toContain(text)
    }
    expect(needsYou.indexOf('Which rule wins?')).toBeLessThan(needsYou.indexOf('Fix the cart'))
    expect(groupHtml(page, 'working')).toBeUndefined()
  })

  it('shows the title of a waiting Run with no question, and says when nothing waits', () => {
    expect(groupHtml(html({ ...run, question: null }), 'needs_you')).toContain('Fix the cart')
    expect(groupHtml(html(session), 'needs_you')).toContain('No agent waits on a person.')
  })

  it('has no "Needs you" group while the Factory is off', () => {
    expect(groupHtml(html(session, false), 'needs_you')).toBeUndefined()
  })

  it('shows a working agent as one line, and its last message only when the title does not say it', () => {
    const step = { agent_text: 'I read the price rules.', tool_call: { name: 'Bash', description: 'Run the tests' }, person_message: 'Fix the prices', last_line_kind: 'assistant/tool_use' }
    const working = groupHtml(html({ ...session, current_step: step }), 'working')!
    expect(working).toContain('Run the tests')
    expect(working).not.toContain('I read the price rules.')
    expect(working).toContain('Last message: Fix the prices')
    expect(groupHtml(html({ ...session, title: 'Fix the prices', current_step: step }), 'working')).not.toContain('Last message')
  })

  it('warns about a working Run that has been silent for too long', () => {
    const running = { ...run, kind: 'run' as const, state: 'running', question: null }
    expect(html(running)).not.toContain('text-warning')
    expect(html({ ...running, ...old })).toContain('text-warning')
  })

  it('shows a quiet agent with why it is quiet, its last text in one line, and the state of a Run', () => {
    const quiet = groupHtml(html({ ...session, ...old, current_step: { agent_text: 'Done.', last_line_kind: 'system/turn_duration' } }), 'quiet')!
    for (const text of ['Turn ended', 'Done.', '4 hours ago']) expect(quiet).toContain(text)
    const silent = groupHtml(html({ ...session, ...old, current_step: { agent_text: 'x', tool_call: { name: 'Bash', description: 'Run the tests' }, last_line_kind: 'assistant/tool_use' } }), 'quiet')!
    expect(silent).toContain('Run the tests')
    expect(silent).not.toContain('Called a tool')
    expect(groupHtml(html({ ...run, kind: 'run', state: 'done', question: null }), 'quiet')).toContain('Done')
  })

  it('shows an Agent session with no current step as its title, its person, its repository and its last activity', () => {
    const page = html(session)
    expect(page).toContain(`href="/acme/agent_sessions/${SESSION}"`)
    expect(page).toContain('href="/acme/agent_sessions?person=3"')
    expect(page).toContain('5 minutes ago')
    expect(page).toContain('title="github.com/acme/shop"')
    expect(page).not.toContain('data-text')
  })

  it('shows the texts as text, with no HTML, no Markdown and no link made from them', () => {
    const text = (current_step: FleetRow['current_step']) => html({ ...session, current_step })
    expect(text({ agent_text: '<img src=x onerror=alert(1)> **bold** https://evil.example' })).toContain('&lt;img src=x onerror=alert(1)&gt; **bold** https://evil.example')
    expect(text({ tool_call: { name: 'Bash', description: '<i>Run</i>' } })).toContain('&lt;i&gt;Run&lt;/i&gt;')
    expect(text({ tool_call: { name: '<b>Bash</b>' } })).toContain('&lt;b&gt;Bash&lt;/b&gt;')
    expect(text({ agent_text: 'x', person_message: '<script>1</script>' })).toContain('&lt;script&gt;1&lt;/script&gt;')
    expect(html({ ...run, question: '<script>1</script>' })).toContain('&lt;script&gt;1&lt;/script&gt;')
    expect(text({ agent_text: 'https://evil.example' })).not.toContain('href="https://evil.example')
  })

  it('shows the Agent tasks as text in each group, beside the current step, and only in a row that has them', () => {
    const task_list: TaskList = {
      queued: 1, in_progress: 1, done: 1, dropped: 0, current: [{ title: '<b>Parse</b> https://evil.example', started_at: '2026-12-02T11:48:00Z' }], changed_at: '2026-12-02T11:55:00Z',
    }
    const step = { agent_text: 'I read the price rules.', last_line_kind: 'assistant/text' }
    const earlier = { ...task_list, current: [{ ...task_list.current[0], started_at: '2026-12-02T07:30:00Z' }] }
    const pages = { needs_you: html({ ...run, task_list }), working: html({ ...session, current_step: step, task_list }), quiet: html({ ...session, ...old, current_step: step, task_list: earlier }) }
    const spans = { needs_you: 'for 7 minutes', working: 'for 12 minutes', quiet: 'for 30 minutes' }
    for (const [group, page] of Object.entries(pages)) {
      for (const text of ['Agent&#x27;s list: 1 of 3 done', '&lt;b&gt;Parse&lt;/b&gt; https://evil.example', spans[group as keyof typeof spans]]) expect(groupHtml(page, group)).toContain(text)
      expect(page).not.toContain('href="https://evil.example')
    }
    for (const group of ['working', 'quiet'] as const) {
      const rows = groupHtml(pages[group], group)!
      expect(rows).toContain('I read the price rules.')
      expect(rows.match(/data-cell="step".*?<\/td>/s)?.[0]).toContain('data-text="task-list"')
    }
    for (const page of Object.values(pages)) expect(page.match(/data-text="task-list"/g)).toHaveLength(1)
    expect(html({ ...session, current_step: step })).not.toContain('task-list')
  })

  it('shows the first quiet rows and a button for the others', () => {
    const rows = Array.from({ length: QUIET_SHOWN + 2 }, (_, i): FleetRow => ({ ...session, ...old, id: `s${i}`, current_step: { agent_text: `Text ${i}` } }))
    const quiet = groupHtml(renderToStaticMarkup(createElement(FleetTable, { rows, slug: 'acme', factoryOn: true, now })), 'quiet')!
    expect(quiet.match(/data-session=/g)).toHaveLength(QUIET_SHOWN)
    expect(quiet).toContain('Show 2 more')
  })

  it('names the Run of an Agent session with no link while the Factory is off', () => {
    const page = html({ ...session, person: null, run: { id: 'run_1', project: 'shop' } }, false)
    expect(page).toContain('title="Run run_1 (shop)"')
    expect(page).not.toContain('/acme/runs/')
  })
})

describe('lineKindText', () => {
  it.each([
    ['assistant/tool_use', 'Called a tool'],
    ['assistant/server_tool_use', 'Called a tool'],
    ['user/interruption', 'Interrupted'],
    ['user/command_output', 'Ran a local command'],
    ['user/tool_result', 'Got a tool result'],
    ['assistant/text', 'Wrote text'],
    ['assistant/thinking', 'Thinking'],
    ['api-request', 'Called the model'],
    ['user', 'Got a message'],
    ['user/text', 'Got a message'],
    ['user/image', 'Got a message'],
    ['attachment/queued_command', 'Got a message'],
    ['queue-operation', 'Got a message'],
    ['system/stop_hook_summary', 'Turn ended'],
    ['system/turn_duration', 'Turn ended'],
    ['system/away_summary', 'Turn ended'],
    ['system/informational', 'Claude Code note'],
    ['system/local_command', 'Ran a local command'],
    ['system/compact_boundary', 'Context compacted'],
    ['attachment/todo', 'attachment/todo'],
    ['constructor', 'constructor'],
  ])('reads %s as "%s"', (kind, text) => {
    expect(lineKindText(kind)).toBe(text)
  })
})
