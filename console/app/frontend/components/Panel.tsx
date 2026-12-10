import type { ComponentProps, ReactNode } from 'react'
import { cn } from '@/lib/utils'

export function Panel({ title, actions, className, children, ...section }: Omit<ComponentProps<'section'>, 'title'> & { title: ReactNode; actions?: ReactNode }) {
  return (
    <section className={cn('border bg-card', className)} {...section}>
      <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b px-4 py-2.5">
        <h2 className="text-sm font-semibold">{title}</h2>
        {actions}
      </header>
      {children}
    </section>
  )
}
