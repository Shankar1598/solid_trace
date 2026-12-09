export type DispatcherStatus =
  | { version?: string; token_active: boolean; token_error?: string; error?: undefined }
  | { error: string }

export function dispatcherStatusLine(status: DispatcherStatus): { ok: boolean; text: string } {
  if ('error' in status && status.error) return { ok: false, text: status.error }

  const { version, token_active: tokenActive, token_error: tokenError } = status as Exclude<DispatcherStatus, { error: string }>
  const answers = `The Dispatcher answers (${version || 'a development build'})`
  if (tokenActive) return { ok: true, text: `${answers}, and SolidTrace accepts its token.` }

  return {
    ok: false,
    text: tokenError
      ? `${answers}, but SolidTrace refuses its token: ${tokenError}`
      : `${answers}, but SolidTrace refuses its token. An Admin makes a new Dispatcher's token in Settings → API tokens & MCP.`,
  }
}

export interface FactorySettingsValues {
  repository: string
  folder: string
  base_branch: string
  /**
   * The Project's Runs tell their agents to keep a list of their Agent
   * tasks. Absent when the Dispatcher does not know the field (an older
   * release), which refuses a save that sends it.
   */
  task_list?: boolean
}

export interface FactoryRoute {
  connection: string
  match: string
}

export interface FactorySchedule {
  id: string
  name: string
  cron: string
  time_zone: string
  base_branch: string
  paused: boolean
  next_at: string | null
  last_run: { id: string; state: string; fired_at: string; path: string } | null
  pause_path: string
  continue_path: string
}

export type FactorySectionData =
  | {
      settings: FactorySettingsValues | null
      routes: FactoryRoute[]
      schedules: FactorySchedule[]
      tracker_connections?: string[]
      error?: undefined
    }
  | { error: string }

export function routeMatchText(match: string): string {
  return match === '' ? 'Each other ticket (the default)' : `“${match}”`
}

export function scheduleNextText(schedule: Pick<FactorySchedule, 'paused' | 'next_at' | 'time_zone'>): string {
  if (schedule.paused) return 'Paused'
  if (!schedule.next_at) return 'None'

  const options: Intl.DateTimeFormatOptions = {
    month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23', timeZoneName: 'short',
  }
  const at = new Date(schedule.next_at)
  try {
    return new Intl.DateTimeFormat('en-US', { ...options, timeZone: schedule.time_zone || 'UTC' }).format(at)
  } catch {
    return new Intl.DateTimeFormat('en-US', { ...options, timeZone: 'UTC' }).format(at)
  }
}

export function factorySectionShown(
  current: FactorySectionData | undefined,
  last: FactorySectionData | undefined,
): FactorySectionData | undefined {
  return current ?? last
}

export interface FactorySectionPaths {
  path: string
  runs_path: string
  routes_path: string
}
