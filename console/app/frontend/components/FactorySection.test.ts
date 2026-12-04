import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { FactorySectionData } from '@/lib/dispatcher'

const page: { factory?: FactorySectionData; errors: Record<string, string> } = { errors: {} }
let transform: ((data: Record<string, unknown>) => unknown) | undefined

vi.mock('@inertiajs/react', () => ({
  usePage: () => ({ props: page }),
  useForm: (initial: Record<string, unknown>) => ({
    data: initial,
    setData: () => {},
    transform: (fn: (data: Record<string, unknown>) => unknown) => {
      if ('repository' in initial) transform = fn
    },
    patch: () => {},
    processing: false,
    errors: {},
  }),
  Link: ({ children }: { children: unknown }) => children,
}))

const { FactorySection } = await import('./FactorySection')

const paths = { path: '/acme/projects/shop/factory', runs_path: '/acme/runs?project=shop', routes_path: '/acme/projects/shop/factory/routes' }
const settings = { repository: 'bitbucket.org/acme/shop', folder: '', base_branch: '', task_list: true }
const html = (canEdit: boolean) => renderToStaticMarkup(createElement(FactorySection, { paths, canEdit }))
const taskListBox = (markup: string) => markup.match(/<button[^>]*id="factory-task_list"[^>]*>/)?.[0]

describe('the Factory section', () => {
  beforeEach(() => {
    page.factory = { settings, routes: [], schedules: [] }
    transform = undefined
  })

  it('shows the task list switch as the Dispatcher keeps it, with what it does and when it applies', () => {
    const markup = html(true)
    expect(taskListBox(markup)).toContain('data-checked=""')
    expect(taskListBox(markup)).not.toMatch(/\sdisabled=""/)
    expect(markup).toContain('Agent task list')
    expect(markup).toContain("Tell the agents of this Project&#x27;s Runs to keep a list of their Agent tasks")
    expect(markup).toContain('applies to the Runs that start after the save')
  })

  it('is off for a Project with no Factory settings', () => {
    page.factory = { settings: null, routes: [], schedules: [] }
    expect(taskListBox(html(true))).toContain('data-unchecked=""')
  })

  it('sends the task list with the other values', () => {
    html(true)
    expect(transform?.({ ...settings, task_list: false })).toEqual({
      factory: { repository: 'bitbucket.org/acme/shop', folder: '', base_branch: '', task_list: false },
    })
  })

  it('does not let a member change the switch', () => {
    const markup = html(false)
    expect(taskListBox(markup)).toMatch(/\sdisabled=""/)
    expect(markup).toContain('Only organization admins can change this.')
  })
})
