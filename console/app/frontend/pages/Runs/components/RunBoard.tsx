import { Panel } from '@/components/Panel'
import { WarningNotice } from '@/components/WarningNotice'
import { cn } from '@/lib/utils'
import { type RunBoardSubagent, type RunBoardView } from '@/lib/runBoard'
import { BoardColumns } from './BoardColumns'

export function RunBoard({ view, notice }: { view: RunBoardView; notice: string | null }) {
  return (
    <Panel title={view.title} data-section="run-board">
      <div className="space-y-4 p-4 text-sm">
        {notice && <WarningNotice notice="run-board-error">{notice}</WarningNotice>}
        {view.hasTickets && (
          <>
            <ol data-run-stage={view.stage} aria-label="Run stage" className="flex flex-wrap gap-1.5">
              {view.stages.map(s => (
                <li
                  key={s.stage}
                  aria-current={s.current ? 'step' : undefined}
                  className={cn('border px-2.5 py-1 text-xs font-medium', s.current ? 'bg-secondary text-primary' : 'text-muted-foreground')}
                >
                  {s.label}
                </li>
              ))}
            </ol>
            <BoardColumns
              attribute="data-stage-column"
              columns={view.columns.map(column => ({
                key: column.stage,
                label: column.label,
                cards: column.cards.map(card => (
                  <div key={card.id} data-ticket={card.id} className="space-y-1 border bg-background p-2 text-xs">
                    <div className="font-medium break-words"><span className="font-mono">{card.id}</span> {card.title}</div>
                    {card.fails && <div className="text-warning">{card.fails}</div>}
                    <div className="text-muted-foreground">{card.check}</div>
                    {card.subagents.length > 0 && <Subagents subagents={card.subagents} label={`Subagents of ${card.id} that work now`} />}
                    {card.notApplied.length > 0 && (
                      <ul className="list-disc pl-4 text-muted-foreground">
                        {card.notApplied.map((reason, i) => <li key={i}>{reason}</li>)}
                      </ul>
                    )}
                  </div>
                )),
              }))}
            />
          </>
        )}
        {view.notApplied.length > 0 && (
          <div data-run-board="not-applied">
            <h3 className="mb-1 text-xs font-semibold text-muted-foreground">Changes that the Dispatcher did not apply</h3>
            <ul className="list-disc pl-4 text-xs">
              {view.notApplied.map((reason, i) => <li key={i}>{reason}</li>)}
            </ul>
          </div>
        )}
        {view.wouldRefuse.length > 0 && (
          <ul className="space-y-1 text-xs" aria-label="PR gate rows">
            {view.wouldRefuse.map((text, i) => <li key={i} data-would-refuse>{text}</li>)}
          </ul>
        )}
        {view.otherSubagents.length > 0 && (
          <div data-run-board="other-subagents">
            <h3 className="mb-1 text-xs font-semibold text-muted-foreground">Other subagents that work now</h3>
            <Subagents subagents={view.otherSubagents} />
          </div>
        )}
      </div>
    </Panel>
  )
}

function Subagents({ subagents, label }: { subagents: RunBoardSubagent[]; label?: string }) {
  return (
    <ul className="space-y-1 text-xs" aria-label={label}>
      {subagents.map((subagent, i) => (
        // The model wraps as a whole below a long role, so a narrow card does not cut it.
        <li key={i} data-subagent className="flex flex-wrap items-baseline gap-x-1.5 border-l-2 border-primary pl-1.5">
          <span className="min-w-0 break-words">{subagent.name}</span>{' '}
          {subagent.model && <span className="min-w-0 font-mono text-[0.6875rem] break-words text-muted-foreground">{subagent.model}</span>}
        </li>
      ))}
    </ul>
  )
}
