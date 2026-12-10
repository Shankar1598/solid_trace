import { RunError, runFailure, type TableAnswer } from '../logs/api'
import { elapsedOf } from '../logs/runLine'
import type { LogTable } from '../logs/table'
import {
  appendValues, type ChartLanguage, type ChartOptions, type Dashboard, type DashboardChart, type DashboardViz, type FieldValue, type FilterValues, type Place,
} from './dashboard'

export interface ChartAnswer extends TableAnswer {
  parameters: string[] | null
}

export async function fetchChartData({ orgSlug, dashboardId, chartId, from, to, parameters = {}, signal }: {
  orgSlug: string; dashboardId: number; chartId: number; from: Date; to: Date; parameters?: FilterValues; signal?: AbortSignal
}): Promise<ChartAnswer> {
  const params = new URLSearchParams({ from: from.toISOString(), to: to.toISOString() })
  appendValues(params, parameters)
  return tableOf(await call(`/${orgSlug}/dashboards/${dashboardId}/charts/${chartId}/data?${params}`, { signal }))
}

export async function fetchFilterValues({ orgSlug, dashboardId, name, from, to, signal }: {
  orgSlug: string; dashboardId: number; name: string; from: Date; to: Date; signal?: AbortSignal
}): Promise<FieldValue[]> {
  const params = new URLSearchParams({ from: from.toISOString(), to: to.toISOString() })
  const response = await call(`/${orgSlug}/dashboards/${dashboardId}/filters/${name}/values?${params}`, { signal })
  const body = await response.json().catch(() => null)
  if (response.ok && Array.isArray(body?.values)) return body.values as FieldValue[]
  throw runFailure(body, response.status)
}

export interface PreviewRun {
  projectId: number; query: string; from: Date; to: Date
  language?: ChartLanguage
  parameters?: FilterValues
  signal?: AbortSignal
}

export async function fetchChartPreview({ orgSlug, dashboardId, ...run }: { orgSlug: string; dashboardId: number } & PreviewRun): Promise<ChartAnswer> {
  return fetchPreview(`/${orgSlug}/dashboards/${dashboardId}/charts/preview`, run)
}

export async function fetchPreview(url: string, { projectId, query, language, from, to, parameters, signal }: PreviewRun): Promise<ChartAnswer> {
  return tableOf(await call(url, {
    method: 'POST',
    signal,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken() },
    body: JSON.stringify({ project_id: projectId, query, language, from: from.toISOString(), to: to.toISOString(), parameters }),
  }))
}

async function tableOf(response: Response): Promise<ChartAnswer> {
  const body = await response.json().catch(() => null)
  if (response.ok && body?.table && typeof body.table === 'object') {
    const parameters = Array.isArray(body.parameters) ? (body.parameters as string[]) : null
    return { table: body.table as LogTable, elapsedMs: elapsedOf(body), parameters }
  }
  throw runFailure(body, response.status)
}

export async function createDashboard(orgSlug: string, name: string): Promise<Dashboard> {
  return send<Dashboard>('POST', `/${orgSlug}/dashboards`, { dashboard: { name } })
}

export interface ChartInput {
  project_id: number
  title: string
  query: string
  language?: ChartLanguage
  viz: DashboardViz
  options?: ChartOptions
}

export async function addChart(orgSlug: string, dashboardId: number, chart: ChartInput): Promise<DashboardChart> {
  return send<DashboardChart>('POST', `/${orgSlug}/dashboards/${dashboardId}/charts`, { chart })
}

export async function saveLayout(orgSlug: string, dashboardId: number, places: Place[]): Promise<Dashboard> {
  return send<Dashboard>('PATCH', `/${orgSlug}/dashboards/${dashboardId}/layout`, { layout: places })
}

export function errorsText(errors: Record<string, string[]>): string {
  return Object.entries(errors)
    .map(([field, messages]) => `${field[0].toUpperCase()}${field.slice(1).replaceAll('_', ' ')} ${messages[0]}.`)
    .join(' ')
}

async function send<T>(method: string, url: string, body: unknown): Promise<T> {
  const response = await call(url, {
    method,
    headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken() },
    body: JSON.stringify(body),
  })
  const answer = await response.json().catch(() => null)
  if (response.ok) return answer as T
  if (answer?.errors && typeof answer.errors === 'object' && !Array.isArray(answer.errors)) throw new RunError(errorsText(answer.errors))
  throw new RunError(typeof answer?.error === 'string' ? answer.error : `Console answered HTTP ${response.status}. Try again.`)
}

function csrfToken(): string {
  return document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? ''
}

async function call(url: string, init: RequestInit & { signal?: AbortSignal }): Promise<Response> {
  try {
    return await fetch(url, { ...init, headers: { Accept: 'application/json', ...init.headers }, credentials: 'same-origin' })
  } catch (error) {
    if (init.signal?.aborted) throw error
    throw new RunError('Console could not be reached. Check your connection and try again.')
  }
}
