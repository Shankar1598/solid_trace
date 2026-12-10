import type { ReactNode } from 'react'
import type { Tone } from '@/lib/runs'
import { cn } from '@/lib/utils'

const DOT: Record<Tone, string> = {
  neutral: 'border border-muted-foreground',
  info: 'bg-info',
  warn: 'bg-warning',
  error: 'bg-destructive',
  ok: 'bg-success',
}

const TEXT: Record<Tone, string> = {
  neutral: 'text-muted-foreground',
  info: 'text-info',
  warn: 'text-warning',
  error: 'text-destructive',
  ok: 'text-success',
}

const RAIL: Record<Tone, string> = {
  neutral: 'shadow-[inset_3px_0_0_var(--color-border)]',
  info: 'shadow-[inset_3px_0_0_var(--color-info)]',
  warn: 'shadow-[inset_3px_0_0_var(--color-warning)]',
  error: 'shadow-[inset_3px_0_0_var(--color-destructive)]',
  ok: 'shadow-[inset_3px_0_0_var(--color-success)]',
}

export function railClass(tone: Tone): string {
  return RAIL[tone]
}

export function StateDot({ tone, live = false, className }: { tone: Tone; live?: boolean; className?: string }) {
  return (
    <span aria-hidden className={cn('relative inline-flex size-2 shrink-0', className)}>
      {live && <span className={cn('absolute inset-0 animate-ping rounded-full opacity-60 motion-reduce:animate-none', DOT[tone])} />}
      <span className={cn('relative size-2 rounded-full', DOT[tone])} />
    </span>
  )
}

export function StateLabel({ tone, live, children, className }: { tone: Tone; live?: boolean; children: ReactNode; className?: string }) {
  return (
    <span className={cn('inline-flex items-center gap-2 text-sm font-medium whitespace-nowrap', TEXT[tone], className)}>
      <StateDot tone={tone} live={live} />
      {children}
    </span>
  )
}
