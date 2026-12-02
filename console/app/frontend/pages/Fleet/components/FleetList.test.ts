import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { FleetRow } from '@/lib/fleet'
import { FleetList, type FleetView } from './FleetList'

const row: FleetRow = {
  kind: 'agent_session', id: '0b6c2f1e-6a51-4c8e-9a3d-0f6d1c2b3a41', title: 'Fix the cart', person: { id: 3, name: 'Ada' }, run: null,
  repository: 'github.com/acme/shop', folder: '', last: '2026-12-02T11:55:00Z',
}
const html = (view: Partial<FleetView>, factoryOn = true) => renderToStaticMarkup(createElement(FleetList, {
  view: { event_store: { available: true }, rows: [], more: false, questions_missing: false, ...view }, slug: 'acme', factoryOn, now: new Date('2026-12-02T12:00:00Z'),
}))

describe('the Fleet list', () => {
  it('with no rows says what the page shows, and names no Run while the Factory is off', () => {
    expect(html({})).toContain('No agents at work')
    expect(html({})).toContain('each Active Run and each Agent session with activity in the last 24 hours')
    expect(html({}, false)).toContain('each Agent session with activity in the last 24 hours')
    expect(html({}, false)).not.toContain('Active Run')
  })

  it('says when some rows are left out, and only then', () => {
    expect(html({ rows: [row], more: true })).toContain('The first 1 rows. Some Runs or Agent sessions are left out.')
    expect(html({ rows: [row] })).toContain('Fix the cart')
    expect(html({ rows: [row] })).not.toContain('left out')
  })

  it('says when the questions could not be read, and only then', () => {
    expect(html({ rows: [row], questions_missing: true })).toContain('could not be read')
    expect(html({ rows: [row] })).not.toContain('could not be read')
  })

  it('shows why EventStore cannot answer, and not the empty list', () => {
    const page = html({ event_store: { available: false, error: "EventStore can't read the fleet" } })
    expect(page).toContain('EventStore can&#x27;t read the fleet')
    expect(page).not.toContain('No agents at work')
  })
})
