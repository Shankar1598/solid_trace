import { createElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'

const page: { url: string; props: Record<string, unknown> } = { url: '/acme/settings', props: {} }

vi.mock('@inertiajs/react', () => ({
  usePage: () => page,
  Link: ({ href, children, ...rest }: { href: string; children: ReactNode; 'aria-current'?: string }) =>
    createElement('a', { href, 'aria-current': rest['aria-current'] }, children),
}))

const { SettingsSidebar, SettingsTabs } = await import('./SettingsSidebar')

type Group = { name: string; links: { label: string; href: string }[] }

const text = (markup: string) => markup.replace(/<[^>]+>/g, '').replace(/&amp;/g, '&').trim()

function open(url: string, instanceAdmin: boolean) {
  page.url = url
  page.props = { current_org: { slug: 'acme', name: 'Acme' }, current_user: { instance_admin: instanceAdmin } }
}

function groups(url: string, instanceAdmin: boolean): Group[] {
  open(url, instanceAdmin)
  const markup = renderToStaticMarkup(createElement(SettingsSidebar))
  const found: Group[] = []
  for (const match of markup.matchAll(/<h3[^>]*>(.*?)<\/h3>|<a[^>]*href="([^"]*)"[^>]*>(.*?)<\/a>/g)) {
    if (match[1] !== undefined) found.push({ name: text(match[1]).toUpperCase(), links: [] })
    else found.at(-1)?.links.push({ label: text(match[3]), href: match[2] })
  }
  return found
}

function lit(url: string): string[] {
  open(url, true)
  const markup = renderToStaticMarkup(createElement(SettingsTabs))
  return [...markup.matchAll(/<a[^>]*aria-current="page"[^>]*>(.*?)<\/a>/g)].map(match => text(match[1]))
}

describe('the Settings menu', () => {
  it('has the groups You, Organization and Instance, in that order, for an instance admin', () => {
    expect(groups('/acme/settings', true)).toEqual([
      { name: 'YOU', links: [
        { label: 'Get started', href: '/acme/settings' },
        { label: 'Account', href: '/acme/settings/user' },
      ] },
      { name: 'ORGANIZATION', links: [
        { label: 'General', href: '/acme/settings/organization' },
        { label: 'Members', href: '/acme/settings/organization_users' },
        { label: 'Integrations', href: '/acme/settings/integrations' },
        { label: 'Agent sessions', href: '/acme/settings/agent_sessions' },
      ] },
      { name: 'INSTANCE', links: [
        { label: 'Instance', href: '/acme/settings/instance' },
      ] },
    ])
  })

  it('has no Instance group for a person who is not an instance admin', () => {
    expect(groups('/acme/settings', false).map(group => group.name)).toEqual(['YOU', 'ORGANIZATION'])
  })

  it('has no item for Capture setup, API tokens & MCP or Email', () => {
    const labels = groups('/acme/settings', true).flatMap(group => group.links.map(link => link.label))
    expect(labels).not.toContain('Capture setup')
    expect(labels).not.toContain('Email')
    expect(labels.filter(label => label.includes('API tokens'))).toEqual([])
  })

  it('lights Get started alone on /<org>/settings, and Account alone on the Account page', () => {
    expect(lit('/acme/settings')).toEqual(['Get started'])
    expect(lit('/acme/settings/user')).toEqual(['Account'])
    expect(lit('/acme/settings/organization')).toEqual(['General'])
    expect(lit('/acme/settings/agent_sessions')).toEqual(['Agent sessions'])
  })

  it('has the same items, in the same order, in the tabs of a narrow screen', () => {
    open('/acme/settings', true)
    const markup = renderToStaticMarkup(createElement(SettingsTabs))
    const labels = [...markup.matchAll(/<a[^>]*>(.*?)<\/a>/g)].map(match => text(match[1]))
    expect(labels).toEqual(['Get started', 'Account', 'General', 'Members', 'Integrations', 'Agent sessions', 'Instance'])
  })
})
