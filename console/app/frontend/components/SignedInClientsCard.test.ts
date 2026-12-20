import { createElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'

const page: { props: Record<string, unknown> } = { props: {} }

vi.mock('@inertiajs/react', () => ({
  usePage: () => page,
  router: { delete: () => {} },
  Link: ({ href, children }: { href: string; children: ReactNode }) => createElement('a', { href }, children),
}))

const { SignedInClientsCard } = await import('./SignedInClientsCard')

const html = (org: { slug: string; name: string } | null) => {
  page.props = { current_org: org }
  return renderToStaticMarkup(createElement(SignedInClientsCard, { clients: [] }))
}

describe('the Signed-in clients card with no client', () => {
  it('sends the person to the MCP step of Get started for API tokens', () => {
    const markup = html({ slug: 'acme', name: 'Acme' })
    expect(markup).toContain('href="/acme/settings#mcp"')
    expect(markup).toContain('Settings → Get started')
    expect(markup).not.toContain('API tokens &amp; MCP')
    expect(markup).not.toContain('/settings/api_tokens')
  })

  it('names Get started with no Organization too', () => {
    const markup = html(null)
    expect(markup).toContain('Settings → Get started')
    expect(markup).not.toContain('API tokens &amp; MCP')
  })
})
