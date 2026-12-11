import { Head, Link, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import { ArrowLeft, Info, X } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { ArtifactBody } from '@/components/ArtifactViewer'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { Button, buttonVariants } from '@/components/ui/button'
import { agentSessionPath } from '@/lib/agentSessions'
import { artifactKind, artifactTitle, type Artifact } from '@/lib/artifacts'
import { bytesText } from '@/lib/overview'
import { sessionRecordPath, type SessionReviewRecord } from '@/lib/reviewRecords'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'

type ArtifactProps = Artifact & {
  review_record: SessionReviewRecord | null
  review_record_known: boolean
  list_path: string
}

export default function ArtifactShow({ artifact: file }: { artifact: ArtifactProps }) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const title = artifactTitle(file)
  const [details, setDetails] = useState(false)
  const kind = artifactKind(file).kind
  return (
    <DashboardLayout flush>
      <Head title={title} />
      <header className="flex h-12 shrink-0 items-center gap-2 border-b px-2" data-section="artifact-bar">
        <Link href={file.list_path} aria-label="Back to Artifacts" title="Artifacts" className={buttonVariants({ variant: 'ghost', size: 'icon-sm' })}>
          <ArrowLeft aria-hidden />
        </Link>
        <h1 className="min-w-0 flex-1 truncate text-sm font-medium" title={title} data-title>{title}</h1>
        <Button variant={details ? 'secondary' : 'ghost'} size="sm" onClick={() => setDetails(open => !open)} aria-expanded={details} aria-controls="artifact-facts">
          <Info aria-hidden /> Details
        </Button>
      </header>
      <div className="relative flex min-h-0 flex-1">
        <div className={cn('flex min-h-0 min-w-0 flex-1 justify-center', kind !== 'html' && 'overflow-y-auto p-6', kind === 'text' ? 'items-start' : kind !== 'html' && 'items-center-safe')}>
          <ArtifactBody file={file} fit="page" />
        </div>
        {details && <Facts file={file} slug={slug} onClose={() => setDetails(false)} />}
      </div>
    </DashboardLayout>
  )
}

function Facts({ file, slug, onClose }: { file: ArtifactProps; slug: string; onClose: () => void }) {
  const none = (text: string) => <span className="text-muted-foreground">{text}</span>
  const facts: [string, ReactNode][] = [
    ['Caption', file.caption ? <span className="whitespace-pre-wrap">{file.caption}</span> : none('No caption')],
    ['Type', <span className="font-mono text-xs">{file.content_type}</span>],
    ['Size', <span className="font-mono text-xs">{bytesText(file.byte_size)}</span>],
    ['Uploaded by', file.uploaded_by ?? none('Deleted user')],
    ['Uploaded', <time dateTime={file.created_at}>{format(new Date(file.created_at), 'MMM d, yyyy HH:mm')}</time>],
    ['Agent session', <Link href={agentSessionPath(slug, file.agent_session_id)} className="break-all font-mono text-xs underline underline-offset-2">{file.agent_session_id}</Link>],
    ['Review record', !file.review_record_known ? none('Not known') : file.review_record
      ? (
        <span>
          <Link href={sessionRecordPath(slug, file.review_record)} aria-label={`Review record, round ${file.review_record.round}`} className="underline underline-offset-2" data-review-record-link>
            Round {file.review_record.round}
          </Link>
          {' '}<span className="font-mono text-xs text-muted-foreground">{file.review_record.pr || 'No PR'}</span>
        </span>
      )
      : none('None')],
  ]
  return (
    <aside id="artifact-facts" aria-label="Details" className="absolute inset-0 z-10 overflow-y-auto bg-background sm:static sm:w-80 sm:shrink-0 sm:border-l" data-section="artifact-facts">
      <div className="flex items-center justify-between py-2 pr-2 pl-4">
        <h2 className="text-sm font-medium">Details</h2>
        <Button variant="ghost" size="icon-sm" onClick={onClose} aria-label="Close details">
          <X aria-hidden />
        </Button>
      </div>
      <dl className="space-y-4 px-4 pb-4 text-sm">
        {facts.map(([label, value]) => (
          <div key={label} className="min-w-0">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="mt-0.5 break-words">{value}</dd>
          </div>
        ))}
      </dl>
    </aside>
  )
}
