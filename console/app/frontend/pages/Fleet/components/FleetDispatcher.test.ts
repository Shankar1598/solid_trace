import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { FleetRow } from '@/lib/fleet'
import type { DispatcherNotice } from '@/lib/runs'
import { FleetList, FleetSummary, type FleetView } from './FleetList'

const now = new Date('2026-12-22T12:00:00Z')
const fields = { person: null, repository: 'github.com/acme/shop', folder: '', last: '2026-12-22T11:55:00Z' }
const session: FleetRow = { ...fields, kind: 'agent_session', id: '0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41', title: 'Fix the tax rates', person: { id: 3, name: 'Ada' }, run: null }
const waiting: FleetRow = {
  ...fields, kind: 'run', id: 'run_1', title: 'Fix the cart total', run: { id: 'run_1', project: 'shop' }, state: 'waiting_on_person', reason: 'needs a person',
  question: 'Which rule wins?',
}

const OK: DispatcherNotice = { state: 'ok', title: null, message: null }
const OFF: DispatcherNotice = { state: 'off', title: 'The Factory is off', message: 'The Organization acme has no Dispatcher URL.' }
const UNREACHABLE: DispatcherNotice = {
  state: 'unreachable', title: 'Kitchen is unreachable', message: 'The Dispatcher at http://10.0.0.3:8080 did not answer in time.',
}
const UPGRADE: DispatcherNotice = {
  state: 'upgrade', title: 'The Dispatcher needs an upgrade',
  message: 'The Dispatcher at http://10.0.0.3:8080 is v0.35.1. This page needs v0.36.0 or later.',
}
const REFUSED: DispatcherNotice = { state: 'refused', title: 'The Dispatcher refused the read', message: "The Dispatcher's SolidTrace token is not active" }
const EVENT_STORE_DOWN = { available: false, error: 'EventStore cannot read the fleet' }

