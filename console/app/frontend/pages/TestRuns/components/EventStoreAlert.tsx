import { AlertTriangle } from 'lucide-react'
import type { EventStoreState } from '@/lib/performance'

export function EventStoreAlert({ state }: { state: EventStoreState }) {
  if (state.available) return null
  return (
    <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
      <span>{state.error}</span>
    </div>
  )
}
