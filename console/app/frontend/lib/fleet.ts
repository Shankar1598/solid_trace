// The Fleet page: its rows, from FleetView, the group of each row, and how
// its current step and its Agent tasks read.
import { ageText, agoText, type AgentSessionRow } from './agentSessions'

/** The current step of an Agent session. Its texts are the agent's and the person's own: plain text. */
export interface CurrentStep {
  person_message?: string
  agent_text?: string
  tool_call?: { name: string; description?: string }
  last_line_kind?: string
}

/** The summary of the Agent tasks that an agent keeps. Its titles are the agent's own: plain text. */
export interface TaskList {
  queued: number
  in_progress: number
  done: number
  dropped: number
  /** The Agent tasks in progress, at most 3, the last started first. */
  current: { title: string; started_at: string }[]
  changed_at: string
}

interface FleetRowFields extends Pick<AgentSessionRow, 'id' | 'title' | 'person' | 'run' | 'repository' | 'folder'> {
  /** Absent for none, or from an Agent session that EventStore parsed before it kept the current step. */
  current_step?: CurrentStep | null
  /** Absent for an Agent session with no Agent tasks. */
  task_list?: TaskList | null
  /** The time when the row last changed. */
  last: string
}

/** An Active Run (id is the Run's), or an Agent session of no Active Run. */
export type FleetRow =
  | (FleetRowFields & { kind: 'run'; state: string; reason: string; question: string | null })
  | (FleetRowFields & { kind: 'agent_session' })

const LINE_KIND_TEXT: Record<string, string> = {
  'assistant/tool_use': 'Called a tool',
  'assistant/server_tool_use': 'Called a tool',
  'user/tool_result': 'Got a tool result',
  'assistant/text': 'Wrote text',
  'assistant/thinking': 'Thinking',
  'api-request': 'Called the model',
  user: 'Got a message',
  'user/text': 'Got a message',
  'user/image': 'Got a message',
  'user/interruption': 'Interrupted',
  'user/command_output': 'Ran a local command',
  'attachment/queued_command': 'Got a message',
  'queue-operation': 'Got a message',
  'system/stop_hook_summary': 'Turn ended',
  'system/turn_duration': 'Turn ended',
  'system/away_summary': 'Turn ended',
  'system/informational': 'Claude Code note',
  'system/local_command': 'Ran a local command',
  'system/compact_boundary': 'Context compacted',
}

/** The kind of the last line as a short state; a kind this page does not know stays as it is. */
export function lineKindText(kind: string): string {
  return Object.hasOwn(LINE_KIND_TEXT, kind) ? LINE_KIND_TEXT[kind] : kind
}

/** The groups of the Fleet page, in order: what a person does with their rows. */
export const FLEET_GROUPS = ['needs_you', 'working', 'quiet'] as const
export type FleetGroup = typeof FLEET_GROUPS[number]

/** An agent with no activity for this long is quiet. */
export const QUIET_AFTER_MS = 10 * 60_000

/** The kinds of the last line of an Agent session that is not at work. */
const AT_REST = new Set(['Turn ended', 'Interrupted', 'Ran a local command'])

/** Why the agent is not at work, when its last line says so. */
export function restText(step: CurrentStep | null | undefined): string | null {
  const text = lineKindText(step?.last_line_kind ?? '')
  return AT_REST.has(text) ? text : null
}

/**
 * The group of a row: a Run that waits on a person needs you, and a Run that
 * runs works. An Agent session works while its last activity is recent and
 * its last line did not end the turn. The others are quiet, and so is an
 * Agent session of a Run: it has a row only when that Run is not Active.
 */
export function groupOf(row: FleetRow, now: Date): FleetGroup {
  if (row.kind === 'run') return row.state === 'waiting_on_person' ? 'needs_you' : row.state === 'running' ? 'working' : 'quiet'
  if (row.run) return 'quiet'
  const recent = now.getTime() - Date.parse(row.last) < QUIET_AFTER_MS
  return recent && !restText(row.current_step) ? 'working' : 'quiet'
}

/**
 * The rows of each group, in the order of the page. A quiet Agent session
 * that did nothing, as after a /clear, is left out: its agent gave no reply
 * and no tool call. One with no current step stays, because it is not known.
 */
export function groupRows(rows: FleetRow[], now: Date): Record<FleetGroup, FleetRow[]> {
  const groups: Record<FleetGroup, FleetRow[]> = { needs_you: [], working: [], quiet: [] }
  for (const row of rows) {
    const group = groupOf(row, now)
    const step = row.current_step
    if (group === 'quiet' && row.kind === 'agent_session' && step && !step.agent_text && !step.tool_call) continue
    groups[group].push(row)
  }
  return groups
}

/**
 * The one line that says what an agent does now: its last text when that is
 * its last line, else its last tool call, else the text.
 */
export function activityOf(step: CurrentStep | null | undefined): { name: 'agent-text' | 'tool-call'; text: string } | null {
  if (!step) return null
  const call = step.tool_call && (step.tool_call.description || step.tool_call.name)
  if (call && !(step.last_line_kind === 'assistant/text' && step.agent_text)) return { name: 'tool-call', text: call }
  return step.agent_text ? { name: 'agent-text', text: step.agent_text } : null
}

/**
 * How the Agent tasks of a row of group read: the counts, with the age of
 * the list when it changed more than QUIET_AFTER_MS before the row's last
 * activity, and the Agent task in progress that started last. Its time runs
 * to now in Working, and to the last activity in the other groups, where
 * the agent does not work.
 */
export function taskListText({ task_list: list, last }: Pick<FleetRow, 'task_list' | 'last'>, group: FleetGroup, now: Date): { counts: string; current: { title: string; span: string } | null } | null {
  if (!list) return null
  const stale = Date.parse(last) - Date.parse(list.changed_at) > QUIET_AFTER_MS
  const end = group === 'working' ? now : new Date(Math.min(now.getTime(), Date.parse(last)))
  const [current] = list.current
  return {
    counts: `Agent's list: ${list.done} of ${list.queued + list.in_progress + list.done} done${stale ? `, list from ${agoText(list.changed_at, now)}` : ''}`,
    current: current ? {
      title: current.title,
      span: `for ${ageText(current.started_at, end)}${list.in_progress > 1 ? `, +${list.in_progress - 1} more` : ''}`,
    } : null,
  }
}