const text = (markup: string) => markup.replace(/<!-- -->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ')
const viewOf = (view: Partial<FleetView>): FleetView => ({ event_store: { available: true }, dispatcher: OK, rows: [], more: false, ...view })
const list = (view: Partial<FleetView>, factoryOn = true) =>
  text(renderToStaticMarkup(createElement(FleetList, { view: viewOf(view), slug: 'acme', factoryOn, now })))
const summary = (view: Partial<FleetView>) =>
  text(renderToStaticMarkup(createElement(FleetSummary, { view: viewOf(view), factoryOn: true, now })))
const markup = (view: Partial<FleetView>) => renderToStaticMarkup(createElement(FleetList, { view: viewOf(view), slug: 'acme', factoryOn: true, now }))
const groupOf = (page: string, group: string) => page.match(new RegExp(`<tbody[^>]*data-group="${group}".*?</tbody>`, 's'))?.[0] ?? ''

const ofRun = (id: string, last: string, current_step: FleetRow['current_step']): FleetRow =>
  ({ ...session, id, last, run: { id: `run_of_${id}`, project: 'shop' }, current_step })
const CALL = { tool_call: { name: 'Bash', description: 'Run the tests' }, last_line_kind: 'assistant/tool_use' }
const MESSAGE_ONLY = { person_message: 'Fix the prices', last_line_kind: 'user' }
const JUST_NOW = '2026-12-22T11:59:50Z'
const HOURS_AGO = '2026-12-22T10:00:00Z'
const RUNS_NOT_READ = [UNREACHABLE, REFUSED, UPGRADE]

describe('the Fleet with no answer from the Dispatcher', () => {
  it('says why above the Agent sessions, and does not say that no agent waits', () => {
    for (const notice of [UNREACHABLE, UPGRADE]) {
      const page = list({ dispatcher: notice, rows: [session] })
      expect(page).toContain(notice.title)
      expect(page).toContain(notice.message)
      expect(page.indexOf(notice.title!)).toBeLessThan(page.indexOf('Fix the tax rates'))
      expect(page).not.toContain('No agent waits on a person.')
    }
  })

  it('says why when there is no Agent session, and does not say that no agent is at work', () => {
    const page = list({ dispatcher: UNREACHABLE })
    expect(page).toContain('Kitchen is unreachable')
    expect(page).not.toContain('No agents at work')
  })

  it('does not count the agents that need a person', () => {
    expect(summary({ rows: [waiting] })).toContain('1 needs you')
    expect(summary({ dispatcher: UNREACHABLE, rows: [session] })).not.toMatch(/needs? you/)
  })

  it('has no notice when the Dispatcher answers, and none while the Factory is off', () => {
    expect(list({ rows: [waiting, session] })).not.toContain('Kitchen is unreachable')
    const off = list({ dispatcher: OFF, rows: [session] }, false)
    expect(off).toContain('Fix the tax rates')
    expect(off).not.toContain('The Factory is off')
    expect(list({ dispatcher: OFF }, false)).toContain('No agents at work')
  })
})

describe('the Fleet with no answer from EventStore', () => {
  it('says why and shows the Runs with their questions', () => {
    const page = list({ event_store: EVENT_STORE_DOWN, rows: [waiting] })
    expect(page).toContain('EventStore cannot read the fleet')
    expect(page).toContain('Which rule wins?')
    expect(page).toContain('Fix the cart total')
  })

  it('says both when the Dispatcher does not answer either', () => {
    const page = list({ event_store: EVENT_STORE_DOWN, dispatcher: UNREACHABLE })
    expect(page).toContain('EventStore cannot read the fleet')
    expect(page).toContain('Kitchen is unreachable')
    expect(page).not.toContain('No agents at work')
  })
})

describe('an Agent session of a Run, when the Runs of the Dispatcher were not read', () => {
  const rows = [ofRun('recent', JUST_NOW, CALL), ofRun('old', HOURS_AGO, CALL)]

  it.each(RUNS_NOT_READ)('is in the group of its own activity, in the table and in the counts: $state', dispatcher => {
    const page = markup({ dispatcher, rows })
    expect(groupOf(page, 'working')).toContain('data-session="recent"')
    expect(groupOf(page, 'quiet')).toContain('data-session="old"')
    expect(summary({ dispatcher, rows })).toContain('1 working')
    expect(summary({ dispatcher, rows })).toContain('1 quiet')
  })

  it.each(RUNS_NOT_READ)('has a row when it is new, with a message of a person and no reply: $state', dispatcher => {
    const page = markup({ dispatcher, rows: [ofRun('new', JUST_NOW, MESSAGE_ONLY)] })
    expect(groupOf(page, 'working')).toContain('data-session="new"')
  })

  it('is quiet when the Runs were read, and has no row with only a message of a person', () => {
    const read = [...rows, ofRun('new', JUST_NOW, MESSAGE_ONLY)]
    const page = markup({ rows: read })
    expect(groupOf(page, 'quiet')).toContain('data-session="recent"')
    expect(groupOf(page, 'quiet')).toContain('data-session="old"')
    expect(page).not.toContain('data-session="new"')
    expect(summary({ rows: read })).toContain('0 working')
    expect(summary({ rows: read })).toContain('2 quiet')
  })
})

describe('the row of a Run at work, when EventStore did not give its step', () => {
  const atWork: FleetRow = { ...waiting, state: 'running', reason: '', question: null, current_step: null, last: HOURS_AGO }
  const rowOf = (view: Partial<FleetView>) => markup({ rows: [atWork], ...view }).match(/<tr[^>]*data-run="run_1".*?<\/tr>/s)?.[0] ?? ''

  it('says no step and warns of no silence', () => {
    expect(rowOf({})).toContain('No step yet')
    expect(rowOf({})).toContain('text-warning')

    const notRead = rowOf({ event_store: EVENT_STORE_DOWN })
    expect(notRead).toContain('Fix the cart total')
    expect(notRead).not.toContain('No step yet')
    expect(notRead).not.toContain('text-warning')
  })
})
