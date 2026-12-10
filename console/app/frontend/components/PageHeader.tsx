import type { ReactNode } from 'react'
import { Head } from '@inertiajs/react'
import Breadcrumbs, { type BreadcrumbItem } from './Breadcrumbs'
import { cn } from '@/lib/utils'

interface PageHeaderProps {
  title: ReactNode
  badge?: ReactNode
  description?: ReactNode
  breadcrumbs?: BreadcrumbItem[]
  actions?: ReactNode
  tabTitle?: string
  className?: string
}

export function PageHeader({ title, badge, description, breadcrumbs, actions, tabTitle, className }: PageHeaderProps) {
  const tab = tabTitle ?? (typeof title === 'string' ? title : undefined)
  return (
    <header className={cn('mb-6 space-y-1.5', className)}>
      {tab && <Head title={tab} />}
      <div className="min-h-5">{breadcrumbs && <Breadcrumbs items={breadcrumbs} />}</div>
      <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
        <div className="min-w-0 space-y-1">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <h1 className="min-w-0 break-words text-xl font-semibold tracking-tight">{title}</h1>
            {badge}
          </div>
          {description && <div className="text-sm text-muted-foreground">{description}</div>}
        </div>
        {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
      </div>
    </header>
  )
}
