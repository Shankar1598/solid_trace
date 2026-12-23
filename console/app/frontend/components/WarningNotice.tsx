import { AlertTriangle } from 'lucide-react'
import type { ReactNode } from 'react'

export function WarningNotice({ children, notice, title }: { children: ReactNode; notice?: string; title?: string | null }) {
  return (
    <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm" data-notice={notice}>
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
      {title ? (
        <div className="min-w-0">
          <h2 className="font-medium">{title}</h2>
          <p className="break-words text-muted-foreground">{children}</p>
        </div>
      ) : <span>{children}</span>}
    </div>
  )
}
