import type { RunRow } from './runs'

export type RunColumn = 'queued' | 'criteria' | 'design' | 'build' | 'final_review' | 'pr_open' | 'no_stages'

export interface RunsBoardCard {
  id: string
  title: string
  started: string
  tickets: string | null
  badges: string[]
}

export interface RunsBoardView {
  columns: { column: RunColumn; label: string; cards: RunsBoardCard[] }[]
  environments: number
}

export function runColumn(_run: Pick<RunRow, 'state' | 'pr' | 'stage'>): RunColumn {
  return '' as RunColumn
}

export function runsBoardView(_rows: RunRow[]): RunsBoardView {
  return { columns: [], environments: 0 }
}
