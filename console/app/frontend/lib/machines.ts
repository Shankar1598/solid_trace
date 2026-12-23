import { actorText, type RunActor, type Tone } from './runs'

export type MachineState = 'starting' | 'in_use' | 'idle' | 'lost' | 'deleting' | 'failed'

export interface MachineRun {
  id: string
  title: string
  state: string
  started_by: RunActor
  base_branch: string
  started_at: string
}

export interface Machine {
  vm: string
  machine_kind: string
  purpose: 'agent' | 'environment'
  state: MachineState
  zone?: string
  error?: string
  created_at?: string
  run?: MachineRun
}

export const MACHINE_STATES: Record<MachineState, { text: string; tone: Tone }> = {
  starting: { text: 'Starting', tone: 'info' },
  in_use: { text: 'In use', tone: 'ok' },
  idle: { text: 'Idle', tone: 'neutral' },
  lost: { text: 'Lost', tone: 'warn' },
  deleting: { text: 'Deleting', tone: 'neutral' },
  failed: { text: 'Failed', tone: 'error' },
}

export interface MachineGroup {
  key: string
  title: string
  machines: Machine[]
}

export interface MachineSection {
  purpose: Machine['purpose']
  title: string
  empty: string
  count: number
  groups: MachineGroup[]
}

const NO_PERSON = 'No person'

function personOf({ run }: Machine) {
  return run ? { key: `${run.started_by.kind}/${run.started_by.id}`, title: actorText(run.started_by) } : { key: '', title: NO_PERSON }
}

function kindOf({ machine_kind }: Machine) {
  return { key: machine_kind, title: machine_kind || 'No machine kind' }
}

function groupsOf(machines: Machine[], groupOf: (machine: Machine) => { key: string; title: string }): MachineGroup[] {
  const groups = new Map<string, MachineGroup>()
  for (const machine of machines) {
    const { key, title } = groupOf(machine)
    const group = groups.get(key) ?? { key, title, machines: [] }
    group.machines.push(machine)
    groups.set(key, group)
  }
  return [...groups.values()].sort((a, b) => Number(!a.key) - Number(!b.key) || a.title.localeCompare(b.title))
}

export function machineSections(machines: Machine[]): MachineSection[] {
  const environments = machines.filter(m => m.purpose === 'environment')
  const agents = machines.filter(m => m.purpose === 'agent')
  return [
    { purpose: 'environment', title: 'Dev environments', empty: 'No VM of a dev environment runs now.', count: environments.length, groups: groupsOf(environments, personOf) },
    { purpose: 'agent', title: 'Factory', empty: 'No VM of the factory runs now.', count: agents.length, groups: groupsOf(agents, kindOf) },
  ]
}

export function noRunText({ purpose, state }: Pick<Machine, 'purpose' | 'state'>): string {
  if (purpose === 'environment') return 'No dev environment has this VM'
  return state === 'in_use' || state === 'lost' ? 'A Run of another Organization' : 'No Run'
}
