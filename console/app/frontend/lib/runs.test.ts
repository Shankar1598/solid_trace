import { describe, expect, it } from 'vitest'
import { actorText, checkText, dataDiskStateText, dataDiskView, durationText, eventDetailText, eventKindText, eventsMissingText, executionDurationText, runsSearch, startedText, startStepText, stateText, stateTone, waitingOnPersonFilters, type RunDataDisk } from './runs'

describe('dataDiskStateText', () => {
  const time = (at: string) => `<${at}>`

  it('says that a VM has the data disk, or when the Dispatcher deletes the free disk, or when it deleted it', () => {
    expect(dataDiskStateText({ deletes_at: null, deleted_at: null }, time)).toBe('a VM has it')
    expect(dataDiskStateText({ deletes_at: '2027-01-10T09:00:00Z', deleted_at: null }, time)).toBe('free until <2027-01-10T09:00:00Z>, then deleted')
    expect(dataDiskStateText({ deletes_at: null, deleted_at: '2027-01-10T09:01:00Z' }, time)).toBe('deleted <2027-01-10T09:01:00Z>')
  })
})

describe('dataDiskView', () => {
  const disk: RunDataDisk = { name: 'data-r1', run: 'r1', new: true, used: true, next: false, deletes_at: null, deleted_at: null }
  const stays = 'The checkout, the home and the Docker data stay on it.'
  const next = 'The next dev environment of the same Project, branch and machine kind gets it.'
  const deletes = 'A free data disk is deleted at its delete time, unless a dev environment gets it before.'
  const notes = (d: RunDataDisk) => {
    const view = dataDiskView({ disk: d, error: null })
    return view.kind === 'disk' ? view.notes : null
  }

  it('shows the error of the Dispatcher, and no disk', () => {
    expect(dataDiskView({ disk: null, error: 'The Dispatcher is down' })).toEqual({ kind: 'error', error: 'The Dispatcher is down' })
  })

  it('says that there is no data disk yet when the Dispatcher gives none', () => {
    expect(dataDiskView({ disk: null, error: null })).toEqual({ kind: 'none' })
  })

  it('says that a used disk holds the data, and that the next dev environment gets it only when the Dispatcher says so', () => {
    expect(dataDiskView({ disk, error: null })).toEqual({ kind: 'disk', disk, notes: [stays] })
    expect(notes({ ...disk, next: true, deletes_at: '2027-01-10T09:00:00Z' })).toEqual([stays, next, deletes])
    expect(notes({ ...disk, deletes_at: '2027-01-10T09:00:00Z' })).toEqual([stays, deletes])
  })

  it('says that a free disk that no VM used holds no data, and claims nothing for a deleted disk', () => {
    expect(notes({ ...disk, used: false, deletes_at: '2027-01-09T10:00:00Z' }))
      .toEqual(['No VM used it: it holds no data, and no dev environment gets it.'])
    expect(notes({ ...disk, used: false })).toEqual([])
    expect(notes({ ...disk, next: true, deleted_at: '2027-01-10T09:01:00Z' })).toEqual([])
  })
})

describe('durationText', () => {
  it('gives hours, minutes and seconds, leaving out the larger parts that are zero', () => {
    expect(durationText(1830)).toBe('30m 30s')
    expect(durationText(3720)).toBe('1h 2m')
    expect(durationText(42)).toBe('42s')
    expect(durationText(0)).toBe('0s')
  })

  it('says that an Execution with no end is still live', () => {
    expect(executionDurationText({ duration_seconds: null, live: true })).toBe('Live')
    expect(executionDurationText({ duration_seconds: null, live: false })).toBe('-')
    expect(executionDurationText({ duration_seconds: 42, live: false })).toBe('42s')
  })
})

describe('eventDetailText', () => {
  it('writes the outcome of a report in sentence case and leaves other details as they are', () => {
    expect(eventDetailText('report', 'needs_a_person')).toBe('Needs a person')
    expect(eventDetailText('report', 'done')).toBe('Done')
    expect(eventDetailText('message_accepted', 'fix_this_now')).toBe('fix_this_now')
  })
})

describe('eventsMissingText', () => {
  it('counts the events that are not recorded', () => {
    expect(eventsMissingText(1, 'v9.1.0')).toBe('The first event is not recorded: it is from before the Dispatcher v9.1.0.')
    expect(eventsMissingText(12, 'v9.1.0')).toBe('The first 12 events are not recorded: they are from before the Dispatcher v9.1.0.')
  })
})

