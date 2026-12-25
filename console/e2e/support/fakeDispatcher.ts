import { readFileSync } from 'node:fs'
import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { join } from 'node:path'
import { consoleDir } from './rails'

export interface DispatcherRow {
  id: string
  state: string
  active: boolean
  kind: string
  project: string
  title: string
  stage: string
  ticket_count: number
  tickets_done: number
  [field: string]: unknown
}

// A Go test of cli/dispatcherapi decodes the same file, so these rows have the real shape.
const ROWS: DispatcherRow[] = JSON.parse(readFileSync(join(consoleDir, '../cli/dispatcherapi/testdata/run-rows.json'), 'utf8')).runs

export interface DispatcherMachine {
  vm: string
  machine_kind: string
  purpose: string
  state: string
  [field: string]: unknown
}

const MACHINES: DispatcherMachine[] = JSON.parse(readFileSync(join(consoleDir, '../cli/dispatcherapi/testdata/machines.json'), 'utf8')).machines

// A row of the shared fixture, with changes. A new id makes a second Run like it.
export function rowLike(id: string, changes: Partial<DispatcherRow> = {}): DispatcherRow {
  const row = ROWS.find(r => r.id === id)
  if (!row) throw new Error(`run-rows.json has no Run ${id}`)
  return { ...structuredClone(row), ...changes }
}

// The Dispatcher's private API, for reads only. A test changes the public fields between two reads.
export class FakeDispatcher {
  rows = ROWS.map(row => rowLike(row.id))
  machines = structuredClone(MACHINES)
  runnerError = ''
  // A Dispatcher from before the Machines page has no such path.
  noMachines = false
  version = 'v0.36.0'
  // An older Dispatcher (v0.35.1) ignores the parameters that it does not know, and gives no `more` and no `detail`.
  older = false
  // What GET /runs/{id}?detail=1 gives in `detail` for a Run, beside its row.
  details: Record<string, Record<string, unknown>> = {}
  // What GET /runs/{id} gives for the stages of a Run, such as its would_refuse rows. A Run with none has empty lists.
  boards: Record<string, Record<string, unknown>> = {}
  readonly lists: URLSearchParams[] = []
  private server?: Server
  private port = 0

  get url() {
    return `http://127.0.0.1:${this.port}`
  }

  // A second start uses the same address.
  async start() {
    if (this.server) return
    const server = createServer((request, response) => {
      const url = new URL(request.url ?? '/', this.url)
      const body = request.method === 'GET' ? this.answer(url) : undefined
      response.writeHead(body ? 200 : 404, { 'Content-Type': 'application/json' })
      response.end(JSON.stringify(body ?? { error: `no such path: ${request.method} ${url.pathname}` }))
    })
    await new Promise<void>((done, fail) => server.once('error', fail).listen(this.port, '127.0.0.1', done))
    this.port = (server.address() as AddressInfo).port
    this.server = server
  }

  async stop() {
    const server = this.server
    if (!server) return
    this.server = undefined
    const closed = new Promise(done => server.close(done))
    server.closeAllConnections()
    await closed
  }

  change(id: string, changes: Partial<DispatcherRow>) {
    this.rows = this.rows.map(row => (row.id === id ? { ...row, ...changes } : row))
  }

  changeMachine(vm: string, changes: Partial<DispatcherMachine>) {
    this.machines = this.machines.map(machine => (machine.vm === vm ? { ...machine, ...changes } : machine))
  }

  private answer(url: URL): unknown {
    if (url.pathname === '/api/v1/status') return { version: this.version, solidtrace: { url: 'http://console', token_active: true } }
    if (url.pathname === '/api/v1/runs') return this.list(url.searchParams)
    if (url.pathname === '/api/v1/machines') {
      return this.noMachines ? undefined : { machines: this.machines, runner_error: this.runnerError }
    }
    const row = this.rows.find(r => url.pathname === `/api/v1/runs/${r.id}`)
    return row && this.run(row, url.searchParams.get('detail') === '1')
  }

  // The rows have fixed dates, so the fake does not use `from` and `to`.
  private list(query: URLSearchParams) {
    this.lists.push(query)
    if (this.older) return { runs: this.rows }
    const limit = Number(query.get('limit') ?? 100)
    const rows = this.rows.filter(row =>
      (query.get('active') !== '1' || row.active) &&
      (!query.get('project') || row.project === query.get('project')) &&
      (!query.get('state') || row.state === query.get('state')))
    return { runs: rows.slice(0, limit), more: rows.length > limit }
  }

  private run(row: DispatcherRow, detail: boolean) {
    const run = { ...row, head_commit: '', memory: [], tickets: [], not_applied: [], would_refuse: [], executions: [], ...this.boards[row.id] }
    if (!detail || this.older) return run
    return { ...run, detail: { row, sessions: [], reports: [], events_missing: 0, events: [], outcome: null, ...this.details[row.id] } }
  }
}
