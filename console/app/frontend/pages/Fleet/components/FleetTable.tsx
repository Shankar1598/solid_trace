import { useState, type ReactNode } from 'react'
import { Link } from '@inertiajs/react'
import { format } from 'date-fns'
import { MessageSquareText, SquareTerminal } from 'lucide-react'
import { StateDot, railClass } from '@/components/StateSignal'
import { Badge } from '@/components/ui/badge'
import { buttonVariants } from '@/components/ui/button'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { agentSessionPath, agoText, titleOf, whoText } from '@/lib/agentSessions'
import { activityOf, FLEET_GROUPS, groupRows, QUIET_AFTER_MS, restText, taskListText, type FleetGroup, type FleetRow } from '@/lib/fleet'
import { stateText, stateTone, type Tone } from '@/lib/runs'
import { cn } from '@/lib/utils'

const GROUP_TITLE: Record<FleetGroup, string> = { needs_you: 'Needs you', working: 'Working', quiet: 'Quiet' }

export const QUIET_SHOWN = 8

interface Props { slug: string; factoryOn: boolean; now: Date; stepsRead?: boolean }

export function FleetTable({ rows, runsRead = true, ...props }: Props & { rows: FleetRow[]; runsRead?: boolean }) {
  const groups = groupRows(rows, props.now, runsRead)
  const shown = FLEET_GROUPS.filter(group => groups[group].length > 0 || (group === 'needs_you' && props.factoryOn && runsRead))
  const [allQuiet, setAllQuiet] = useState(false)
  return (
    <div className="overflow-x-auto border">
      <Table aria-label="Fleet" className="table-fixed max-sm:block">
        <colgroup>
          <col className="w-[44%]" />
          <col />
          <col className="w-36 max-sm:w-0" />
        </colgroup>
        <TableHeader className="sr-only">
          <TableRow>
            <TableHead>Run or Agent session</TableHead>
            <TableHead>Current step</TableHead>
            <TableHead>Last activity</TableHead>
          </TableRow>
        </TableHeader>
        {shown.map(group => {
          const list = groups[group]
          const hidden = group === 'quiet' && !allQuiet ? Math.max(0, list.length - QUIET_SHOWN) : 0
          const visible = hidden > 0 ? list.slice(0, QUIET_SHOWN) : list
          return (
            <TableBody key={group} id={`fleet-${group}`} data-group={group} className="border-b last:border-0 max-sm:block">
              <TableRow className="border-0 bg-muted/40 hover:bg-muted/40 max-sm:block">
                <th scope="rowgroup" colSpan={3} className="px-4 py-2.5 text-left text-sm font-semibold max-sm:block">
                  <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span>{GROUP_TITLE[group]}</span>
                    <Badge variant={group === 'needs_you' && list.length > 0 ? 'warn' : 'count'}>{list.length}</Badge>
                    {list.length === 0 && <span className="font-normal text-muted-foreground">No agent waits on a person.</span>}
                  </span>
                </th>
              </TableRow>
              {visible.map(row => <Row key={`${row.kind}/${row.id}`} row={row} group={group} {...props} />)}
              {hidden > 0 && (
                <TableRow className="hover:bg-transparent max-sm:block">
                  <TableCell colSpan={3} className="px-4 py-2 max-sm:block">
                    <button
                      type="button"
                      onClick={() => setAllQuiet(true)}
                      className="text-sm text-muted-foreground underline-offset-2 hover:text-foreground hover:underline"
                      data-action="show-all-quiet"
                    >
                      Show {hidden.toLocaleString()} more
                    </button>
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          )
        })}
      </Table>
    </div>
  )
}

function toneOf(row: FleetRow, group: FleetGroup): Tone {
  if (group === 'needs_you') return 'warn'
  if (group === 'working') return 'info'
  return row.kind === 'run' ? stateTone(row.state) : 'neutral'
}

function Row({ row, group, slug, factoryOn, now, stepsRead = true }: Props & { row: FleetRow; group: FleetGroup }) {
  const needsYou = group === 'needs_you'
  // A step that was not read says nothing about how long the agent is silent.
  const silent = stepsRead && group === 'working' && now.getTime() - Date.parse(row.last) >= QUIET_AFTER_MS
  const tone = toneOf(row, group)
  const handle = row.kind === 'run' ? { 'data-run': row.id } : { 'data-session': row.id }
  if (needsYou) {
    return (
      <TableRow className={cn('bg-warning/5 hover:bg-warning/10 max-sm:block', railClass(tone))} {...handle}>
        <TableCell colSpan={2} className="py-4 pr-4 pl-5 align-top whitespace-normal break-words max-sm:block max-sm:pb-1">
          {row.kind === 'run' && row.question && (
            <p data-text="question" className="mb-2 max-w-[68ch] text-base leading-snug font-medium whitespace-pre-wrap">{row.question}</p>
          )}
          <Title row={row} slug={slug} quiet={false} strong={!(row.kind === 'run' && row.question)} />
          <Who row={row} slug={slug} factoryOn={factoryOn} group={group} />
          <Tasks row={row} group={group} now={now} />
        </TableCell>
        <TableCell className="py-4 pr-4 align-top max-sm:block max-sm:pt-1 max-sm:pl-5" data-cell="last">
          <div className="flex flex-col items-end gap-2 max-sm:flex-row max-sm:items-center max-sm:justify-between">
            <Age last={row.last} now={now} silent={silent} />
            <Link
              href={row.kind === 'run' ? `/${slug}/runs/${row.id}` : agentSessionPath(slug, row.id)}
              className={buttonVariants({ variant: 'outline', size: 'sm' })}
            >
              {row.kind === 'run' ? 'Open the Run' : 'Open the session'}
            </Link>
          </div>
        </TableCell>
      </TableRow>
    )
  }
  const quiet = group === 'quiet'
  return (
    <TableRow className={cn('max-sm:block', railClass(quiet ? 'neutral' : tone), quiet ? 'sm:[&>td]:py-2' : 'sm:[&>td]:py-3')} {...handle}>
      <TableCell className="pl-5 align-top whitespace-normal break-words max-sm:block max-sm:pt-2.5 max-sm:pb-0.5">
        <div className="flex items-baseline gap-2.5">
          <StateDot tone={tone} live={group === 'working'} className="relative top-[-1px] self-center" />
          <div className="min-w-0 flex-1">
            <Title row={row} slug={slug} quiet={quiet} strong={false} />
            <Who row={row} slug={slug} factoryOn={factoryOn} group={group} />
          </div>
        </div>
      </TableCell>
      <TableCell data-cell="step" className={cn('align-top whitespace-normal break-words max-sm:block max-sm:py-0.5 max-sm:pl-[2.125rem]', quiet && 'text-muted-foreground')}>
        {group === 'working' ? <Activity row={row} stepsRead={stepsRead} /> : <AtRest row={row} />}
        <Tasks row={row} group={group} now={now} />
        <div className="mt-1 text-xs sm:hidden"><Age last={row.last} now={now} silent={silent} /></div>
      </TableCell>
      <TableCell className="pr-4 text-right align-top text-xs whitespace-nowrap max-sm:hidden" data-cell="last"><Age last={row.last} now={now} silent={silent} /></TableCell>
    </TableRow>
  )
}

function Age({ last, now, silent }: { last: string; now: Date; silent: boolean }) {
  return (
    <time dateTime={last} title={format(new Date(last), 'MMM d, HH:mm:ss')} className={cn('text-xs tabular-nums text-muted-foreground', silent && 'text-warning')}>
      {agoText(last, now)}
    </time>
  )
}

function Title({ row, slug, quiet, strong }: { row: FleetRow; slug: string; quiet: boolean; strong: boolean }) {
  const { text, untitled } = row.kind === 'run' ? { text: row.title || 'No title', untitled: !row.title } : titleOf(row)
  return (
    <Link
      href={row.kind === 'run' ? `/${slug}/runs/${row.id}` : agentSessionPath(slug, row.id)}
      className={cn('block leading-snug underline-offset-2 hover:underline', quiet ? 'font-normal' : 'font-medium', strong && 'text-base')}
    >
      {untitled ? <span className="font-normal text-muted-foreground">{text}</span> : text}
    </Link>
  )
}

function Who({ row, slug, factoryOn, group }: { row: FleetRow; slug: string; factoryOn: boolean; group: FleetGroup }) {
  const href = row.run ? (factoryOn ? `/${slug}/runs/${row.run.id}` : null) : row.person && `/${slug}/agent_sessions?person=${row.person.id}`
  const text = row.run ? (row.run.project ? `Run in ${row.run.project}` : 'Run') : whoText(row)
  const repository = `${row.repository}${row.folder && `/${row.folder}`}`
  const short = repository.split('/').slice(2).join('/') || repository
  return (
    <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
      <span title={row.run ? whoText(row) : undefined}>{href ? <Link href={href} className="underline-offset-2 hover:text-foreground hover:underline">{text}</Link> : text}</span>
      {short !== row.run?.project && <span className="break-all text-muted-foreground/80" title={repository}>{short}</span>}
      {row.kind === 'run' && group === 'quiet' && <Badge variant={stateTone(row.state)}>{stateText(row.state)}</Badge>}
      {row.kind === 'run' && row.reason && group !== 'working' && <span>{row.reason}</span>}
    </div>
  )
}

function Activity({ row, stepsRead }: { row: FleetRow; stepsRead: boolean }) {
  const activity = activityOf(row.current_step)
  const message = row.current_step?.person_message
  return (
    <>
      {activity
        ? (
          <div className="flex items-start gap-2">
            {activity.name === 'tool-call'
              ? <SquareTerminal className="mt-0.5 size-3.5 shrink-0 text-info" aria-hidden />
              : <MessageSquareText className="mt-0.5 size-3.5 shrink-0 text-info" aria-hidden />}
            <Text name={activity.name} className="line-clamp-2 min-w-0">{activity.text}</Text>
          </div>
        )
        : stepsRead && <span className="text-muted-foreground">No step yet</span>}
      {message && message.trim() !== row.title?.trim() && (
        <Text name="person-message" className="mt-1 line-clamp-1 pl-5.5 text-xs text-muted-foreground">Last message: {message}</Text>
      )}
    </>
  )
}

function AtRest({ row }: { row: FleetRow }) {
  const rest = restText(row.current_step)
  const last = rest ? row.current_step?.agent_text : activityOf(row.current_step)?.text
  return (
    <div className="line-clamp-1 text-sm">
      {rest && <span data-text="last-line" className="mr-2 text-xs text-muted-foreground/80">{rest}</span>}
      {last && <span data-text="last-text" title={last}>{last}</span>}
    </div>
  )
}

function Tasks({ row, group, now }: { row: FleetRow; group: FleetGroup; now: Date }) {
  const text = taskListText(row, group, now)
  if (!text) return null
  return (
    <div data-text="task-list" className="mt-1 flex flex-wrap gap-x-2 text-xs text-muted-foreground">
      <span>{text.counts}</span>
      {text.current && (
        <span className="flex max-w-full min-w-0 gap-x-2">
          <span className="truncate text-foreground/80" title={text.current.title}>{text.current.title}</span>
          <span className="shrink-0">{text.current.span}</span>
        </span>
      )}
    </div>
  )
}

function Text({ name, className, children }: { name: string; className?: string; children: ReactNode }) {
  return <div data-text={name} className={className}>{children}</div>
}
