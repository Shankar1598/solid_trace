import type { Chips } from './builder'
import type { Histogram } from './histogram'
import { refusalOf, type Refusal } from './refusal'
import { elapsedOf } from './runLine'
import type { Log, LogPage } from './stream'
import type { LogTable } from './table'

export interface QueryProblem {
  message: string
  line: number
  column: number
  end_line: number
  end_column: number
}

export class RunError extends Error {
  readonly problems: QueryProblem[]

  constructor(message: string, problems: QueryProblem[] = []) {
    super(message)
    this.problems = problems
  }
}

export interface LogPageRequest {
  orgSlug: string
  projectSlug: string
  query: string
  from: Date
  to: Date
  cursor?: string | null
  totals?: boolean
  force?: boolean
  signal?: AbortSignal
}

export interface TableAnswer {
  table: LogTable
  elapsedMs: number | null
}

export type Refused = { kind: 'refused'; refusal: Refusal }

export type RunAnswer = { kind: 'logs'; page: LogPage } | ({ kind: 'table' } & TableAnswer) | Refused

export async function fetchRun(request: LogPageRequest): Promise<RunAnswer> {
  const body = await runQuery(request)
  const refusal = refusalOf(body)
  if (refusal) return { kind: 'refused', refusal }
  if (body && typeof body.table === 'object' && body.table !== null) return { kind: 'table', table: body.table as LogTable, elapsedMs: elapsedOf(body) }
  return { kind: 'logs', page: body as LogPage }
}

export async function fetchLogPage(request: LogPageRequest): Promise<LogPage> {
  const body = await runQuery(request)
  if (Array.isArray(body?.logs)) return body as LogPage
  const refusal = refusalOf(body)
  if (refusal) throw new RunError(refusal.message)
  throw new RunError('The Query answered a table where Logs were expected.')
}

async function runQuery({ orgSlug, projectSlug, query, from, to, cursor, totals, force, signal }: LogPageRequest) {
  const params = new URLSearchParams({ query, from: from.toISOString(), to: to.toISOString() })
  if (cursor) params.set('cursor', cursor)
  if (totals) params.set('totals', '1')
  if (force) params.set('force', '1')

  const response = await callConsole(`/${orgSlug}/projects/${projectSlug}/logs/query?${params}`, signal)
  const body = await response.json().catch(() => null)
  if (response.ok && body && (Array.isArray(body.logs) || (body.table && typeof body.table === 'object') || refusalOf(body))) return body
  throw runFailure(body, response.status)
}

export interface HistogramRequest {
  orgSlug: string
  projectSlug: string
  query: string
  from: Date
  to: Date
  bucketSeconds: number
  force?: boolean
  signal?: AbortSignal
}

export type HistogramAnswer = { kind: 'counts'; histogram: Histogram } | Refused

export async function fetchHistogram({ orgSlug, projectSlug, query, from, to, bucketSeconds, force, signal }: HistogramRequest): Promise<HistogramAnswer> {
  const params = new URLSearchParams({
    query, from: from.toISOString(), to: to.toISOString(), bucket_seconds: String(bucketSeconds),
  })
  if (force) params.set('force', '1')
  const response = await callConsole(`/${orgSlug}/projects/${projectSlug}/logs/histogram?${params}`, signal)
  const body = await response.json().catch(() => null)
  const refusal = response.ok ? refusalOf(body) : null
  if (refusal) return { kind: 'refused', refusal }
  if (response.ok && body && Array.isArray(body.buckets)) return { kind: 'counts', histogram: body as Histogram }
  throw runFailure(body, response.status)
}

export function runFailure(body: { errors?: unknown; error?: unknown } | null, status: number): RunError {
  const problems: QueryProblem[] = Array.isArray(body?.errors) ? body.errors : []
  if (problems.length > 0) {
    const p = problems[0]
    return new RunError(`Line ${p.line}, column ${p.column}: ${p.message}`, problems)
  }
  return new RunError(typeof body?.error === 'string' ? body.error : `The Query failed (HTTP ${status}).`)
}

