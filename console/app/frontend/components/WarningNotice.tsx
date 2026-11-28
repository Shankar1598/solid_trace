import { AlertTriangle } from 'lucide-react'
import type { ReactNode } from 'react'

/** A warning above a page's content, such as why a service did not answer. */
export function WarningNotice({ children, notice }: { children: ReactNode; notice?: string }) {
  return (
    <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm" data-notice={notice}>
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
      <span>{children}</span>
    </div>
  )
}
