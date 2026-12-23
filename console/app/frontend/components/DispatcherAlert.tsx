import { WarningNotice } from '@/components/WarningNotice'
import type { DispatcherNotice } from '@/lib/runs'

export function DispatcherAlert({ notice }: { notice: DispatcherNotice }) {
  return <WarningNotice notice={`dispatcher-${notice.state}`} title={notice.title}>{notice.message}</WarningNotice>
}
