import { Link, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import type { ReactNode } from 'react'
import { EvidenceDeletedNotice, EvidencePlayer, EvidenceText } from '@/components/EvidenceViewer'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { Card, CardContent } from '@/components/ui/card'
import { agentSessionPath } from '@/lib/agentSessions'
import { evidenceBytesPath, evidenceTitle, isText, isVideo, type EvidenceFile } from '@/lib/evidenceFiles'
import { bytesText } from '@/lib/overview'
import { sessionRecordPath, type SessionReviewRecord } from '@/lib/reviewRecords'
import type { SharedProps } from '@/types'

type EvidenceFileProps = EvidenceFile & {
  review_record: SessionReviewRecord | null
  review_record_known: boolean
  list_path: string
}

export default function EvidenceFileShow({ evidence_file: file }: { evidence_file: EvidenceFileProps }) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const title = evidenceTitle(file)
  const src = evidenceBytesPath(slug, file.id)
  return (
    <DashboardLayout>
      <PageHeader
        breadcrumbs={[{ label: 'Evidence files', href: file.list_path }, { label: title }]}
        title={<span className="break-words" data-title>{title}</span>}
        tabTitle={title}
      />
      <div className="space-y-4">
        {file.deleted_at
          ? <EvidenceDeletedNotice createdAt={file.created_at} deletedAt={file.deleted_at} />
          : isVideo(file)
            ? <EvidencePlayer src={src} title={title} className="max-h-[75vh]" />
            : isText(file)
              ? <EvidenceText src={src} />
              : <img src={src} alt={title} className="max-h-[75vh] max-w-full border object-contain" data-evidence="image" />}
        <Facts file={file} slug={slug} />
      </div>
    </DashboardLayout>
  )
}

function Facts({ file, slug }: { file: EvidenceFileProps; slug: string }) {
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
    <Card data-section="evidence-file-facts">
      <CardContent className="grid gap-x-6 gap-y-2 py-4 text-sm sm:grid-cols-2 lg:grid-cols-3">
        {facts.map(([label, value]) => (
          <div key={label} className="min-w-0">
            <div className="text-xs text-muted-foreground">{label}</div>
            <div className="break-words">{value}</div>
          </div>
        ))}
      </CardContent>
    </Card>
  )
}
