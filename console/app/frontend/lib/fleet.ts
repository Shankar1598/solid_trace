import { ageText, agoText, type AgentSessionRow } from './agentSessions'

export interface CurrentStep {
  person_message?: string
  agent_text?: string
  tool_call?: { name: string; description?: string }
  last_line_kind?: string
}

export interface TaskList {
  queued: number
  in_progress: number
  done: number
  dropped: number
  current: { title: string; started_at: string }[]
  changed_at: string
}

interface FleetRowFields extends Pick<AgentSessionRow, 'id' | 'title' | 'person' | 'run' | 'repository' | 'folder'> {
  current_step?: CurrentStep | null
  task_list?: TaskList | null
  last: string
}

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

export function lineKindText(kind: string): string {
  return Object.hasOwn(LINE_KIND_TEXT, kind) ? LINE_KIND_TEXT[kind] : kind
}

export const FLEET_GROUPS = ['needs_you', 'working', 'quiet'] as const
export type FleetGroup = typeof FLEET_GROUPS[number]

export const QUIET_AFTER_MS = 10 * 60_000

const AT_REST = new Set(['Turn ended', 'Interrupted', 'Ran a local command'])

export function restText(step: CurrentStep | null | undefined): string | null {
  const text = lineKindText(step?.last_line_kind ?? '')
  return AT_REST.has(text) ? text : null
}

// With no Runs read, no Run row stands for the Agent session of a Run.
export function groupOf(row: FleetRow, now: Date, runsRead = true): FleetGroup {
  if (row.kind === 'run') return row.state === 'waiting_on_person' ? 'needs_you' : row.state === 'running' ? 'working' : 'quiet'
  if (row.run && runsRead) return 'quiet'
  const recent = now.getTime() - Date.parse(row.last) < QUIET_AFTER_MS
  return recent && !restText(row.current_step) ? 'working' : 'quiet'
}

export function groupRows(rows: FleetRow[], now: Date, runsRead = true): Record<FleetGroup, FleetRow[]> {
  const groups: Record<FleetGroup, FleetRow[]> = { needs_you: [], working: [], quiet: [] }
  for (const row of rows) {
    const group = groupOf(row, now, runsRead)
    const step = row.current_step
    if (group === 'quiet' && row.kind === 'agent_session' && step && !step.agent_text && !step.tool_call) continue
    groups[group].push(row)
  }
  return groups
}

export function activityOf(step: CurrentStep | null | undefined): { name: 'agent-text' | 'tool-call'; text: string } | null {
  if (!step) return null
  const call = step.tool_call && (step.tool_call.description || step.tool_call.name)
  if (call && !(step.last_line_kind === 'assistant/text' && step.agent_text)) return { name: 'tool-call', text: call }
  return step.agent_text ? { name: 'agent-text', text: step.agent_text } : null
}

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
