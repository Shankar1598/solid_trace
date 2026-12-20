import { Children, createElement, isValidElement, type ReactElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const copyText = vi.fn()
vi.mock('@/components/copyText', () => ({ copyText }))

const { MoreSettingsBox } = await import('./MoreSettingsBox')

type Row = Parameters<typeof MoreSettingsBox>[0]['rows'][number]

const row = (key: string, type: Row['type'], shown: Partial<Row>): Row => ({ key, type, description: `About ${key}.`, ...shown })

const rows: Row[] = [
  row('a.on', 'boolean', { value: true }),
  row('a.off', 'boolean', { value: false }),
  row('a.list', 'string_list', { value: ['github.com/acme/shop', 'github.com/acme/api'] }),
  row('a.empty_list', 'string_list', { value: [] }),
  row('a.secret_set', 'secret', { secret_state: 'set' }),
  row('a.secret_unset', 'secret', { secret_state: 'unset' }),
  row('a.secret_unreadable', 'secret', { secret_state: 'unreadable' }),
  row('a.null', 'string', { value: null }),
  row('a.number', 'integer', { value: 30 }),
]

const prompt = 'Use solidtrace to set Artifact Retention to 30 days'

const text = (markup: string) => markup.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ').trim()

function shown(key: string): string {
  const markup = renderToStaticMarkup(createElement(MoreSettingsBox, { rows, prompt }))
  const start = markup.indexOf(`data-setting="${key}"`)
  return text(markup.slice(start, markup.indexOf('</li>', start)))
}

function find(node: ReactNode, match: (element: ReactElement<Record<string, unknown>>) => boolean): ReactElement<Record<string, unknown>> | undefined {
  for (const child of Children.toArray(node)) {
    if (!isValidElement<Record<string, unknown>>(child)) continue
    if (match(child)) return child
    const inner = find(child.props.children as ReactNode, match)
    if (inner) return inner
  }
  return undefined
}

describe('the More settings box', () => {
  beforeEach(() => copyText.mockClear())

  it('shows a boolean as On or Off', () => {
    expect(shown('a.on')).toMatch(/About a\.on\. On$/)
    expect(shown('a.off')).toMatch(/About a\.off\. Off$/)
  })

  it('shows a list one line each, and an empty list as None', () => {
    expect(shown('a.list')).toMatch(/github\.com\/acme\/shop github\.com\/acme\/api$/)
    expect(shown('a.empty_list')).toMatch(/About a\.empty_list\. None$/)
  })

  it('shows a secret as Set, Not set or Unreadable', () => {
    expect(shown('a.secret_set')).toMatch(/About a\.secret_set\. Set$/)
    expect(shown('a.secret_unset')).toMatch(/About a\.secret_unset\. Not set$/)
    expect(shown('a.secret_unreadable')).toMatch(/About a\.secret_unreadable\. Unreadable$/)
  })

  it('shows null as Not set, and a number as it is', () => {
    expect(shown('a.null')).toMatch(/About a\.null\. Not set$/)
    expect(shown('a.number')).toMatch(/About a\.number\. 30$/)
  })

  it('copies exactly the prompt with the Copy prompt button', () => {
    const tree = MoreSettingsBox({ rows, prompt })
    const button = find(tree, element => typeof element.props.onClick === 'function')

    expect(text(renderToStaticMarkup(createElement(MoreSettingsBox, { rows, prompt })))).toContain('Copy prompt')
    expect(button).toBeDefined()
    expect(Children.toArray(button!.props.children as ReactNode).join(' ')).toContain('Copy prompt')

    ;(button!.props.onClick as () => void)()

    expect(copyText).toHaveBeenCalledTimes(1)
    expect(copyText).toHaveBeenCalledWith(prompt, 'Prompt')
  })
})
