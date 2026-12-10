import { valueText } from '../charts/axis'

export type ColumnType = 'string' | 'number' | 'bool' | 'datetime' | 'timespan' | 'dynamic'

export type Agg = 'count' | 'countif' | 'dcount' | 'sum' | 'avg' | 'min' | 'max' | 'percentile' | 'rate' | 'peak_rate'

export interface TableColumn {
  name: string
  type: ColumnType
  agg?: Agg
  bin_seconds?: number
}

export interface LogTable {
  columns: TableColumn[]
  rows: unknown[][]
  truncated: boolean
  fill_gaps?: boolean
  from?: string
  to?: string
  totals?: LogTotals
}

export interface LogTotals {
  columns: TableColumn[]
  rows: unknown[][]
  truncated: boolean
}

export function pivotsOn(column: TableColumn): boolean {
  return column.type === 'string' || column.type === 'bool' || column.type === 'dynamic'
}

export function numberText(column: TableColumn, value: number): string {
  return column.agg ? valueText(value) : String(value)
}