export async function fetchReadableSql({ orgSlug, projectSlug, query, from, to, signal }: {
  orgSlug: string; projectSlug: string; query: string; from: Date; to: Date; signal?: AbortSignal
}): Promise<string> {
  const params = new URLSearchParams({ query, from: from.toISOString(), to: to.toISOString() })
  const response = await callConsole(`/${orgSlug}/projects/${projectSlug}/logs/readable_sql?${params}`, signal)
  const body = await response.json().catch(() => null)
  if (response.ok && body && typeof body.sql === 'string') return body.sql
  throw runFailure(body, response.status)
}

export async function runSql({ orgSlug, projectSlug, sql, from, to, signal }: {
  orgSlug: string; projectSlug: string; sql: string; from: Date; to: Date; signal?: AbortSignal
}): Promise<TableAnswer> {
  const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? ''
  const response = await callConsole(`/${orgSlug}/projects/${projectSlug}/logs/sql`, signal, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': token },
    body: JSON.stringify({ sql, from: from.toISOString(), to: to.toISOString() }),
  })
  const body = await response.json().catch(() => null)
  if (response.ok && body?.table && typeof body.table === 'object') return { table: body.table as LogTable, elapsedMs: elapsedOf(body) }
  throw new RunError(typeof body?.error === 'string' ? body.error : `The SQL failed (HTTP ${response.status}).`)
}

export async function sendTestLog({ orgSlug, projectSlug }: { orgSlug: string; projectSlug: string }): Promise<Date> {
  const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? ''
  const response = await callConsole(`/${orgSlug}/projects/${projectSlug}/logs/test`, undefined, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': token },
    body: '{}',
  })
  const body = await response.json().catch(() => null)
  if (response.ok && typeof body?.time === 'string') return new Date(body.time)
  throw new RunError(typeof body?.error === 'string' ? body.error : `The test Log could not be sent (HTTP ${response.status}).`)
}

export interface QueryStage {
  line: number
  column: number
  end_line: number
  end_column: number
  filter: boolean
  builder: boolean
}

export interface Validation {
  errors: QueryProblem[]
  source: string | null
  chips: Chips | null
  stages: QueryStage[]
  parameters: string[]
}

export async function validateQuery({ orgSlug, projectSlug, query, signal }: {
  orgSlug: string; projectSlug: string; query: string; signal?: AbortSignal
}): Promise<Validation> {
  const response = await callConsole(`/${orgSlug}/projects/${projectSlug}/logs/validate?${new URLSearchParams({ query })}`, signal)
  const body = await response.json().catch(() => null)
  if (response.ok && body && Array.isArray(body.errors)) return body as Validation
  throw new RunError(typeof body?.error === 'string' ? body.error : `The Query could not be checked (HTTP ${response.status}).`)
}

export async function fetchLog({ orgSlug, projectSlug, id, time, signal }: {
  orgSlug: string; projectSlug: string; id: string; time?: string; signal?: AbortSignal
}): Promise<Log | null> {
  const params = time ? `?${new URLSearchParams({ time })}` : ''
  const response = await callConsole(`/${orgSlug}/projects/${projectSlug}/logs/${encodeURIComponent(id)}${params}`, signal)
  if (response.status === 404) return null
  const body = await response.json().catch(() => null)
  if (response.ok && body && typeof body.id === 'string') return body as Log
  throw new RunError(typeof body?.error === 'string' ? body.error : `The Log could not be loaded (HTTP ${response.status}).`)
}

async function callConsole(url: string, signal?: AbortSignal, init: RequestInit = {}): Promise<Response> {
  try {
    return await fetch(url, {
      ...init,
      headers: { Accept: 'application/json', ...init.headers },
      credentials: 'same-origin',
      signal,
    })
  } catch (error) {
    if (signal?.aborted) throw error
    throw new RunError('Console could not be reached. Check your connection and try again.')
  }
}
