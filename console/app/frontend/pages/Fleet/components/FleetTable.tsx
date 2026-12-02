import type { ReactNode } from 'react'
import { Link } from '@inertiajs/react'
import { format } from 'date-fns'
import { Badge } from '@/components/ui/badge'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { agentSessionPath, agoText, titleOf, whoText } from '@/lib/agentSessions'
import { lineKindText, type FleetRow } from '@/lib/fleet'
import { stateText, stateTone } from '@/lib/runs'

/** The rows of the Fleet page. Each text of an agent or a person is plain text, with a label that says whose it is. */
export function FleetTable({ rows, slug, factoryOn, now }: { rows: FleetRow[]; slug: string; factoryOn: boolean; now: Date }) {
  return (
    <div className="overflow-x-auto border">
      <Table aria-label="Fleet">
        <TableHeader>
          <TableRow>
            <TableHead>Run or Agent session</TableHead>
            <TableHead>Current step</TableHead>
            <TableHead className="max-sm:hidden">Last activity</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map(row => (
            <TableRow key={`${row.kind}/${row.id}`} {...(row.kind === 'run' ? { 'data-run': row.id } : { 'data-session': row.id })}>
              <TableCell className="w-1/3 min-w-36 align-top whitespace-normal break-words">
                {row.kind === 'run' && (
                  <div className="mb-1 flex flex-wrap items-center gap-1.5">
                    <Badge variant={stateTone(row.state)}>{stateText(row.state)}</Badge>
                    {row.reason && <span className="text-xs text-muted-foreground">{row.reason}</span>}
                  </div>
                )}
                <Title row={row} slug={slug} />
                <Who row={row} slug={slug} factoryOn={factoryOn} />
                <div className="font-mono text-xs break-all text-muted-foreground">{row.repository}{row.folder && `/${row.folder}`}</div>
                <div className="mt-1 text-xs text-muted-foreground sm:hidden">{agoText(row.last, now)}</div>
              </TableCell>
              <TableCell className="align-top whitespace-normal break-words" data-cell="step"><Step row={row} /></TableCell>
              <TableCell className="align-top text-xs whitespace-nowrap max-sm:hidden" data-cell="last">
                <time dateTime={row.last} title={format(new Date(row.last), 'MMM d, HH:mm:ss')}>{agoText(row.last, now)}</time>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

function Title({ row, slug }: { row: FleetRow; slug: string }) {
  const { text, untitled } = row.kind === 'run' ? { text: row.title || 'No title', untitled: !row.title } : titleOf(row)
  return (
    <Link href={row.kind === 'run' ? `/${slug}/runs/${row.id}` : agentSessionPath(slug, row.id)} className="block font-medium underline-offset-2 hover:underline">
      {untitled ? <span className="font-normal text-muted-foreground">{text}</span> : text}
    </Link>
  )
}

/** The Run, or the person, with a link to its page or to their Agent sessions. A Run has a page only while the Factory is on. */
function Who({ row, slug, factoryOn }: { row: FleetRow; slug: string; factoryOn: boolean }) {
  const href = row.run ? (factoryOn ? `/${slug}/runs/${row.run.id}` : null) : row.person && `/${slug}/agent_sessions?person=${row.person.id}`
  const text = whoText(row)
  return (
    <div className={row.run ? 'font-mono text-xs break-all text-muted-foreground' : 'text-xs text-muted-foreground'}>
      {href ? <Link href={href} className="underline-offset-2 hover:underline">{text}</Link> : text}
    </div>
  )
}

function Step({ row }: { row: FleetRow }) {
  const step = row.current_step
  const call = step?.tool_call
  return (
    <div className="space-y-1">
      {row.kind === 'run' && row.question && (
        <Text label="The agent's question" name="question"><span className="font-medium whitespace-pre-wrap">{row.question}</span></Text>
      )}
      {step?.agent_text && <Text label="The agent's text" name="agent-text">{step.agent_text}</Text>}
      {call && (
        <Text label="The agent's tool call" name="tool-call">
          <span className="font-mono text-xs">{call.name}</span>{call.description && ` ${call.description}`}
        </Text>
      )}
      {step?.person_message && <Text label="The person's message" name="person-message">{step.person_message}</Text>}
      {step?.last_line_kind && <Text label="Last line" name="last-line">{lineKindText(step.last_line_kind)}</Text>}
    </div>
  )
}

function Text({ label, name, children }: { label: string; name: string; children: ReactNode }) {
  return (
    <div data-text={name} className="text-sm">
      <span className="mr-2 text-xs text-muted-foreground">{label}</span>
      {children}
    </div>
  )
}
