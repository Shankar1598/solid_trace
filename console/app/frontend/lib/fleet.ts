// The Fleet page: its rows, from FleetView, and how the kind of the last
// line of an Agent session reads.
import type { AgentSessionRow } from './agentSessions'

/** The current step of an Agent session. Its texts are the agent's and the person's own: plain text. */
export interface CurrentStep {
  person_message?: string
  agent_text?: string
  tool_call?: { name: string; description?: string }
  last_line_kind?: string
}

interface FleetRowFields extends Pick<AgentSessionRow, 'id' | 'title' | 'person' | 'run' | 'repository' | 'folder'> {
  /** Absent for none, or from an Agent session that EventStore parsed before it kept the current step. */
  current_step?: CurrentStep | null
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
