import { formatDistance } from 'date-fns'
import type { Issue } from '@/types'

export function issueAge(issue: Pick<Issue, 'first_seen_at'>, now = new Date()): string {
  return formatDistance(new Date(issue.first_seen_at), now).replace('about ', '')
}