describe('startStepText', () => {
  it('writes a start step in sentence case, and keeps the rest of its name', () => {
    expect(startStepText('setup returned')).toBe('Setup returned')
    expect(startStepText('VM ready')).toBe('VM ready')
    expect(startStepText('pr_opened')).toBe('Pr_opened')
  })
})

describe('eventKindText', () => {
  it('names each event kind in sentence case', () => {
    expect(eventKindText('execution_started')).toBe('Execution started')
    expect(eventKindText('take_over')).toBe('Take-over')
    expect(eventKindText('hand_back')).toBe('Hand-back')
    expect(eventKindText('pr_opened')).toBe('PR opened')
    expect(eventKindText('stop')).toBe('Stop')
  })
})

describe('checkText', () => {
  it('says pass, or fail with the exit status', () => {
    expect(checkText({ passed: true, exit_status: 0 })).toBe('Pass')
    expect(checkText({ passed: false, exit_status: 2 })).toBe('Fail (exit status 2)')
    expect(checkText({ passed: false, exit_status: null })).toBe('Fail')
  })
})

describe('runsSearch', () => {
  it('keeps a span as a span, and leaves out the filters that are not set', () => {
    expect(runsSearch({ kind: 'relative', span: '30d' }, { project: null, state: null })).toBe('?range=30d')
    expect(runsSearch({ kind: 'relative', span: '90d' }, { project: 'shop', state: 'waiting_on_person' }))
      .toBe('?range=90d&project=shop&state=waiting_on_person')
  })

  it('gives from and to for a fixed range', () => {
    const range = { kind: 'absolute' as const, from: new Date('2026-10-01T00:00:00Z'), to: new Date('2026-10-02T00:00:00Z') }
    expect(runsSearch(range, { project: null, state: 'done' }))
      .toBe('?from=2026-10-01T00%3A00%3A00.000Z&to=2026-10-02T00%3A00%3A00.000Z&state=done')
  })
})

describe('waitingOnPersonFilters', () => {
  it('sets the state to waiting on a person and keeps the Project', () => {
    expect(waitingOnPersonFilters({ project: 'shop', state: null })).toEqual({ project: 'shop', state: 'waiting_on_person' })
  })

  it('clears the state when it is already waiting on a person', () => {
    expect(waitingOnPersonFilters({ project: 'shop', state: 'waiting_on_person' })).toEqual({ project: 'shop', state: null })
  })
})

describe('stateText and stateTone', () => {
  it('names each state in sentence case', () => {
    expect(stateText('waiting_on_person')).toBe('Waiting on a person')
    expect(stateText('waiting_on_account_limit')).toBe('Waiting on an account limit')
    expect(stateText('taken_over')).toBe('Taken over')
    expect(stateText('something_new')).toBe('something_new')
  })

  it('gives a wait a warning tone, a failure an error tone and done an ok tone', () => {
    expect(stateTone('waiting_on_person')).toBe('warn')
    expect(stateTone('failed')).toBe('error')
    expect(stateTone('done')).toBe('ok')
    expect(stateTone('running')).toBe('info')
    expect(stateTone('stopped')).toBe('neutral')
  })
})

describe('actorText', () => {
  it('gives the name, else the kind and id', () => {
    expect(actorText({ kind: 'person', id: '7', name: 'Ana' })).toBe('Ana')
    expect(actorText({ kind: 'schedule', id: 'nightly', name: '' })).toBe('schedule nightly')
    expect(actorText({ kind: '', id: '', name: '' })).toBe('Unknown')
  })
})

describe('startedText', () => {
  const actor = { kind: 'person', id: '7', name: 'Ada' }

  it('names who started the Run, and the trigger when no person did', () => {
    expect(startedText({ trigger: 'person', actor })).toBe('Started by Ada')
    expect(startedText({ trigger: '', actor })).toBe('Started by Ada')
    expect(startedText({ trigger: 'schedule', actor: { kind: 'schedule', id: 'nightly', name: '' } })).toBe('Schedule: schedule nightly')
    expect(startedText({ trigger: 'constructor', actor })).toBe('constructor: Ada')
  })
})
