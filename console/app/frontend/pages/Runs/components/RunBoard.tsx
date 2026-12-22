import { Panel } from '@/components/Panel'
import { WarningNotice } from '@/components/WarningNotice'
import { cn } from '@/lib/utils'
import { type RunBoardView } from '@/lib/runBoard'

export function RunBoard({ view, notice }: { view: RunBoardView; notice: string | null }) {
  return (
    <Panel title="Build tickets" data-section="run-board">
      <div className="space-y-4 p-4 text-sm">
        {notice && <WarningNotice notice="run-board-error">{notice}</WarningNotice>}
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
        <div className="grid gap-2 overflow-x-auto" style={{ gridTemplateColumns: `repeat(${view.columns.length}, minmax(9rem, 1fr))` }}>
          {view.columns.map(column => (
            <div key={column.stage} data-stage-column={column.stage} className="min-w-0 space-y-2">
              <h3 className="text-xs font-semibold text-muted-foreground">{column.label} <span className="font-mono">{column.cards.length}</span></h3>
              {column.cards.map(card => (
                <div key={card.id} data-ticket={card.id} className="space-y-1 border bg-background p-2 text-xs">
                  <div className="font-medium break-words"><span className="font-mono">{card.id}</span> {card.title}</div>
                  {card.fails && <div className="text-warning">{card.fails}</div>}
                  <div className="text-muted-foreground">{card.check}</div>
                  {card.notApplied.length > 0 && (
                    <ul className="list-disc pl-4 text-muted-foreground">
                      {card.notApplied.map((reason, i) => <li key={i}>{reason}</li>)}
                    </ul>
                  )}
                </div>
              ))}
            </div>
          ))}
        </div>
        {view.notApplied.length > 0 && (
          <div data-run-board="not-applied">
            <h3 className="mb-1 text-xs font-semibold text-muted-foreground">Changes that the Dispatcher did not apply</h3>
            <ul className="list-disc pl-4 text-xs">
              {view.notApplied.map((reason, i) => <li key={i}>{reason}</li>)}
            </ul>
          </div>
        )}
        {view.wouldRefuse.length > 0 && (
          <ul className="space-y-1 text-xs" aria-label="Would-refuse rows">
            {view.wouldRefuse.map((text, i) => <li key={i} data-would-refuse>{text}</li>)}
          </ul>
        )}
      </div>
    </Panel>
  )
}
