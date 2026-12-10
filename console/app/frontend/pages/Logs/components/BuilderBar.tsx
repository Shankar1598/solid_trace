import type { Builder } from '@/lib/logs/builder'

export type BuilderView =
  | { status: 'reading' }
  | { status: 'ready'; builder: Builder }

export function BuilderBar({ view }: { view: BuilderView }) {
  return (
    <span className="flex-1 text-[11px] text-muted-foreground">
      {view.status === 'reading' ? 'Reading the Query…' : <span className="hidden sm:inline">Each change in the Builder runs at once.</span>}
    </span>
  )
}
