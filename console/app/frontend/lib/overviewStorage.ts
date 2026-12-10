import { bytesText } from './overview'

export interface OverviewStorage {
  whole_install: true
  local_bytes: number
  disk_limit_bytes: number
  limit_share: number | null
  disk_bytes: number
  free_bytes: number
  bucket: boolean
  bucket_bytes: number
  growth_bytes_per_day: number
  projected_local_bytes: number
  stays_under_limit: boolean
  days_until_limit: number | null
  old_files: {
    files: number
    local_bytes: number
    newest_day: string
    passes_retention_on: string | null
  } | null
}

export type StorageStatus = 'ok' | 'warning' | 'error'

export const NEAR_LIMIT_DAYS = 14
export const NEAR_LIMIT_SHARE = 0.8

export function limitStatus({ limit_share: share, days_until_limit: days }: OverviewStorage): StorageStatus {
  if (share !== null && share >= 1) return 'error'
  if (days !== null && (days < NEAR_LIMIT_DAYS || (share !== null && share >= NEAR_LIMIT_SHARE))) return 'warning'
  return 'ok'
}

export function diskFillsFirst(storage: OverviewStorage): boolean {
  return storage.disk_limit_bytes > 0 && storage.free_bytes < storage.disk_limit_bytes - storage.local_bytes
}

export function untilLimitText(storage: OverviewStorage): string {
  const days = storage.days_until_limit
  const steady = bytesText(storage.projected_local_bytes)
  if (storage.stays_under_limit) {
    return storage.bucket
      ? `Stays under the limit: about ${steady} at steady state, as Logs move to the bucket.`
      : `Stays under the limit: about ${steady} at steady state, as Retention deletes about as much as arrives.`
  }
  if (days === 0) return 'Past the limit now: the oldest days are being deleted.'
  if (days === null) return 'Nothing stored over the last 7 days, so no estimate.'
  const when = days > 365 ? 'Over a year' : `About ${days === 1 ? 'a day' : `${new Intl.NumberFormat('en').format(days)} days`}`
  return `${when} until the limit at this growth; steady state would be about ${steady}.`
}
