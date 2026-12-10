export interface StepFrom {
  kind: string
  name?: string | null
}

export interface TimelineStep {
  id: string
  time: string
  path: string
  version: number
  offset: number
  line: string
  role: string
  text: string
  tool_name?: string
  tool_use_id?: string
  subagent_id?: string
  model?: string
  effort?: string
  level?: string
  tokens: { input: number; output: number; cache_read: number; cache_write: number } | null
  cost_usd: number | null
  cut: boolean
  from: StepFrom
  place: string
}

export interface TimelineSubagent {
  path: string
  agent_id: string
  tool_use_id: string
  first: string
  last: string
}

export interface TimelinePage {
  steps: TimelineStep[]
  next_cursor: string | null
}

export type TimelineOrder = 'oldest' | 'newest'

export type TimelineItem =
  | { kind: 'step'; step: TimelineStep; output?: TimelineStep }
  | { kind: 'tool'; call: TimelineStep | null; result: TimelineStep | null; subagent: TimelineSubagent | null }
  | { kind: 'subagent'; subagent: TimelineSubagent }

const isCall = (s: TimelineStep) => s.line.endsWith('tool_use') && !!s.tool_use_id
const isResult = (s: TimelineStep) => s.role === 'tool'

export function timelineItems(steps: TimelineStep[], subagents: TimelineSubagent[], done: boolean, order: TimelineOrder = 'oldest', linked: string | null = null): TimelineItem[] {
  const calls = new Set(steps.filter(isCall).map(s => s.tool_use_id))
  const results = new Map<string, TimelineStep>()
  for (const s of steps) if (isResult(s) && s.tool_use_id && calls.has(s.tool_use_id)) results.set(s.tool_use_id, s)
  const byCall = new Map(subagents.filter(s => s.tool_use_id).map(s => [s.tool_use_id, s]))
  const byAgent = new Map(subagents.map(s => [s.agent_id, s]))
  let loose = subagents.filter(s => !s.tool_use_id).sort((a, b) => a.first.localeCompare(b.first))
  if ((order === 'newest' && !done) || linked) {
    const start = steps.length > 0 ? Date.parse(steps[0].time) : Infinity
    loose = loose.filter(s => Date.parse(s.first) >= start)
  }

  const items: TimelineItem[] = []
  const placeLoose = (before: string | null) => {
    while (loose.length > 0 && (before === null || Date.parse(loose[0].first) < Date.parse(before))) {
      items.push({ kind: 'subagent', subagent: loose.shift()! })
    }
  }
  const inputs = commandInputs(steps, linked)
  let command: Extract<TimelineItem, { kind: 'step' }> | null = null
  for (const s of steps) {
    if (inputs.has(s.id)) continue
    placeLoose(s.time)
    if (isCall(s)) {
      command = null
      const result = results.get(s.tool_use_id!) ?? null
      const subagent = byCall.get(s.tool_use_id!) ?? (result?.subagent_id ? byAgent.get(result.subagent_id) ?? null : null)
      items.push({ kind: 'tool', call: s, result, subagent })
    } else if (isResult(s)) {
      command = null
      if (s.tool_use_id && calls.has(s.tool_use_id)) continue
      items.push({ kind: 'tool', call: null, result: s, subagent: s.subagent_id ? byAgent.get(s.subagent_id) ?? null : null })
    } else if (commandOutput(s) !== null && command) {
      command.output = s
      command = null
    } else {
      const item: TimelineItem = { kind: 'step', step: s }
      items.push(item)
      if (isCommand(s)) command = item
      else if (commandOutput(s) === null && (s.from.kind === 'person' || s.from.kind === 'agent')) command = null
    }
  }
  if (done || order === 'newest') placeLoose(null)
  return items
}

export function addPage(steps: TimelineStep[], page: TimelineStep[], order: TimelineOrder): TimelineStep[] {
  return order === 'oldest' ? [...steps, ...page] : [...[...page].reverse(), ...steps]
}

export function inOrder(shown: ShownItem[], order: TimelineOrder): ShownItem[] {
  if (order === 'oldest') return shown
  return [...shown].reverse().map(item => item.kind === 'tools' ? { ...item, tools: [...item.tools].reverse() } : item)
}

const KIND_TEXT: Record<string, string> = {
  person: 'Person', agent: 'Agent', tool: 'Tool', 'not from a person': 'Not from a person', system: 'System',
}

