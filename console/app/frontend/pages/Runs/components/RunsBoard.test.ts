import { createElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import type { RunRow } from '@/lib/runs'
import { RunsBoard } from './RunsBoard'

vi.mock('@inertiajs/react', () => ({
  Link: ({ children, ...props }: { children: ReactNode }) => createElement('a', props, children),
  router: { reload: () => {} },
}))

const run: RunRow = {
  id: 'r1', time: '2026-12-22T10:00:00Z', time_estimated: false, state: 'waiting_on_person', reason: 'needs a person', project: 'shop',
  repository: 'bitbucket.org/example/shop', folder: 'web', trigger: 'person', title: 'Fix the cart total', run_kind: 'task',
  actor: { kind: 'person', id: '7', name: 'Ana' }, pr: { url: '', outcome: '' }, executions: 1,
  stage: 'build', tickets: null, tickets_done: null, active: true, closed: false,
}
const board = (fields: Partial<RunRow>) => renderToStaticMarkup(createElement(RunsBoard, {
  rows: [{ ...run, ...fields }], more: false, dispatcher: { state: 'ok', title: null, message: null }, project: null, path: '/acme/runs', machinesPath: '/acme/machines',
}))

describe('the card of a Run that waits on a person', () => {
  it('shows the question of the agent as plain text', () => {
    const markup = board({ question: 'Must the price use <b>the buyer</b> currency?' })
    expect(markup).toContain('>Must the price use &lt;b&gt;the buyer&lt;/b&gt; currency?</div>')
    expect(markup).not.toContain('<b>')
  })

  it('shows the stage as its one badge', () => {
    const badges = (markup: string) => [...markup.matchAll(/<span[^>]*data-slot="badge"[^>]*>([^<]*)</g)].map(m => m[1])
    expect(badges(board({ stage: 'build' }))).toEqual(['Build'])
    expect(badges(board({ stage: '' }))).toEqual([])
    expect(badges(board({ state: 'taken_over', stage: 'build' }))).toEqual(['Taken over'])
  })
})
