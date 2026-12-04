import { providerName } from '@/lib/integrations'
import type { IntegrationOption, Monitor } from './monitor'

export function notRunningSince(monitor: Pick<Monitor, 'enabled' | 'not_running_since'>): string | null {
  return monitor.enabled ? monitor.not_running_since : null
}

export const NO_MONITOR_STATUS = 'none'

export function monitorStatusItems(options: IntegrationOption[]): { value: string; label: string }[] {
  return [
    { value: NO_MONITOR_STATUS, label: 'None' },
    ...options.map(option => ({
      value: String(option.id),
      label: `${option.name} (${providerName(option.provider)})${option.enabled ? '' : ', off'}`,
    })),
  ]
}

export function monitorStatusParam(value: string | null): string {
  return !value || value === NO_MONITOR_STATUS ? '' : value
}
