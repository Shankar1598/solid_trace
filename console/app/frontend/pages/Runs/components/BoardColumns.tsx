import type { ReactNode } from 'react'

export function BoardColumns({ columns, attribute }: {
  columns: { key: string; label: string; cards: ReactNode[] }[]
  attribute: 'data-stage-column' | 'data-run-column'
}) {
  return (
    <div className="grid grid-flow-col auto-cols-[minmax(9rem,1fr)] gap-2 overflow-x-auto max-sm:auto-cols-[14rem]">
      {columns.map(column => (
        <div key={column.key} {...{ [attribute]: column.key }} className="min-w-0 space-y-2">
          <h3 className="text-xs font-semibold text-muted-foreground">{column.label} <span className="font-mono">{column.cards.length}</span></h3>
          {column.cards}
        </div>
      ))}
    </div>
  )
}