export function fromText(from: StepFrom): string {
  if (from.kind === 'person' && from.name) return from.name
  return KIND_TEXT[from.kind] ?? from.kind
}

export interface TimelineOptions {
  path?: string
  cursor?: string | null
  order?: TimelineOrder
  search?: string
}

export function timelinePath(base: string, { path, cursor, search, order }: TimelineOptions): string {
  const params = new URLSearchParams()
  if (path) params.set('path', path)
  if (cursor) params.set('cursor', cursor)
  if (search?.trim()) params.set('search', search.trim())
  if (order === 'newest') params.set('order', order)
  const query = params.toString()
  return query ? `${base}?${query}` : base
}

export async function fetchTimelinePage(base: string, options: TimelineOptions): Promise<TimelinePage> {
  const response = await fetch(timelinePath(base, options), { headers: { Accept: 'application/json' }, credentials: 'same-origin' })
  const body = await response.json().catch(() => null)
  if (!response.ok || !Array.isArray(body?.steps)) {
    throw new Error(body?.error ?? `The timeline could not load (${response.status}).`)
  }
  return body as TimelinePage
}

export interface RawLine {
  line: string
  cut: boolean
}

export function linePath(base: string, step: Pick<TimelineStep, 'path' | 'version' | 'offset'>): string {
  const params = new URLSearchParams({ path: step.path, version: String(step.version), offset: String(step.offset) })
  return `${base}?${params}`
}

export async function fetchRawLine(base: string, step: Pick<TimelineStep, 'path' | 'version' | 'offset'>): Promise<RawLine> {
  const response = await fetch(linePath(base, step), { headers: { Accept: 'application/json' }, credentials: 'same-origin' })
  const body = await response.json().catch(() => null)
  if (!response.ok || typeof body?.line !== 'string') {
    throw new Error(body?.error ?? `The full line could not load (${response.status}).`)
  }
  return body as RawLine
}

export function rawLineText(line: string): string {
  try {
    return JSON.stringify(JSON.parse(line), null, 2)
  } catch {
    return line
  }
}

export type ToolItem = Extract<TimelineItem, { kind: 'tool' }>

export type ShownItem = TimelineItem | { kind: 'tools'; tools: ToolItem[] }

export const GROUP_FROM = 3

export function groupTools(items: TimelineItem[]): ShownItem[] {
  const shown: ShownItem[] = []
  let run: ToolItem[] = []
  const end = () => {
    if (run.length >= GROUP_FROM) shown.push({ kind: 'tools', tools: run })
    else shown.push(...run)
    run = []
  }
  for (const item of items) {
    if (item.kind === 'tool' && !item.subagent) {
      run.push(item)
      continue
    }
    end()
    shown.push(item)
  }
  end()
  return shown
}

const SUMMARY_KEYS = ['description', 'command', 'file_path', 'path', 'pattern', 'url', 'query', 'skill', 'prompt']

export function toolSummary(call: TimelineStep | null): string {
  if (!call) return ''
  let input: unknown = null
  try {
    input = JSON.parse(call.text)
  } catch {
  }
  if (input && typeof input === 'object' && !Array.isArray(input)) {
    for (const key of SUMMARY_KEYS) {
      const value = (input as Record<string, unknown>)[key]
      if (typeof value === 'string' && value.trim()) return oneLine(value)
    }
  }
  return oneLine(call.text)
}

export function toolCounts(tools: ToolItem[]): string {
  const counts = new Map<string, number>()
  for (const t of tools) {
    const name = (t.call ?? t.result)?.tool_name || 'Tool'
    counts.set(name, (counts.get(name) ?? 0) + 1)
  }
  return [...counts].map(([name, n]) => `${name} ${n}`).join(', ')
}

function oneLine(text: string): string {
  const line = text.replace(/\s+/g, ' ').trim()
  return line.length > 200 ? `${line.slice(0, 200)}…` : line
}

export interface TimelineShow {
  tools: boolean
  thinking: boolean
}

export const isThinking = (s: TimelineStep) => s.line.endsWith('/thinking')

export function showItems(items: TimelineItem[], show: TimelineShow, linked: string | null = null): TimelineItem[] {
  return items.filter(item => {
    if (item.kind === 'step') return show.thinking || !isThinking(item.step) || item.step.place === linked
    if (item.kind === 'tool') return show.tools || !!item.subagent
    return true
  })
}

