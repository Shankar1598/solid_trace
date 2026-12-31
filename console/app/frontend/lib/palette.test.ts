import { describe, expect, it } from 'vitest'
import { filterGroups, organizationItems, pageItems, paletteGroups, queryLine, registerPaletteSource, typedGroups, type PaletteContext, type PaletteItem } from './palette'

const context: PaletteContext = { viewer: 1, orgSlug: 'acme', organizations: [], projects: [{ name: 'Storefront', slug: 'storefront' }], dashboards: [], monitors: [], factoryOn: false, testRunsOn: true }
const item = (group: string, label: string, detail?: string): PaletteItem => ({ id: `${group}/${label}`, group, label, detail, href: '/' })

describe('the palette registry', () => {
  it('lists every source\'s items, by group in the order groups first appear', () => {
    const removeA = registerPaletteSource('test-a', () => [item('Logs', 'Storefront'), item('Actions', 'Toggle theme')])
    const removeB = registerPaletteSource('test-b', ctx => [item('Dashboards', `${ctx.orgSlug} overview`), item('Actions', 'Copy link')])

    const groups = paletteGroups(context).filter(g => ['Logs', 'Actions', 'Dashboards'].includes(g.group))
    expect(groups.map(g => [g.group, g.items.map(i => i.label)])).toEqual([
      ['Logs', ['Storefront']],
      ['Actions', ['Toggle theme', 'Copy link']],
      ['Dashboards', ['acme overview']],
    ])

    removeB()
    expect(paletteGroups(context).some(g => g.group === 'Dashboards')).toBe(false)
    removeA()
  })

  it('replaces a source registered again under its name, and keeps the newer when the older is removed', () => {
    const removeOld = registerPaletteSource('test-c', () => [item('Pages', 'Old')])
    const removeNew = registerPaletteSource('test-c', () => [item('Pages', 'New')])
    removeOld()

    expect(paletteGroups(context).flatMap(g => g.items).map(i => i.label)).toContain('New')
    removeNew()
    expect(paletteGroups(context).flatMap(g => g.items).map(i => i.label)).not.toContain('New')
  })
})

describe('searching the palette', () => {
  const groups = [
    { group: 'Logs', items: [item('Logs', 'Storefront', 'Logs'), item('Logs', 'Backoffice', 'Logs')] },
    { group: 'Actions', items: [item('Actions', 'Toggle theme')] },
  ]

  it('keeps items with every word typed, in the group, label or detail, any case', () => {
    expect(filterGroups(groups, 'store LOGS').flatMap(g => g.items.map(i => i.label))).toEqual(['Storefront'])
    expect(filterGroups(groups, 'theme').map(g => g.group)).toEqual(['Actions'])
    expect(filterGroups(groups, '  ')).toEqual(groups)
    expect(filterGroups(groups, 'nothing')).toEqual([])
  })
})

describe('a trace id typed in the palette', () => {
  it('opens its trace in the Organization, lowercased, ignoring the spaces around it', () => {
    expect(typedGroups(' 6D2F0E4A9B3D4E6F8A7B6C5D4E3F2B10 ', 'acme')).toEqual([{
      group: 'Traces',
      items: [{ id: 'trace/6d2f0e4a9b3d4e6f8a7b6c5d4e3f2b10', group: 'Traces', label: 'Open trace 6d2f0e4a9b3d4e6f8a7b6c5d4e3f2b10', href: '/acme/traces/6d2f0e4a9b3d4e6f8a7b6c5d4e3f2b10' }],
    }])
  })

  it('is nothing for text that isn\'t 32 hex digits', () => {
    expect(typedGroups('6d2f0e4a9b3d4e6f8a7b6c5d4e3f2b1', 'acme')).toEqual([])
    expect(typedGroups('storefront', 'acme')).toEqual([])
    expect(typedGroups('6d2f0e4a9b3d4e6f8a7b6c5d4e3f2b10', '')).toEqual([])
  })
})

describe('the palette\'s Organizations', () => {
  it('are the viewer\'s other Organizations, each going to its Issues', () => {
    const organizations = [{ name: 'Acme', slug: 'acme' }, { name: 'Meta', slug: 'meta' }, { name: 'Zeta', slug: 'zeta' }]
    expect(organizationItems({ ...context, organizations })).toEqual([
      { id: 'organization/meta', group: 'Organizations', label: 'Meta', detail: 'Organization', href: '/meta/issues' },
      { id: 'organization/zeta', group: 'Organizations', label: 'Zeta', detail: 'Organization', href: '/zeta/issues' },
    ])
  })

  it('are none for a viewer in one Organization', () => {
    expect(organizationItems({ ...context, organizations: [{ name: 'Acme', slug: 'acme' }] })).toEqual([])
  })
})

describe('a recent Query on one line', () => {
  it('leaves out its Project\'s source and joins its stages', () => {
    expect(queryLine("['storefront']\n| where level == \"error\"\n| summarize count() by service"))
      .toBe('where level == "error" | summarize count() by service')
    expect(queryLine("['storefront']")).toBe("['storefront']")
    expect(queryLine('logs\n  | take 5')).toBe('logs | take 5')
  })
})

describe('the Pages group', () => {
  const labels = (factoryOn: boolean) => pageItems({ ...context, factoryOn }).map(i => i.label)

  it('has no Runs, Machines or Factory memory page while the factory is off: no Dispatcher URL is set', () => {
    expect(labels(false)).toEqual(['Overview', 'Issues', 'Dashboards', 'Monitors', 'Test runs', 'Agent sessions', 'Review records', 'Artifacts', 'Projects', 'Settings'])
  })

  it('has the Test runs page only for a person who can open it', () => {
    expect(pageItems({ ...context, testRunsOn: false }).map(i => i.label)).not.toContain('Test runs')
  })

  it('has the Factory memory page after Artifacts, and the Runs and Machines pages, once the factory is on', () => {
    expect(labels(true)).toEqual(['Overview', 'Issues', 'Dashboards', 'Monitors', 'Test runs', 'Agent sessions', 'Review records', 'Artifacts', 'Factory memory', 'Runs', 'Machines', 'Projects', 'Settings'])
    expect(pageItems({ ...context, factoryOn: true }).find(i => i.label === 'Factory memory')?.href).toBe('/acme/factory_memory')
  })

  it('has no pages with no Organization', () => {
    expect(pageItems({ ...context, orgSlug: '', factoryOn: true })).toEqual([])
  })
})
