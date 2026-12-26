import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import type { FactorySectionData } from '@/lib/dispatcher'

const page: { factory?: FactorySectionData; errors: Record<string, string> } = { errors: {} }
let save: (() => unknown) | undefined

vi.mock('@inertiajs/react', () => ({
  usePage: () => ({ props: page }),
  useForm: (initial: Record<string, unknown>) => {
    let transform = (data: Record<string, unknown>): unknown => data
    if ('repository' in initial) save = () => transform(initial)
    return {
      data: initial,
      setData: () => {},
      transform: (fn: typeof transform) => { transform = fn },
      patch: () => {},
      processing: false,
      errors: {},
    }
  },
  Link: ({ children }: { children: unknown }) => children,
}))

const { FactorySection } = await import('./FactorySection')

const paths = { path: '/acme/projects/shop/factory', runs_path: '/acme/runs?project=shop', routes_path: '/acme/projects/shop/factory/routes' }
const settings = { repository: 'bitbucket.org/acme/shop', folder: '', base_branch: '', task_list: true }

// The form as the page first shows it, before a person changes a value.
function open(mode: string, canEdit: boolean) {
  save = undefined
  page.factory = { settings: { ...settings, pr_gate: mode }, routes: [], schedules: [] } as FactorySectionData
  const markup = renderToStaticMarkup(createElement(FactorySection, { paths, canEdit }))
  const select = markup.match(/<button[^>]*id="factory-pr_gate"[^>]*>(.*?)<\/button>/)?.[1]
  return { shown: select?.replace(/<[^>]*>/g, ' ').trim(), sent: () => save?.() }
}

describe('the PR gate of the Factory form', () => {
  it.each([['record', 'Record'], ['enforce', 'Enforce']])('shows the saved mode %s to an Admin and to a member', (mode, label) => {
    expect(open(mode, true).shown).toBe(label)
    expect(open(mode, false).shown).toBe(label)
  })

  it.each(['record', 'enforce'])('keeps the saved mode %s on a save that does not change it', (mode) => {
    expect(open(mode, true).sent()).toEqual({ factory: { ...settings, pr_gate: mode } })
  })
})
