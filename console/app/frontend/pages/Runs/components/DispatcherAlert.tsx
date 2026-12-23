import { AlertTriangle } from 'lucide-react'
import type { DispatcherNotice } from '@/lib/runs'

export function DispatcherAlert({ notice }: { notice: DispatcherNotice }) {
  return (
    <div role="alert" data-notice={`dispatcher-${notice.state}`} className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
      <div className="min-w-0">
        <h2 className="font-medium">{notice.title}</h2>
        <p className="break-words text-muted-foreground">{notice.message}</p>
      </div>
    </div>
  )
}
