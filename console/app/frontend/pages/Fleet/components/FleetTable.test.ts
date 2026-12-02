import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { lineKindText, type FleetRow } from '@/lib/fleet'
import { FleetTable } from './FleetTable'

const SESSION = '0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41'
const now = new Date('2026-12-02T12:00:00Z')
const fields = { title: 'Fix the cart', person: null, run: null, repository: 'github.com/acme/shop', folder: '', last: '2026-12-02T11:55:00Z' }
const run: FleetRow = {
  ...fields, kind: 'run', id: 'run_1', run: { id: 'run_1', project: 'shop' }, state: 'waiting_on_person', reason: 'needs a person',
  question: 'Which rule wins?', current_step: { agent_text: 'I read the price rules.' },
}
const session: FleetRow = { ...fields, kind: 'agent_session', id: SESSION, person: { id: 3, name: 'Ada' } }
const html = (row: FleetRow, factoryOn = true) => renderToStaticMarkup(createElement(FleetTable, { rows: [row], slug: 'acme', factoryOn, now }))

describe('the Fleet table', () => {
  it('shows a Run that waits on a person with its state, its question, its current step and links to its page', () => {
    const page = html(run)
    for (const text of ['Waiting on a person', 'needs a person', 'Which rule wins?', 'I read the price rules.', 'href="/acme/runs/run_1"', '5 minutes ago']) {
      expect(page).toContain(text)
    }
  })

  it('shows an Agent session with no current step as its title, its person and its last activity only', () => {
    const page = html(session)
    expect(page).toContain(`href="/acme/agent_sessions/${SESSION}"`)
    expect(page).toContain('href="/acme/agent_sessions?person=3"')
    expect(page).toContain('5 minutes ago')
    expect(page).not.toContain('data-text')
  })

  it('shows the texts as text, with no HTML, no Markdown and no link made from them', () => {
    const page = html({
      ...session,
      current_step: { agent_text: '<img src=x onerror=alert(1)> **bold** https://evil.example', tool_call: { name: '<b>Bash</b>', description: '<i>Run</i>' }, person_message: '<script>1</script>' },
    })
    expect(page).toContain('&lt;img src=x onerror=alert(1)&gt; **bold** https://evil.example')
    expect(page).toContain('&lt;b&gt;Bash&lt;/b&gt;')
    expect(page).toContain('&lt;i&gt;Run&lt;/i&gt;')
    expect(page).toContain('&lt;script&gt;1&lt;/script&gt;')
    expect(page).not.toContain('href="https://evil.example')
  })

  it.each([
    ['question', "The agent's question", 'Which rule wins?'],
    ['agent-text', "The agent's text", 'I read the price rules.'],
    ['tool-call', "The agent's tool call", 'Bash Run the tests'],
    ['person-message', "The person's message", 'Fix the prices'],
    ['last-line', 'Last line', 'Called a tool'],
  ])('labels the %s as %s', (name, label, text) => {
    const page = html({
      ...run, current_step: {
        agent_text: 'I read the price rules.', tool_call: { name: 'Bash', description: 'Run the tests' }, person_message: 'Fix the prices',
        last_line_kind: 'assistant/tool_use',
      },
    })
    const shown = page.match(new RegExp(`data-text="${name}"[^>]*>(.*?)</div>`))![1]
    expect(shown.replace(/<\/span>/, '</span> ').replace(/<[^>]*>/g, '').replace(/&#x27;/g, "'")).toBe(`${label} ${text}`)
  })

  it('names the Run of an Agent session with no link while the Factory is off', () => {
    const page = html({ ...session, person: null, run: { id: 'run_1', project: 'shop' } }, false)
    expect(page).toContain('Run run_1 (shop)')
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
    // A kind that the page does not know stays as it is.
    ['attachment/todo', 'attachment/todo'],
    ['constructor', 'constructor'],
  ])('reads %s as "%s"', (kind, text) => {
    expect(lineKindText(kind)).toBe(text)
  })
})
