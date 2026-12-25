import { createElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { runBoardView, type RunBoard as RunBoardData } from '@/lib/runBoard'
import type { RunRow } from '@/lib/runs'
import { RunBoard } from './RunBoard'
import { RunsBoard } from './RunsBoard'

vi.mock('@inertiajs/react', () => ({
  Link: ({ children, ...props }: { children: ReactNode }) => createElement('a', props, children),
  router: { reload: () => {} },
}))

const HEAD = '3f1c2ab9d8e7f6a5b4c3d2e1f0a9b8c7d6e5f4a3'
const OTHERS = 'Other subagents that work now'

// A subagent as the Dispatcher gives it.
const subagent = (fields: Record<string, unknown> = {}) => ({
  execution_id: 'x4', description: '', agent_type: 'general-purpose', model: 'claude-opus-5-5', ticket: '', role: '',
  started_at: '2026-12-22T09:52:00Z', ended_at: null, working: true, ...fields,
})
const onTicket = (ticket: string, role: string, fields: Record<string, unknown> = {}) =>
  subagent({ description: `${ticket} ${role}: the tax line`, ticket, role, ...fields })
const ended = { working: false, ended_at: '2026-12-22T09:58:00Z' }
const search = subagent({ description: 'Find the price rules', agent_type: 'Explore', model: 'claude-haiku-5-5' })

const ticket = (id: string) => ({
  id, title: `Ticket ${id}`, stage: 'build', fail_count: 0, contract_commits: [], test_commands: [], last_check: null, not_applied: [],
})
const gateRow = {
  execution_id: 'x4', head_commit: HEAD, open_tickets: [], no_check_passed: true, refuses: true, refused: true, at: '2026-12-22T09:44:30Z',
  missing: [{ item: 'no_check', text: 'no clean check passed', repair: 'run solidtrace check COMMAND' }],
}

const viewOf = (fields: Record<string, unknown>) => runBoardView({
  active: true, stage: 'build', head_commit: HEAD, tickets: [], not_applied: [], would_refuse: [], ...fields,
} as unknown as RunBoardData)

function runPage(fields: Record<string, unknown>): string {
  const view = viewOf(fields)
  expect(view, 'the Run has a board').not.toBeNull()
  return renderToStaticMarkup(createElement(RunBoard, { view: view!, notice: null }))
}

function runsPage(fields: Record<string, unknown>): string {
  const row = {
    id: 'r1', time: '2026-12-22T10:00:00Z', time_estimated: false, state: 'running', reason: '', project: 'shop',
    repository: 'bitbucket.org/example/shop', folder: 'web', trigger: 'person', title: 'Fix the cart total', run_kind: 'task',
    actor: { kind: 'person', id: '7', name: 'Ana' }, pr: { url: '', outcome: '' }, executions: 1,
    stage: 'build', tickets: null, tickets_done: null, active: true, closed: false, ...fields,
  } as unknown as RunRow
  return renderToStaticMarkup(createElement(RunsBoard, {
    rows: [row], more: false, dispatcher: { state: 'ok', title: null, message: null }, project: null, path: '/acme/runs', machinesPath: '/acme/machines',
  }))
}

const text = (html: string) => html.replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim()

// The markup of each element that has the attribute, with the value when one is given.
function elements(html: string, attribute: string, value?: string): string[] {
  const opening = new RegExp(`<(\\w+)\\b[^>]*\\s${attribute}${value === undefined ? '(?:="[^"]*")?' : `="${value}"`}(?=[\\s>])[^>]*>`, 'g')
  return [...html.matchAll(opening)].map(match => {
    let depth = 0
    for (const tag of html.slice(match.index).matchAll(new RegExp(`<(/?)${match[1]}\\b[^>]*>`, 'g'))) {
      depth += tag[1] ? -1 : 1
      if (depth === 0) return html.slice(match.index, match.index + tag.index + tag[0].length)
    }
    throw new Error(`the element with ${attribute} has no end`)
  })
}

const cardLines = (html: string, id: string) => {
  const cards = elements(html, 'data-ticket', id)
  expect(cards, `the card of ${id}`).toHaveLength(1)
  return elements(cards[0], 'data-subagent').map(text)
}

// The text under the title of the other subagents. The list is the last part of a board with no rows of the PR gate.
const others = (html: string) => {
  const parts = text(html).split(OTHERS)
  expect(parts, 'the board has one list of the others').toHaveLength(2)
  return parts[1]
}

describe('the subagents on the board of the Run page', () => {
  it('are on the card of their ticket, each with its role and model, and the others that work are in a list under the columns', () => {
    const html = runPage({
      tickets: [ticket('T1'), ticket('T2')],
      subagents: [
        onTicket('T2', 'reviewer', ended), onTicket('T2', 'implementer'), onTicket('branch', 'designer'),
        onTicket('T2', 'verifier', { model: 'claude-haiku-5-5' }), search,
      ],
    })

    const lines = cardLines(html, 'T2')
    expect(lines).toHaveLength(2)
    expect(lines[0]).toContain('implementer')
    expect(lines[0]).toContain('claude-opus-5-5')
    expect(lines[1]).toContain('verifier')
    expect(lines[1]).toContain('claude-haiku-5-5')
    expect(cardLines(html, 'T1')).toEqual([])

    expect(html).toContain('>Build tickets<')
    expect(others(html)).toContain('branch designer')
    expect(others(html)).toContain('Find the price rules')
    expect(others(html)).not.toMatch(/implementer|verifier/)
    expect(html, 'an ended subagent is not on the page').not.toContain('reviewer')
  })

  it('show only the role when the model is not known', () => {
    const html = runPage({ tickets: [ticket('T2')], subagents: [onTicket('T2', 'verifier', { model: '' })] })
    expect(cardLines(html, 'T2')).toEqual(['verifier'])
    expect(html, 'no other subagent works').not.toContain(OTHERS)
  })

  it('are in the list of the others when their ticket has no card, and have the agent type with no description', () => {
    const html = runPage({
      tickets: [ticket('T1')],
      subagents: [onTicket('T9', 'verifier'), subagent({ agent_type: 'Explore' })],
    })
    expect(cardLines(html, 'T1')).toEqual([])
    expect(others(html)).toContain('T9 verifier')
    expect(others(html)).toContain('Explore')
  })

  it('make a board with no columns for a Run with no Build tickets, only while one works', () => {
    const html = runPage({ subagents: [search] })
    expect(html).toContain('>Subagents<')
    expect(others(html)).toContain('Find the price rules')
    expect(html).not.toMatch(/Build tickets|PR gate|data-run-stage|data-stage-column/)

    expect(viewOf({ subagents: [{ ...search, ...ended }] }), 'only an ended subagent').toBeNull()
    expect(viewOf({ subagents: [] }), 'no subagent').toBeNull()
    expect(viewOf({}), 'an answer with no subagents key').toBeNull()
  })

  it('are under the title PR gate when a Run with no Build tickets also has a row of the PR gate', () => {
    const html = runPage({ would_refuse: [gateRow], subagents: [search] })
    expect(html).toContain('>PR gate<')
    expect(html).not.toContain('>Subagents<')
    expect(html).toContain('>Refused the PR at 3f1c2ab: no clean check passed<')
    expect(text(html)).toContain(OTHERS)
    expect(text(html)).toContain('Find the price rules')
  })

  it('show a description with HTML as text', () => {
    const html = runPage({ subagents: [subagent({ description: 'Read <b>the cart</b>' })] })
    expect(html).toContain('Read &lt;b&gt;the cart&lt;/b&gt;')
    expect(html).not.toContain('<b>')
  })
})

describe('the subagents on a card of the Runs board', () => {
  const line = (subagents?: unknown[]) => elements(runsPage(subagents ? { subagents } : {}), 'data-subagents').map(text)

  it('are one line that names the first one with a ticket, with the count of the others', () => {
    const verifier = onTicket('T2', 'verifier')
    expect(line([verifier])).toEqual(['T2 verifier'])
    expect(line([verifier, onTicket('T3', 'implementer')])).toEqual(['T2 verifier and 1 other'])
    expect(line([search, verifier, onTicket('T3', 'implementer')])).toEqual(['T2 verifier and 2 others'])
    expect(line([]), 'no subagent works').toEqual([])
    expect(line(), 'a row with no subagents key').toEqual([])
  })

  it('are named by the description, else by the agent type, when none has a ticket', () => {
    expect(line([search, subagent({ agent_type: 'Plan' })])).toEqual(['Find the price rules and 1 other'])
    expect(line([subagent({ agent_type: 'Explore' })])).toEqual(['Explore'])
  })

  it('show a description with HTML as text', () => {
    const html = runsPage({ subagents: [subagent({ description: 'Read <b>the cart</b>' })] })
    expect(elements(html, 'data-subagents').map(text)).toEqual(['Read &lt;b&gt;the cart&lt;/b&gt;'])
    expect(html).not.toContain('<b>')
  })
})
