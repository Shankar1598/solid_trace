import type { ReactNode } from 'react'
import { Link } from '@inertiajs/react'
import { format } from 'date-fns'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { agentSessionPath, agoText, titleOf, whoText } from '@/lib/agentSessions'
import { activityOf, FLEET_GROUPS, groupRows, QUIET_AFTER_MS, restText, taskListText, type FleetGroup, type FleetRow } from '@/lib/fleet'
import { stateText, stateTone } from '@/lib/runs'
import { cn } from '@/lib/utils'

const GROUP_TITLE: Record<FleetGroup, string> = { needs_you: 'Needs you', working: 'Working', quiet: 'Quiet' }

interface Props { slug: string; factoryOn: boolean; now: Date }

/**
 * The rows of the Fleet page, in groups by what a person does with them.
 * Each text of an agent or a person is plain text.
 */
export function FleetTable({ rows, ...props }: Props & { rows: FleetRow[] }) {
  const groups = groupRows(rows, props.now)
  // Only a Run can wait on a person, so the group is there only with the Factory.
  const shown = FLEET_GROUPS.filter(group => groups[group].length > 0 || (group === 'needs_you' && props.factoryOn))
  return (
    <div className="overflow-x-auto border">
      <Table aria-label="Fleet" className="table-fixed max-sm:block">
        <colgroup>
          <col className="w-2/5" />
          <col />
          <col className="w-32 max-sm:w-0" />
        </colgroup>
        <TableHeader className="sr-only">
          <TableRow>
            <TableHead>Run or Agent session</TableHead>
            <TableHead>Current step</TableHead>
            <TableHead>Last activity</TableHead>
          </TableRow>
        </TableHeader>
        {shown.map(group => (
          <TableBody key={group} data-group={group} className="border-b last:border-0 max-sm:block">
            <TableRow className="border-0 hover:bg-transparent max-sm:block">
              <th scope="rowgroup" colSpan={3} className="px-3 pt-5 pb-2 text-left text-sm font-semibold max-sm:block">
                <span className="mr-2">{GROUP_TITLE[group]}</span>
                <Badge variant={group === 'needs_you' && groups[group].length > 0 ? 'warn' : 'count'}>{groups[group].length}</Badge>
              </th>
            </TableRow>
            {groups[group].length === 0 && (
              <TableRow className="hover:bg-transparent max-sm:block">
                <TableCell colSpan={3} className="pb-4 whitespace-normal text-muted-foreground max-sm:block">No agent waits on a person.</TableCell>
              </TableRow>
            )}
            {groups[group].map(row => <Row key={`${row.kind}/${row.id}`} row={row} group={group} {...props} />)}
          </TableBody>
        ))}
      </Table>
    </div>
  )
}

function Row({ row, group, slug, factoryOn, now }: Props & { row: FleetRow; group: FleetGroup }) {
  const needsYou = group === 'needs_you'
  return (
    <TableRow className="max-sm:block max-sm:py-2 sm:[&>td]:py-2.5" {...(row.kind === 'run' ? { 'data-run': row.id } : { 'data-session': row.id })}>
      <TableCell colSpan={needsYou ? 2 : 1} className="align-top whitespace-normal break-words max-sm:block max-sm:py-0.5">
        {needsYou && row.kind === 'run' && row.question && (
          <p data-text="question" className="mb-1 max-w-[70ch] text-base font-medium whitespace-pre-wrap">{row.question}</p>
        )}
        <Title row={row} slug={slug} quiet={group === 'quiet'} strong={needsYou && !(row.kind === 'run' && row.question)} />
        <Who row={row} slug={slug} factoryOn={factoryOn} group={group} />
        {needsYou && <Tasks row={row} group={group} now={now} />}
        <div className="mt-1 text-xs text-muted-foreground sm:hidden"><Age last={row.last} now={now} group={group} /></div>
      </TableCell>
      {!needsYou && (
        <TableCell data-cell="step" className={cn('align-top whitespace-normal break-words max-sm:block max-sm:py-0.5', group === 'quiet' && 'text-muted-foreground')}>
          {group === 'working' ? <Activity row={row} /> : <AtRest row={row} />}
          <Tasks row={row} group={group} now={now} />
        </TableCell>
      )}
      <TableCell className="align-top text-xs whitespace-nowrap max-sm:hidden" data-cell="last"><Age last={row.last} now={now} group={group} /></TableCell>
    </TableRow>
  )
}

