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
const EVENT_STORE_DOWN = { available: false, error: 'EventStore cannot read the fleet' }

const text = (markup: string) => markup.replace(/<!-- -->/g, '').replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ')
const viewOf = (view: Partial<FleetView>): FleetView => ({ event_store: { available: true }, dispatcher: OK, rows: [], more: false, ...view })
const list = (view: Partial<FleetView>, factoryOn = true) =>
  text(renderToStaticMarkup(createElement(FleetList, { view: viewOf(view), slug: 'acme', factoryOn, now })))
const summary = (view: Partial<FleetView>) =>
  text(renderToStaticMarkup(createElement(FleetSummary, { view: viewOf(view), factoryOn: true, now })))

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
