import { useRef } from 'react'
import { Link } from '@inertiajs/react'
import { DispatcherAlert } from '@/components/DispatcherAlert'
import { Badge } from '@/components/ui/badge'
import { WarningNotice } from '@/components/WarningNotice'
import { BOARD_FAILED } from '@/lib/runBoard'
import type { DispatcherNotice, RunRow } from '@/lib/runs'
import { runsBoardView, type RunsBoardCard } from '@/lib/runsBoard'
import { useBoardRefresh } from '@/lib/useBoardRefresh'
import { BoardColumns } from './BoardColumns'

export function RunsBoard({ rows, more, dispatcher, project, path, machinesPath }: {
  rows: RunRow[]
  more: boolean
  dispatcher: DispatcherNotice
  project: string | null
  path: string
  machinesPath: string
}) {
  const ok = dispatcher.state === 'ok'
  // A failed read has no rows: the board then keeps the cards of the last answer.
  const last = useRef<{ rows: RunRow[]; more: boolean } | null>(null)
  if (ok) last.current = { rows, more }
  const refresh = useBoardRefresh({
    only: ['runs'],
    active: true,
    result: props => (props.runs as { dispatcher?: DispatcherNotice }).dispatcher?.state === 'ok' ? 'succeeded' : 'failed',
  })
  const view = last.current && runsBoardView(last.current.rows)

  return (
    <div className="space-y-3">
      {!ok && <DispatcherAlert notice={dispatcher} />}
      {ok && refresh.failures > 0 && <WarningNotice notice="runs-board-error">{BOARD_FAILED}</WarningNotice>}
      {view && (
        <>
          <BoardColumns
            attribute="data-run-column"
            columns={view.columns.map(column => ({
              key: column.column,
              label: column.label,
              cards: column.cards.map(card => <Card key={card.id} card={card} href={`${path}/${card.id}`} />),
            }))}
          />
          {view.environments > 0 && (
            <p className="text-xs text-muted-foreground">
              {view.environments === 1 ? '1 dev environment is' : `${view.environments} dev environments are`} in{' '}
              <Link href={machinesPath} className="text-foreground underline underline-offset-2">Machines</Link>.
            </p>
          )}
          {last.current?.more && (
            <p className="text-xs text-muted-foreground">
              The board reads only the first {last.current.rows.length.toLocaleString()} Active Runs, dev environments included.{' '}
              {project ? 'To see the others, use the filters of the List view.' : 'Select a Project to see the others.'}
            </p>
          )}
        </>
      )}
    </div>
  )
}

function Card({ card, href }: { card: RunsBoardCard; href: string }) {
  return (
    <Link href={href} data-run-card={card.id} className="block space-y-1 border bg-background p-2 text-xs hover:bg-muted/50 focus-visible:outline-2 focus-visible:outline-ring">
      <div className="line-clamp-3 font-medium break-words" title={card.title || undefined}>
        {card.title || <span className="font-normal text-muted-foreground">No title</span>}
      </div>
      {card.question && (
        <div data-text="question" title={card.question} className="line-clamp-4 break-words whitespace-pre-wrap">{card.question}</div>
      )}
      <div className="break-words text-muted-foreground">{card.started}</div>
      {card.tickets && <div className="text-muted-foreground tabular-nums">{card.tickets}</div>}
      {card.subagents && (
        // The name is cut alone, so that the count of the others always shows.
        <div data-subagents className="flex flex-wrap items-baseline gap-x-1 border-l-2 border-primary pl-1.5">
          <span title={card.subagents.name} className="line-clamp-2 min-w-0 break-words">{card.subagents.name}</span>{' '}
          {card.subagents.others && <span className="text-muted-foreground">{card.subagents.others}</span>}
        </div>
      )}
      {card.stage && <Badge data-run-stage className="h-auto max-w-full shrink whitespace-normal">{card.stage}</Badge>}
      {card.badges.map(badge => (
        <Badge key={badge} variant={card.tone === 'warn' ? 'warn' : 'info'} className="h-auto max-w-full shrink whitespace-normal">{badge}</Badge>
      ))}
    </Link>
  )
}
