import { Link, router, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import { AlertTriangle, Bot, ChevronDown, ChevronRight, Copy, Link as LinkIcon, User, Wrench } from 'lucide-react'
import { createContext, useContext, useEffect, useState } from 'react'
import { AgentSessionSearch } from '@/components/AgentSessionSearch'
import { copyText } from '@/components/copyText'
import { ArtifactList } from '@/components/ArtifactList'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { Markdown } from '@/components/Markdown'
import { PageHeader } from '@/components/PageHeader'
import { Panel } from '@/components/Panel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Segmented } from '@/components/ui/segmented'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { costText, modelText, resumeCommand, resumeText, titleOf, tokensText, totalTokens, whoText, type AgentSessionRow } from '@/lib/agentSessions'
import {
  addPage,
  commandOutput,
  compactionSummaryText,
  fetchRawLine,
  fetchTimelinePage,
  fromText,
  groupTools,
  inMainTranscript,
  inOrder,
  isCommand,
  isCompactionSummary,
  isThinking,
  messageText,
  rawLineText,
  showItems,
  spanText,
  subagentBrief,
  timelineItems,
  toolCounts,
  toolSummary,
  type RawLine,
  type ShownItem,
  type ToolItem,
  type TimelineOrder,
  type TimelinePage,
  type TimelineShow,
  type TimelineStep,
  type TimelineSubagent,
} from '@/lib/agentSessionTimeline'
import type { Artifact } from '@/lib/artifacts'
import { sessionRecordPath, type SessionReviewRecord } from '@/lib/reviewRecords'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'

interface AgentSessionProps {
  event_store: { available: boolean; error?: string }
  agent_session: AgentSessionRow | null
  subagents: TimelineSubagent[]
  steps: TimelineStep[]
  next_cursor: string | null
  cost_label: string
  resume_warning: string | null
  list_path: string
  timeline_path: string
  line_path: string
  parent_path: string | null
  review_record: SessionReviewRecord | null
  review_record_known: boolean
  artifacts: Artifact[]
  linked_step: string | null
}

const LinePath = createContext('')

const Show = createContext<TimelineShow>({ tools: true, thinking: true })

const Order = createContext<TimelineOrder>('oldest')

const InSubagent = createContext(false)

const LinkedStep = createContext<string | null>(null)

const SHOW_KEY = 'solid-trace.agent-session.show'

type Choices = TimelineShow & { order: TimelineOrder }

const ORDERS = [
  { value: 'oldest' as const, label: 'Oldest first' },
  { value: 'newest' as const, label: 'Newest first' },
]

function readChoices(): Choices {
  try {
    const saved = JSON.parse(localStorage.getItem(SHOW_KEY) ?? '{}')
    return { tools: saved.tools !== false, thinking: saved.thinking !== false, order: saved.order === 'newest' ? 'newest' : 'oldest' }
  } catch {
    return { tools: true, thinking: true, order: 'oldest' }
  }
}

function saveChoices(choices: Choices) {
  try {
    localStorage.setItem(SHOW_KEY, JSON.stringify(choices))
  } catch {
  }
}

export default function AgentSessionShow({ agent_session: view }: { agent_session: AgentSessionProps }) {
  const session = view.agent_session
  const title = session && titleOf(session)
  const [search, setSearch] = useState<string | null>(null)
  const [choices, setChoices] = useState(readChoices)
  const [artifact, setArtifact] = useState<string | null>(null)
  const linked = view.linked_step
  const fromStart = usePage().url.split('?')[0]
  const order = linked ? 'oldest' : choices.order
  useEffect(() => { if (linked) document.querySelector('[data-linked]')?.scrollIntoView({ block: 'center' }) }, [])
  const show: TimelineShow = { tools: choices.tools, thinking: choices.thinking }
  const change = (next: Partial<Choices>) => {
    const all = { ...choices, ...next }
    setChoices(all)
    saveChoices(all)
  }
  return (
    <LinePath.Provider value={view.line_path}>
    <DashboardLayout>
      <PageHeader
        breadcrumbs={[{ label: 'Agent sessions', href: view.list_path }, { label: title ? title.text : 'Agent session' }]}
        title={!title ? 'Agent session' : title.untitled
          ? <span className="font-mono text-muted-foreground" data-title="untitled">{title.text}</span>
          : <span data-title>{title.text}</span>}
        tabTitle={title && !title.untitled ? title.text : 'Agent session'}
        badge={session?.flags.map(flag => <Badge key={flag} variant="warn">{flag}</Badge>)}
        description={session && <Byline session={session} />}
      />
      {!view.event_store.available && (
        <Card className="border-destructive/40" data-notice="event-store-error">
          <CardContent className="flex items-start gap-2 py-4 text-sm text-destructive">
            <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
            {view.event_store.error}
          </CardContent>
        </Card>
      )}
      {session && (
        <div className="space-y-4">
          {view.resume_warning && (
            <div className="flex items-start gap-2 border border-warning/40 bg-warning/10 px-3 py-2 text-sm text-warning" data-notice="resume-warning">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" aria-hidden />
              {view.resume_warning}
            </div>
          )}
          <div className="flex flex-col gap-4 xl:grid xl:grid-cols-[minmax(0,1fr)_22rem] xl:items-start">
          <aside className="min-w-0 space-y-4 xl:sticky xl:top-4 xl:col-start-2 xl:row-start-1">
            <Header session={session} costLabel={view.cost_label} parentPath={view.parent_path} record={view.review_record_known ? view.review_record : undefined} />
            <Resume session={session} />
          </aside>
          <div className="min-w-0 space-y-4 xl:col-start-1 xl:row-start-1">
          <ArtifactList files={view.artifacts} openId={artifact} onOpenChange={setArtifact} />
          <AgentSessionSearch
            label="Search this Agent session"
            placeholder="Search the steps of this Agent session…"
            onSearch={setSearch}
            onClear={() => setSearch(null)}
            active={search !== null}
          />
          {search === null
            ? (
              <Order.Provider value={order}>
              <Show.Provider value={show}>
              <LinkedStep.Provider value={linked}>
                <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-xs" data-section="timeline-show">
                  <Segmented label="Order of the steps" value={order} options={ORDERS} onChange={next => {
                    change({ order: next })
                    if (linked) router.visit(fromStart)
                  }} />
                  <Toggle id="show-tools" label="Show tool calls" checked={show.tools} onChange={tools => change({ tools })} />
                  <Toggle id="show-thinking" label="Show agent thinking" checked={show.thinking} onChange={thinking => change({ thinking })} />
                </div>
                {linked && (
                  <p className="text-sm text-muted-foreground" data-notice="linked-step">
                    The timeline starts at a linked message. <Link href={fromStart} className="underline underline-offset-2">Show from the start</Link>
                  </p>
                )}
                <Transcript key={order} base={view.timeline_path} subagents={view.subagents}
                  first={order === 'oldest' ? { steps: view.steps, next_cursor: view.next_cursor } : null} />
              </LinkedStep.Provider>
              </Show.Provider>
              </Order.Provider>
            )
            : <SearchResults key={`${search}/${choices.order}`} base={view.timeline_path} search={search} order={choices.order} />}
          </div>
          </div>
        </div>
      )}
    </DashboardLayout>
    </LinePath.Provider>
  )
}

function Toggle({ id, label, checked, onChange }: { id: string; label: string; checked: boolean; onChange: (checked: boolean) => void }) {
  return (
    <div className="flex items-center gap-2">
      <Switch id={id} checked={checked} onCheckedChange={onChange} />
      <label htmlFor={id} className="cursor-pointer select-none">{label}</label>
    </div>
  )
}

function SearchResults({ base, search, order }: { base: string; search: string; order: TimelineOrder }) {
  const [steps, setSteps] = useState<TimelineStep[] | null>(null)
  const [cursor, setCursor] = useState<string | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const load = async (after: string | null) => {
    setLoading(true)
    setError(null)
    try {
      const page = await fetchTimelinePage(base, { search, cursor: after, order })
      setSteps(current => [...(after ? current ?? [] : []), ...page.steps])
      setCursor(page.next_cursor)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => { void load(null) }, [])
  return (
    <div className="space-y-2" data-section="search-results">
      {steps === null && !error && <p className="text-xs text-muted-foreground">Searching…</p>}
      {steps?.length === 0 && <p className="text-sm text-muted-foreground">No steps have “{search}”.</p>}
      {steps?.map(step => <Message key={step.id} step={step} />)}
      {error && <p className="text-sm text-destructive">{error}</p>}
      {cursor !== null && (
        <Button variant="outline" size="sm" onClick={() => load(cursor)} disabled={loading}>
          {loading ? 'Loading…' : 'Load more steps'}
        </Button>
      )}
    </div>
  )
}

function Byline({ session }: { session: AgentSessionRow }) {
  const Who = session.run ? Bot : User
  return (
    <span className="mt-1 flex flex-wrap items-center gap-x-4 gap-y-1">
      <span className="inline-flex items-center gap-1.5 text-foreground/85">
        <Who className="size-3.5" aria-hidden />
        <span className={cn(session.run && 'font-mono text-xs')}>{whoText(session)}</span>
      </span>
      <span className="font-mono text-xs">{session.repository}{session.folder && `/${session.folder}`}</span>
      <span className="font-mono text-xs text-muted-foreground/80">{session.id}</span>
    </span>
  )
}

const TOKEN_PARTS = [
  { key: 'input_tokens', label: 'input', swatch: 'bg-[var(--chart-1)]' },
  { key: 'output_tokens', label: 'output', swatch: 'bg-[var(--chart-3)]' },
  { key: 'cache_read_tokens', label: 'cache read', swatch: 'bg-[var(--chart-7)]' },
  { key: 'cache_write_tokens', label: 'cache write', swatch: 'bg-[var(--chart-4)]' },
] as const

function Header({ session, costLabel, parentPath, record }: {
  session: AgentSessionRow
  costLabel: string
  parentPath: string | null
  record: SessionReviewRecord | null | undefined
}) {
  const model = modelText(session.model, undefined)
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const tokens = totalTokens(session)
  const facts: [string, React.ReactNode][] = [
    [session.run ? 'Run' : 'Person', whoText(session)],
    ['Repository', <span className="font-mono text-xs">{session.repository}</span>],
    ...(session.folder ? [['Folder', <span className="font-mono text-xs">{session.folder}</span>] as [string, React.ReactNode]] : []),
    ...(parentPath ? [['Parent', <Link href={parentPath} className="font-mono text-xs underline underline-offset-2">{session.parent_session_id}</Link>] as [string, React.ReactNode]] : []),
    ['Model', model ? <span className="font-mono text-xs">{model}</span> : <None text="Not known" />],
    ['Effort', session.effort ? <span className="font-mono text-xs">{session.effort}</span> : <None text="Not known" />],
    ['Started', timeText(session.first)],
    ['Last activity', <span>{timeText(session.last)} <span className="text-xs text-muted-foreground">({spanText(session.first, session.last)})</span></span>],
    ['Tokens', tokens === 0 ? <None text="No tokens" /> : (
      <div className="space-y-1.5">
        <span className="font-mono text-sm font-medium tabular-nums">{tokens.toLocaleString()}</span>
        <div aria-hidden className="flex h-1.5 w-full gap-px overflow-hidden">
          {TOKEN_PARTS.map(p => session[p.key] > 0 && <span key={p.key} className={p.swatch} style={{ flexGrow: session[p.key] }} />)}
        </div>
        <ul className="grid grid-cols-2 gap-x-3 text-xs text-muted-foreground">
          {TOKEN_PARTS.map(p => (
            <li key={p.key} className="flex items-center gap-1.5">
              <span aria-hidden className={cn('size-2 shrink-0', p.swatch)} />
              <span className="font-mono tabular-nums text-foreground/85">{session[p.key].toLocaleString()}</span> {p.label}
            </li>
          ))}
        </ul>
      </div>
    )],
    ['Estimated cost', <span>{session.cost_usd === null ? <span className="text-muted-foreground">{costText(null)}</span> : <span className="font-mono text-xs">{costText(session.cost_usd)}</span>} <span className="text-xs text-muted-foreground">({costLabel})</span></span>],
    ['Review record', record === undefined ? <None text="Not known" /> : record
      ? (
        <span>
          <Link href={sessionRecordPath(slug, record)} aria-label={`Review record, round ${record.round}`} className="underline underline-offset-2" data-review-record-link>
            Round {record.round}
          </Link>
          {' '}<span className="font-mono text-xs break-all text-muted-foreground">{record.pr || 'No PR'}</span>
        </span>
      )
      : <None />],
  ]
  return (
    <Panel title="Facts" data-section="agent-session-header">
      <div className="space-y-2.5 px-4 py-3 text-sm">
        {facts.map(([label, value]) => (
          <div key={label} className="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-3">
            <div className="pt-px text-xs text-muted-foreground">{label}</div>
            <div className="break-words">{value}</div>
          </div>
        ))}
      </div>
    </Panel>
  )
}

function Resume({ session }: { session: AgentSessionRow }) {
  const command = resumeCommand(session.id)
  return (
    <Panel title="Resume on another machine" data-section="resume">
      <div className="space-y-2.5 px-4 py-3">
        <p className="text-xs leading-relaxed text-muted-foreground">{resumeText}</p>
        <div className="flex items-start gap-1 border bg-muted/40">
          <code className="min-w-0 flex-1 px-3 py-2 font-mono text-xs leading-5 break-all" data-command="resume">{command}</code>
          <Button variant="ghost" size="icon-sm" className="m-1" onClick={() => copyText(command, 'Resume command')} aria-label="Copy the resume command">
            <Copy className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>
    </Panel>
  )
}

function None({ text = 'None' }: { text?: string }) {
  return <span className="text-muted-foreground">{text}</span>
}

function Transcript({ base, path, subagents, first }: { base: string; path?: string; subagents: TimelineSubagent[]; first: TimelinePage | null }) {
  const order = useContext(Order)
  const [steps, setSteps] = useState(() => (first ? addPage([], first.steps, order) : []))
  const [cursor, setCursor] = useState(first ? first.next_cursor : null)
  const [loaded, setLoaded] = useState(first !== null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const load = async (after: string | null) => {
    setLoading(true)
    setError(null)
    try {
      const page = await fetchTimelinePage(base, { path, cursor: after, order })
      setSteps(current => addPage(after ? current : [], page.steps, order))
      setCursor(page.next_cursor)
      setLoaded(true)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
    }
  }
  useEffect(() => { if (!first) void load(null) }, [])
  const show = useContext(Show)
  const linked = useContext(LinkedStep)
  const items = showItems(timelineItems(steps, path ? subagents.filter(s => s.tool_use_id) : subagents, cursor === null, order, path ? null : linked), show, linked)
  return (
    <div className="space-y-2" data-transcript={path ?? 'main'} data-order={order}>
      {!loaded && !error && (
        <div role="status" aria-label="Loading the steps" className="space-y-2">
          <Skeleton className="h-14" />
          <Skeleton className="h-6 w-2/3" />
          <Skeleton className="h-14" />
        </div>
      )}
      {loaded && items.length === 0 && <p className="text-sm text-muted-foreground">{steps.length === 0 ? 'No steps.' : 'No steps to show. Turn on tool calls or agent thinking above.'}</p>}
      {inOrder(groupTools(items), order).map(item => <Item key={itemKey(item)} item={item} base={base} subagents={subagents} />)}
      {error && <p className="text-sm text-destructive">{error}</p>}
      {cursor !== null && (
        <Button variant="outline" size="sm" onClick={() => load(cursor)} disabled={loading}>
          {loading ? 'Loading…' : order === 'oldest' ? 'Load more steps' : 'Load earlier steps'}
        </Button>
      )}
    </div>
  )
}

function itemKey(item: ShownItem): string {
  if (item.kind === 'step') return item.step.id
  if (item.kind === 'subagent') return item.subagent.path
  if (item.kind === 'tools') return `tools-${itemKey(item.tools[0])}`
  return (item.call ?? item.result)!.id
}

function Item({ item, base, subagents }: { item: ShownItem; base: string; subagents: TimelineSubagent[] }) {
  if (item.kind === 'subagent') return <Subagent subagent={item.subagent} base={base} subagents={subagents} />
  if (item.kind === 'step') return <Message step={item.step} output={item.output} />
  if (item.kind === 'tools') return <ToolGroup tools={item.tools} base={base} subagents={subagents} />
  return <ToolCall tool={item} base={base} subagents={subagents} />
}

const FOLD = 'flex w-full min-w-0 items-center gap-2 px-3 py-1 text-left text-xs text-muted-foreground outline-none hover:bg-muted/40 hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring'

function Fold({ open }: { open: boolean }) {
  return open
    ? <ChevronDown className="h-3.5 w-3.5 shrink-0" aria-hidden />
    : <ChevronRight className="h-3.5 w-3.5 shrink-0" aria-hidden />
}

function ToolGroup({ tools, base, subagents }: { tools: ToolItem[]; base: string; subagents: TimelineSubagent[] }) {
  const [open, setOpen] = useState(false)
  const first = (tools[0].call ?? tools[0].result)!
  const lastTool = tools[tools.length - 1]
  const last = (lastTool.result ?? lastTool.call)!
  const failed = tools.filter(t => t.result?.level === 'error').length
  return (
    <div data-tool-group className={open ? 'border' : undefined}>
      <button type="button" className={FOLD} onClick={() => setOpen(!open)} aria-expanded={open}>
        <Fold open={open} />
        <Wrench className="h-3.5 w-3.5 shrink-0" aria-hidden />
        <span className="shrink-0 font-medium text-foreground">{tools.length} tool calls</span>
        <span className="min-w-0 flex-1 truncate">{toolCounts(tools)}</span>
        {failed > 0 && <Badge variant="error">{failed} failed</Badge>}
        <span className="shrink-0 font-mono max-sm:hidden">{clock(first.time)}–{clock(last.time)}</span>
      </button>
      {open && (
        <div className="ml-4 border-l pb-1">
          {tools.map(tool => <ToolCall key={itemKey(tool)} tool={tool} base={base} subagents={subagents} />)}
        </div>
      )}
    </div>
  )
}

function ToolCall({ tool, base, subagents }: { tool: ToolItem; base: string; subagents: TimelineSubagent[] }) {
  const [open, setOpen] = useState(false)
  const { call, result, subagent } = tool
  if (subagent) {
    return (
      <div data-step="tool" data-tool={(call ?? result)!.tool_name}>
        <Subagent subagent={subagent} base={base} subagents={subagents} started={tool} />
      </div>
    )
  }
  const step = (call ?? result)!
  const failed = result?.level === 'error'
  const summary = toolSummary(call)
  return (
    <div data-step="tool" data-tool={step.tool_name} className={open ? 'border' : undefined}>
      <button type="button" className={FOLD} onClick={() => setOpen(!open)} aria-expanded={open}>
        <Fold open={open} />
        <Wrench className="h-3.5 w-3.5 shrink-0" aria-hidden />
        <span className="shrink-0 font-medium text-foreground">{step.tool_name || 'Tool'}</span>
        <span className="min-w-0 flex-1 truncate">{summary}</span>
        {failed && <Badge variant="error">error</Badge>}
        {!result && <span className="shrink-0">no output yet</span>}
        <span className="shrink-0 font-mono max-sm:hidden">{clock(step.time)}</span>
        {step.tokens && <span className="shrink-0 font-mono max-md:hidden">{stepTokensText(step)}</span>}
      </button>
      {open && (
        <div className="space-y-2 px-3 pb-3">
          {call && <Value label="Input" step={call} />}
          {result && <Value label="Output" step={result} error={failed} />}
          {!result && <p className="text-xs text-muted-foreground">No output yet.</p>}
        </div>
      )}
    </div>
  )
}

function Message({ step, output }: { step: TimelineStep; output?: TimelineStep }) {
  const inSubagent = useContext(InSubagent)
  const linked = useContext(LinkedStep) === step.place || undefined
  const ring = linked ? ' ring-2 ring-primary' : ''
  const kind = step.from.kind
  const text = messageText(step.text)
  if (!text) return null
  const title = (
    <StepTitle step={step} label={fromText(step.from)} subagentBadge={!inSubagent} link={inMainTranscript(step) ? step.place : undefined}
      icon={kind === 'agent' ? <Bot className="h-3.5 w-3.5" aria-hidden /> : null} />
  )
  if (kind === 'person') {
    const command = isCommand(step)
    return (
      <div className={`border border-l-4 border-primary/40 border-l-primary bg-primary/10${ring}`} data-step={kind} data-linked={linked} data-command={command || undefined}>
        {title}
        <div className="px-3 pb-3">
          {command ? <pre className="max-w-full whitespace-pre-wrap break-words font-mono text-sm">{text}</pre> : <Text step={step} text={text} />}
          {output && <CommandOutput step={output} />}
        </div>
      </div>
    )
  }
  if (kind === 'agent' && isThinking(step)) {
    return (
      <div className={`ml-3 border-l-2 border-muted-foreground/30 text-muted-foreground${ring}`} data-step={kind} data-linked={linked} data-thinking>
        {title}
        <div className="px-3 pb-1"><Text step={step} text={text} markdown /></div>
      </div>
    )
  }
  if (kind === 'agent') {
    return (
      <div className={`border${ring}`} data-step={kind} data-linked={linked}>
        {title}
        <div className="px-3 pb-3"><Text step={step} text={text} markdown /></div>
      </div>
    )
  }
  if (isCompactionSummary(step)) return <CompactionSummary step={step} />
  return (
    <div className={`border border-dashed text-muted-foreground${ring}`} data-step={kind} data-linked={linked}>
      {title}
      <div className="px-3 pb-2"><Text step={step} text={text} short={300} /></div>
    </div>
  )
}

function CommandOutput({ step }: { step: TimelineStep }) {
  const error = step.text.includes('<local-command-stderr>')
  return (
    <div className="mt-1 flex gap-2 font-mono text-xs text-muted-foreground" data-command-output title={`Claude Code's output, ${clock(step.time)}`}>
      <span aria-hidden className="select-none">⎿</span>
      <div className={`min-w-0 flex-1 ${error ? 'text-destructive' : ''}`}>
        <Text step={step} text={commandOutput(step) ?? ''} short={300} />
      </div>
    </div>
  )
}

function CompactionSummary({ step }: { step: TimelineStep }) {
  const [open, setOpen] = useState(false)
  return (
    <div className={open ? 'border border-dashed' : undefined} data-step={step.from.kind} data-compaction-summary>
      <button type="button" className={FOLD} onClick={() => setOpen(!open)} aria-expanded={open}>
        <Fold open={open} />
        <span className="shrink-0 font-medium text-foreground">Compaction summary</span>
        <span className="min-w-0 flex-1 truncate">{fromText(step.from)}</span>
        <span className="shrink-0 font-mono max-sm:hidden">{clock(step.time)}</span>
      </button>
      {open && (
        <div className="px-3 pb-3 text-muted-foreground">
          <Text step={step} text={compactionSummaryText(step.text)} markdown />
        </div>
      )}
    </div>
  )
}

function StepTitle({ step, label, icon, subagentBadge = true, link }: {
  step: TimelineStep; label: string; icon: React.ReactNode; subagentBadge?: boolean; link?: string
}) {
  const model = modelText(step.model, step.effort)
  return (
    <div className="flex flex-wrap items-center gap-2 px-3 py-1.5 text-xs">
      {icon}
      <span className="font-medium">{label}</span>
      {isThinking(step) && <Badge>thinking</Badge>}
      {subagentBadge && step.path.includes('subagents/') && <Badge>subagent {step.path.split('/').pop()?.replace(/^agent-|\.jsonl$/g, '')}</Badge>}
      <span className="font-mono text-muted-foreground">{clock(step.time)}</span>
      {model && <span className="font-mono text-muted-foreground max-md:hidden" data-model>{model}</span>}
      {model && step.tokens && <span className="text-muted-foreground max-md:hidden" aria-hidden>·</span>}
      {step.tokens && (
        <span className="font-mono text-muted-foreground" title={`${step.tokens.input} input, ${step.tokens.output} output, ${step.tokens.cache_read} cache read, ${step.tokens.cache_write} cache write`}>
          {stepTokensText(step)}
        </span>
      )}
      {link && (
        <Button variant="ghost" size="icon-xs" className="ml-auto" aria-label="Copy link to this message" title="Copy link to this message"
          onClick={() => copyText(`${location.origin}${location.pathname}?step=${encodeURIComponent(link)}`, 'Link')}>
          <LinkIcon aria-hidden />
        </Button>
      )}
    </div>
  )
}

function Value({ label, step, error = false }: { label: string; step: TimelineStep; error?: boolean }) {
  return (
    <div>
      <div className="mb-1 flex items-center gap-2 text-xs text-muted-foreground">{label}{error && <Badge variant="error">error</Badge>}</div>
      <Text step={step} mono />
    </div>
  )
}

const SHORT = 1200

function Text({ step, mono = false, markdown = false, text: shownText, short = SHORT }: {
  step: TimelineStep
  mono?: boolean
  markdown?: boolean
  text?: string
  short?: number
}) {
  const linePath = useContext(LinePath)
  const [open, setOpen] = useState(false)
  const [full, setFull] = useState<RawLine | null>(null)
  const [showFull, setShowFull] = useState(false)
  const [loadingFull, setLoadingFull] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const body = shownText ?? step.text
  const long = body.length > short
  const text = long && !open ? `${body.slice(0, short)}…` : body
  const toggleFull = async () => {
    if (showFull || full) {
      setShowFull(!showFull)
      return
    }
    setLoadingFull(true)
    setError(null)
    try {
      setFull(await fetchRawLine(linePath, step))
      setShowFull(true)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoadingFull(false)
    }
  }
  return (
    <div>
      {showFull && full
        ? (
          <div data-raw-line>
            <div className="mb-1 text-xs text-muted-foreground">
              The raw line, redacted{full.cut ? '. The record does not hold all of it.' : '.'}
            </div>
            <pre className="max-h-[60vh] max-w-full overflow-auto whitespace-pre-wrap break-words bg-muted/40 p-2 font-mono text-xs">{rawLineText(full.line)}</pre>
          </div>
        )
        : markdown
          ? <Markdown text={text} className="max-w-full text-sm" />
          : <pre className={`max-w-full whitespace-pre-wrap break-words text-sm ${mono ? 'bg-muted/40 p-2 font-mono text-xs' : 'font-sans'}`}>{text}</pre>}
      <div className="mt-1 flex flex-wrap items-center gap-2">
        {long && !showFull && (
          <button type="button" className="text-xs underline underline-offset-2" onClick={() => setOpen(!open)}>
            {open ? 'Show less' : 'Show more'}
          </button>
        )}
        {step.cut && <Badge variant="warn" title="The text was cut at the Log limits. The raw line has all of it.">cut</Badge>}
        {step.cut && (
          <button type="button" className="text-xs underline underline-offset-2" onClick={toggleFull} disabled={loadingFull}>
            {loadingFull ? 'Loading…' : showFull ? 'Show the step' : 'Show full'}
          </button>
        )}
        {error && <span className="text-xs text-destructive">{error}</span>}
      </div>
    </div>
  )
}

function Subagent({ subagent, base, subagents, started }: {
  subagent: TimelineSubagent
  base: string
  subagents: TimelineSubagent[]
  started?: ToolItem
}) {
  const brief = subagentBrief(started?.call ?? null)
  const show = useContext(Show)
  const order = useContext(Order)
  const [open, setOpen] = useState(false)
  return (
    <div className="border-l-2 border-primary/40 pl-3" data-subagent={subagent.agent_id}>
      <button
        type="button"
        className="flex w-full min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 py-1 text-left text-xs outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring"
        onClick={() => setOpen(!open)}
        aria-expanded={open}
        title={`Subagent ${subagent.agent_id}`}
      >
        <Fold open={open} />
        <Bot className="h-3.5 w-3.5 shrink-0" aria-hidden />
        <span className="font-medium">Subagent{brief.description ? `: ${brief.description}` : ` ${subagent.agent_id}`}</span>
        <span className="font-mono text-muted-foreground">
          {brief.type && `${brief.type}, `}{clock(subagent.first)}–{clock(subagent.last)}, {spanText(subagent.first, subagent.last)}
        </span>
      </button>
      {open && started && show.tools && <ToolCall tool={{ ...started, subagent: null }} base={base} subagents={subagents} />}
      {open && (
        <InSubagent.Provider value>
          <Transcript key={order} base={base} path={subagent.path} subagents={subagents} first={null} />
        </InSubagent.Provider>
      )}
    </div>
  )
}

function stepTokensText(step: TimelineStep): string {
  const t = step.tokens!
  return `${tokensText(t.input + t.output + t.cache_read + t.cache_write)} tokens · ${costText(step.cost_usd)}`
}

function clock(time: string): string {
  return format(new Date(time), 'HH:mm:ss')
}

function timeText(time: string): string {
  return format(new Date(time), 'MMM d, HH:mm:ss')
}
