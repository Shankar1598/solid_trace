import { useId, type ReactNode } from 'react'
import { Check, Loader2, Minus, X } from 'lucide-react'
import { cn } from '@/lib/utils'

export type StepState = 'done' | 'not_done' | 'unknown' | 'checking'

// A check from the server: undefined while it loads, null when Console could
// not ask.
export function stepState(done: boolean | null | undefined): StepState {
  if (done === undefined) return 'checking'
  if (done === null) return 'unknown'
  return done ? 'done' : 'not_done'
}

const MARK: Record<StepState, { label: string; icon: typeof Check; className: string }> = {
  done: { label: 'Done', icon: Check, className: 'border-success bg-success/10 text-success' },
  not_done: { label: 'Not done', icon: X, className: 'border-border text-muted-foreground' },
  unknown: { label: "Can't check now", icon: Minus, className: 'border-warning text-warning' },
  checking: { label: 'Checking', icon: Loader2, className: 'border-border text-muted-foreground [&_svg]:animate-spin motion-reduce:[&_svg]:animate-none' },
}

function StepMark({ state }: { state: StepState }) {
  const { label, icon: Icon, className } = MARK[state]
  return (
    <span role="img" aria-label={label} title={label} className={cn('flex size-7 shrink-0 items-center justify-center border', className)}>
      <Icon className="size-4" strokeWidth={2.5} />
    </span>
  )
}

// One step: a region named by its title, with its mark on a rail that joins
// it to the next step.
export function Step({ id, number, title, description, state, children }: {
  id?: string
  number: number
  title: string
  description: ReactNode
  state: StepState
  children: ReactNode
}) {
  const titleId = useId()
  return (
    <li className="group/step">
      <section id={id} aria-labelledby={titleId} className="grid scroll-mt-6 grid-cols-[1.75rem_minmax(0,1fr)] gap-x-4">
        <div className="flex flex-col items-center">
          <StepMark state={state} />
          <span aria-hidden className="mt-2 w-px flex-1 bg-border group-last/step:hidden" />
        </div>
        <div className="min-w-0 space-y-4 pb-10 group-last/step:pb-0">
          <header className="space-y-1">
            <p className="caps-label">Step {number}</p>
            <h2 id={titleId} className="text-base font-semibold leading-7">{title}</h2>
            <p className="text-sm text-muted-foreground">{description}</p>
            {state === 'unknown' && (
              <p className="text-xs text-warning">Console can't check this step now. Reload the page to try again.</p>
            )}
          </header>
          {children}
        </div>
      </section>
    </li>
  )
}
