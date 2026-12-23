import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'
import { machineSections, noRunText, type Machine } from './machines'

// A Go test of cli/dispatcherapi decodes the same file, so these machines have the real shape.
const MACHINES: Machine[] = JSON.parse(readFileSync(join(__dirname, '../../../../cli/dispatcherapi/testdata/machines.json'), 'utf8')).machines
const [ana, ben, busy, idle] = MACHINES
const names = (machines: Machine[]) => machineSections(machines)
  .map(s => [s.title, s.count, ...s.groups.map(g => [g.title, ...g.machines.map(m => m.vm)])])

describe('the sections of the Machines page', () => {
  it('have the dev environments by person and the factory by machine kind, each with its count', () => {
    expect(names([ben, ana, busy, idle, { ...idle, vm: 'agent-large-1', machine_kind: 'large' }])).toEqual([
      ['Dev environments', 2, ['Ana', ana.vm], ['Ben', ben.vm]],
      ['Factory', 3, ['large', 'agent-large-1'], ['standard', busy.vm, idle.vm]],
    ])
  })

  it('keep two people of one name apart', () => {
    const other = { ...ana, vm: 'env-other', run: { ...ana.run!, started_by: { ...ana.run!.started_by, id: '9' } } }
    expect(names([ana, other])[0]).toEqual(['Dev environments', 2, ['Ana', ana.vm], ['Ana', other.vm]])
  })

  it('put a dev environment VM with no Run in the last group', () => {
    const leaked: Machine = { ...idle, vm: 'env-leaked', purpose: 'environment', machine_kind: 'dev-us-east1' }
    expect(names([leaked, ana])[0]).toEqual(['Dev environments', 2, ['Ana', ana.vm], ['No person', 'env-leaked']])
  })

  it('stay with no machine', () => {
    expect(names([])).toEqual([['Dev environments', 0], ['Factory', 0]])
  })
})

describe('the text of a machine with no Run', () => {
  it('says why there is none', () => {
    expect(noRunText({ purpose: 'agent', state: 'idle' })).toBe('No Run')
    expect(noRunText({ purpose: 'agent', state: 'in_use' })).toBe('A Run of another Organization')
    expect(noRunText({ purpose: 'environment', state: 'idle' })).toBe('No dev environment has this VM')
  })
})