export function inMainTranscript(step: Pick<TimelineStep, 'path'>): boolean {
  return !step.path.includes('/')
}

export interface SubagentBrief {
  description: string | null
  type: string | null
}

export function subagentBrief(call: TimelineStep | null): SubagentBrief {
  try {
    const input = JSON.parse(call?.text ?? '')
    const text = (v: unknown) => (typeof v === 'string' && v.trim() ? oneLine(v) : null)
    return { description: text(input?.description), type: text(input?.subagent_type) }
  } catch {
    return { description: null, type: null }
  }
}

export function spanText(first: string, last: string): string {
  const seconds = Math.max(0, Math.round((Date.parse(last) - Date.parse(first)) / 1000))
  if (seconds < 60) return `${seconds} s`
  const minutes = Math.round(seconds / 60)
  if (minutes < 60) return `${minutes} min`
  return `${Math.floor(minutes / 60)} h ${minutes % 60} min`
}

function tagText(text: string, name: string): string | undefined {
  return text.match(new RegExp(`<${name}>([\\s\\S]*?)</${name}>`))?.[1]?.trim()
}

export function messageText(text: string): string {
  const command = tagText(text, 'command-name')
  if (command !== undefined) {
    const args = tagText(text, 'command-args')
    return [command, args].filter(Boolean).join(' ')
  }
  const shell = tagText(text, 'bash-input')
  if (shell !== undefined) return `! ${shell}`
  const out = outputText(text)
  if (out !== null) return out
  if (tagText(text, 'local-command-caveat') !== undefined) return ''
  return text.replace(/<\/?system-reminder>/g, '').trim()
}

export function stripAnsi(text: string): string {
  return text
    .replace(/\u001b\][^\u0007\u001b]*(?:\u0007|\u001b\\)/g, '')
    .replace(/\u001b\[[0-?]*[ -/]*[@-~]/g, '')
    .replace(/\u001b[@-Z\\-_]/g, '')
}

export const isCommand = (s: TimelineStep) => s.text.includes('<command-name>') || s.text.includes('<bash-input>')

export function commandOutput(s: TimelineStep): string | null {
  return outputText(s.text)
}

function outputText(text: string): string | null {
  const local = tagText(text, 'local-command-stdout') ?? tagText(text, 'local-command-stderr')
  if (local !== undefined) return stripAnsi(local).trim()
  const stdout = tagText(text, 'bash-stdout')
  const stderr = tagText(text, 'bash-stderr')
  if (stdout === undefined && stderr === undefined) return null
  return [stdout, stderr].map(t => stripAnsi(t ?? '').trim()).filter(Boolean).join('\n')
}

const INPUT_BEFORE_COMMAND_MS = 10_000

function commandInputs(steps: TimelineStep[], linked: string | null): Set<string> {
  const inputs = new Set<string>()
  const words = (text: string) => text.replace(/\s+/g, ' ').trim()
  steps.forEach((s, i) => {
    if (s.place === linked || s.from.kind !== 'person' || isCommand(s) || commandOutput(s) !== null || !s.text.trim().startsWith('/')) return
    for (const next of steps.slice(i + 1)) {
      if (Date.parse(next.time) - Date.parse(s.time) > INPUT_BEFORE_COMMAND_MS) return
      if (isCommand(next)) {
        if (messageText(next.text) === words(s.text)) inputs.add(s.id)
        return
      }
      if (commandOutput(next) === null && (next.from.kind === 'person' || next.from.kind === 'agent' || next.from.kind === 'tool')) return
    }
  })
  return inputs
}

const COMPACTION_SUMMARY = 'This session is being continued from a previous conversation'

export const isCompactionSummary = (s: TimelineStep) => s.from.kind !== 'person' && s.text.startsWith(COMPACTION_SUMMARY)

export function compactionSummaryText(text: string): string {
  return text
    .replace(/<\/?system-reminder>/g, '')
    .replace(/<([a-z]+(?:-[a-z]+)+)>/g, (_, name: string) => {
      const words = name.replace(/-/g, ' ')
      return `\n\n**${words[0].toUpperCase()}${words.slice(1)}**\n\n`
    })
    .replace(/<\/[a-z]+(?:-[a-z]+)+>/g, '\n')
    .trim()
}
