import { csrfToken } from '@/lib/apiTokens'
import { RunError, runFailure } from '@/lib/logs/api'
import type { MonitorSettings } from './monitor'

export interface PreviewGroup {
  group: Record<string, unknown>
  value: number | null
  baseline: number | null
  firing: boolean
}

export interface GroupsPreview {
  from: string
  to: string
  baseline_from: string | null
  baseline_to: string | null
  groups: PreviewGroup[]
}

export type PreviewSettings = Pick<MonitorSettings,
  'project_id' | 'language' | 'query' | 'compare' | 'baseline' | 'operator' | 'notify_by_group' | 'alert_on_no_data'> & {
  range_minutes: number
  threshold: number | null
  minimum: string
}

export async function fetchGroupsPreview(orgSlug: string, settings: PreviewSettings, signal?: AbortSignal): Promise<GroupsPreview> {
  let response: Response
  try {
    response = await fetch(`/${orgSlug}/monitors/preview_groups`, {
      method: 'POST',
      signal,
      credentials: 'same-origin',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json', 'X-CSRF-Token': csrfToken() },
      body: JSON.stringify({ monitor: settings }),
    })
  } catch (error) {
    if (signal?.aborted) throw error
    throw new RunError('Console could not be reached. Check your connection and try again.')
  }
  const body = await response.json().catch(() => null)
  if (response.ok && Array.isArray(body?.groups)) return body as GroupsPreview
  throw runFailure(body, response.status)
}