/** How long ago the row last changed. A working row that has been silent too long for its group warns. */
function Age({ last, now, group }: { last: string; now: Date; group: FleetGroup }) {
  const silent = group === 'working' && now.getTime() - Date.parse(last) >= QUIET_AFTER_MS
  return (
    <time dateTime={last} title={format(new Date(last), 'MMM d, HH:mm:ss')} className={cn('text-muted-foreground', silent && 'text-warning')}>
      {agoText(last, now)}
    </time>
  )
}

function Title({ row, slug, quiet, strong }: { row: FleetRow; slug: string; quiet: boolean; strong: boolean }) {
  const { text, untitled } = row.kind === 'run' ? { text: row.title || 'No title', untitled: !row.title } : titleOf(row)
  return (
    <Link
      href={row.kind === 'run' ? `/${slug}/runs/${row.id}` : agentSessionPath(slug, row.id)}
      className={cn('block underline-offset-2 hover:underline', quiet ? 'font-normal' : 'font-medium', strong && 'text-base')}
    >
      {untitled ? <span className="font-normal text-muted-foreground">{text}</span> : text}
    </Link>
  )
}

/** The Run or the person, the repository, and the state of a Run that the group does not say. */
function Who({ row, slug, factoryOn, group }: { row: FleetRow; slug: string; factoryOn: boolean; group: FleetGroup }) {
  const href = row.run ? (factoryOn ? `/${slug}/runs/${row.run.id}` : null) : row.person && `/${slug}/agent_sessions?person=${row.person.id}`
  const text = row.run ? (row.run.project ? `Run in ${row.run.project}` : 'Run') : whoText(row)
  const repository = `${row.repository}${row.folder && `/${row.folder}`}`
  return (
    <div className="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
      <span title={row.run ? whoText(row) : undefined}>{href ? <Link href={href} className="underline-offset-2 hover:underline">{text}</Link> : text}</span>
      <span className="font-mono break-all" title={repository}>{repository.split('/').slice(2).join('/') || repository}</span>
      {row.kind === 'run' && group === 'quiet' && <Badge variant={stateTone(row.state)}>{stateText(row.state)}</Badge>}
      {row.kind === 'run' && row.reason && group !== 'working' && <span>{row.reason}</span>}
    </div>
  )
}

/** What the agent does now, and the last message of the person when the title does not say it. */
function Activity({ row }: { row: FleetRow }) {
  const activity = activityOf(row.current_step)
  const message = row.current_step?.person_message
  return (
    <>
      {activity
        ? <Text name={activity.name} className="line-clamp-2">{activity.text}</Text>
        : <span className="text-muted-foreground">No step yet</span>}
      {message && message.trim() !== row.title?.trim() && (
        <Text name="person-message" className="mt-0.5 line-clamp-1 text-xs text-muted-foreground">Last message: {message}</Text>
      )}
    </>
  )
}

/** Why an agent is quiet, with its last text, in one line. Its last activity when its last line does not say why. */
function AtRest({ row }: { row: FleetRow }) {
  const rest = restText(row.current_step)
  const last = rest ? row.current_step?.agent_text : activityOf(row.current_step)?.text
  return (
    <div className="line-clamp-1">
      {rest && <span data-text="last-line" className="mr-2">{rest}</span>}
      {last && <span data-text="last-text" title={last}>{last}</span>}
    </div>
  )
}

/** The Agent tasks of the row, in one line when they fit; a long title is cut. */
function Tasks({ row, group, now }: { row: FleetRow; group: FleetGroup; now: Date }) {
  const text = taskListText(row, group, now)
  if (!text) return null
  return (
    <div data-text="task-list" className="mt-0.5 flex flex-wrap gap-x-2 text-xs text-muted-foreground">
      <span>{text.counts}</span>
      {text.current && (
        <span className="flex max-w-full min-w-0 gap-x-2">
          <span className="truncate" title={text.current.title}>{text.current.title}</span>
          <span className="shrink-0">{text.current.span}</span>
        </span>
      )}
    </div>
  )
}

function Text({ name, className, children }: { name: string; className?: string; children: ReactNode }) {
  return <div data-text={name} className={className}>{children}</div>
}
