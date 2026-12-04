import { describe, expect, it } from 'vitest'
import { activityOf, groupOf, groupRows, QUIET_AFTER_MS, taskListText, type FleetGroup, type FleetRow, type TaskList } from './fleet'

const now = new Date('2026-12-02T12:00:00Z')
const ago = (ms: number) => new Date(now.getTime() - ms).toISOString()
const fields = { id: 'x', title: 'T', person: null, run: null, repository: 'r', folder: '', last: ago(0) }
const session = (last_line_kind: string | undefined, last = ago(0)): FleetRow => ({ ...fields, kind: 'agent_session', last, current_step: { agent_text: 'a', last_line_kind } })
const run = (state: string, last = ago(0)): FleetRow => ({ ...fields, kind: 'run', state, reason: '', question: null, last })

describe('groupOf', () => {
  it.each([
    ['a Run that waits on a person', run('waiting_on_person', ago(QUIET_AFTER_MS * 9)), 'needs_you'],
    ['a running Run', run('running'), 'working'],
    ['a running Run that is silent', run('running', ago(QUIET_AFTER_MS * 2)), 'working'],
    ['a queued Run', run('queued'), 'quiet'],
    ['a Run that waits on an account limit', run('waiting_on_account_limit'), 'quiet'],
    ['a taken-over Run', run('taken_over'), 'quiet'],
    ['a session that called a tool', session('assistant/tool_use'), 'working'],
    ['a session that wrote text', session('assistant/text'), 'working'],
    ['a session with a new message', session('user'), 'working'],
    ['a session just before the limit', session('assistant/text', ago(QUIET_AFTER_MS - 1)), 'working'],
    ['a session at the limit', session('assistant/text', ago(QUIET_AFTER_MS)), 'quiet'],
    ['a session whose turn ended', session('system/turn_duration'), 'quiet'],
    ['a session whose turn ended, by its hooks', session('system/stop_hook_summary'), 'quiet'],
    ['an interrupted session', session('user/interruption'), 'quiet'],
    ['a session after a local command', session('system/local_command'), 'quiet'],
    ['a recent session of a Run that is not Active', { ...session('assistant/text'), run: { id: 'r', project: 'shop' } } as FleetRow, 'quiet'],
    ['a recent session with no kind', session(undefined), 'working'],
    ['a recent session with no current step', { ...fields, kind: 'agent_session', current_step: null } as FleetRow, 'working'],
  ])('puts %s in its group', (_, row, group) => {
    expect(groupOf(row, now)).toBe(group)
  })
})

describe('groupRows', () => {
  it('keeps the order of the page, and leaves out a quiet Agent session that did nothing', () => {
    const empty: FleetRow = { ...fields, id: 'clear', kind: 'agent_session', last: ago(QUIET_AFTER_MS * 2), current_step: { person_message: '/clear', last_line_kind: 'user/command_output' } }
    const older: FleetRow = { ...fields, id: 'unknown', kind: 'agent_session', last: ago(QUIET_AFTER_MS * 2), current_step: null }
    const groups = groupRows([run('waiting_on_person'), session('assistant/text'), empty, older, run('queued')], now)
    expect(groups.needs_you).toHaveLength(1)
    expect(groups.working).toHaveLength(1)
    expect(groups.quiet.map(row => row.id)).toEqual(['unknown', 'x'])
  })

  it('keeps an Agent session that has only a new message', () => {
    const fresh: FleetRow = { ...fields, kind: 'agent_session', current_step: { person_message: 'Fix it', last_line_kind: 'user' } }
    expect(groupRows([fresh], now).working).toHaveLength(1)
  })
})

describe('activityOf', () => {
  const call = { name: 'Bash', description: 'Run the tests' }
  it.each([
    ['the call of a step whose last line is the call', { agent_text: 'x', tool_call: call, last_line_kind: 'assistant/tool_use' }, { name: 'tool-call', text: 'Run the tests' }],
    ['the text of a step whose last line is text', { agent_text: 'x', tool_call: call, last_line_kind: 'assistant/text' }, { name: 'agent-text', text: 'x' }],
    ['the name of a call with no description', { tool_call: { name: 'Read' } }, { name: 'tool-call', text: 'Read' }],
    ['the text with no call', { agent_text: 'x' }, { name: 'agent-text', text: 'x' }],
    ['the call when the last line is text, with no text', { tool_call: call, last_line_kind: 'assistant/text' }, { name: 'tool-call', text: 'Run the tests' }],
    ['nothing with neither', { person_message: 'p' }, null],
    ['nothing with no step', null, null],
  ])('gives %s', (_, step, activity) => {
    expect(activityOf(step)).toEqual(activity)
  })
})

describe('taskListText', () => {
  const minute = 60_000
  const list: TaskList = { queued: 3, in_progress: 1, done: 3, dropped: 2, current: [{ title: 'Fix the parse test', started_at: ago(12 * minute) }], changed_at: ago(12 * minute) }
  const text = (more: Partial<TaskList>, last = ago(2 * minute), group: FleetGroup = 'working') => taskListText({ task_list: { ...list, ...more }, last }, group, now)

  it('leaves the dropped ones out of the counts, and says for how long the one in progress runs', () => {
    expect(text({})).toEqual({ counts: "Agent's list: 3 of 7 done", current: { title: 'Fix the parse test', span: 'for 12 minutes' } })
  })

  it('counts the time of the one in progress to the last activity where the agent does not work', () => {
    expect(text({}, ago(5 * minute), 'needs_you')?.current?.span).toBe('for 7 minutes')
    expect(text({}, ago(5 * minute), 'quiet')?.current?.span).toBe('for 7 minutes')
    expect(text({}, ago(5 * minute), 'working')?.current?.span).toBe('for 12 minutes')
  })

  it('shows the one that started last of several in progress, and how many more there are', () => {
    const started = (title: string, minutes: number) => ({ title, started_at: ago(minutes * minute) })
    const several = text({ in_progress: 5, current: [started('Last', 0), started('Second', 2), started('First', 4)] })
    expect(several?.current).toEqual({ title: 'Last', span: 'for a few seconds, +4 more' })
  })

  it('shows only the counts with none in progress', () => {
    expect(text({ in_progress: 0, current: [] })).toEqual({ counts: "Agent's list: 3 of 6 done", current: null })
  })

  it('says the age of a list that changed more than 10 minutes before the last activity', () => {
    expect(text({ changed_at: ago(25 * minute) }, ago(15 * minute))?.counts).toBe("Agent's list: 3 of 7 done")
    expect(text({ changed_at: ago(25 * minute) }, ago(15 * minute - 1))?.counts).toBe("Agent's list: 3 of 7 done, list from 25 minutes ago")
  })

  it('gives nothing for a row with no list', () => {
    expect(taskListText({ last: ago(0) }, 'working', now)).toBeNull()
    expect(taskListText({ last: ago(0), task_list: null }, 'working', now)).toBeNull()
  })
})
