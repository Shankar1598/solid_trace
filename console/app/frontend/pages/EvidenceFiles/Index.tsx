import { Link, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import { AlertTriangle, ChevronRight, Images } from 'lucide-react'
import { useState } from 'react'
import { EvidenceStrip } from '@/components/EvidenceFileList'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { Card, CardContent } from '@/components/ui/card'
import { agentSessionPath, whoText } from '@/lib/agentSessions'
import { evidenceListPath, type EvidenceFilesProps, type EvidenceSessionGroup } from '@/lib/evidenceFiles'
import { sessionRecordPath } from '@/lib/reviewRecords'
import type { SharedProps } from '@/types'

const DESCRIPTION = 'The screenshots, videos and Markdown files that agents uploaded to prove their PRs, by Agent session, newest first.'

export default function EvidenceFilesIndex({ groups, older, before_at, review_records_known, event_store }: EvidenceFilesProps) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  // One open file for the page: each session's popup finds it only in its own files.
  const [openId, setOpenId] = useState<string | null>(null)
  return (
    <DashboardLayout>
      <PageHeader title="Evidence files" description={DESCRIPTION} />
      {before_at && (
        <p className="mb-4 flex flex-wrap gap-x-4 gap-y-1 text-sm text-muted-foreground" data-notice="older-page">
          <span>Agent sessions with their newest upload before {format(new Date(before_at), 'MMM d, HH:mm')}.</span>
          <Link href={evidenceListPath(slug)} className="text-foreground underline underline-offset-2">Newest sessions</Link>
        </p>
      )}
      {!event_store.available && (
        <div role="alert" className="mb-4 flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm" data-notice="event-store-error">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
          <span>{event_store.error}</span>
        </div>
      )}
      {event_store.available && !review_records_known && groups.length > 0 && (
        <div role="alert" className="mb-4 flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm" data-notice="review-records-unknown">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
          <span>EventStore cannot give the Review records now, so no session shows its Review record. Try again shortly.</span>
        </div>
      )}
      {groups.length === 0 && before_at && <p className="text-sm text-muted-foreground" data-notice="no-older-sessions">No older Agent sessions.</p>}
      {groups.length === 0 && !before_at && (
          <Card className="border-dashed" data-notice="no-evidence-files">
            <CardContent className="flex flex-col items-center justify-center py-12 text-center">
              <Images className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
              <h2 className="text-lg font-medium">No Evidence files</h2>
              <p className="max-w-md text-sm text-muted-foreground">
                To add a file, run <code className="font-mono text-xs">solidtrace evidence add FILE --caption TEXT</code>.
                The open-pr and update-pr skills of the solidtrace plugin do this for the checks of a PR.
              </p>
            </CardContent>
          </Card>
      )}
      {groups.length > 0 && (
          <div className="space-y-4">
            <div className="border-t">
              {groups.map(group => (
                <SessionBlock key={group.session_id} group={group} slug={slug} openId={openId} onOpenChange={setOpenId} />
              ))}
            </div>
            {older && (
              <Link href={evidenceListPath(slug, older)} className="inline-flex items-center gap-1 text-sm underline underline-offset-2" data-action="older-sessions">
                Older sessions
                <ChevronRight className="h-4 w-4" aria-hidden />
              </Link>
            )}
          </div>
      )}
    </DashboardLayout>
  )
}

function SessionBlock({ group, slug, openId, onOpenChange }: {
  group: EvidenceSessionGroup
  slug: string
  openId: string | null
  onOpenChange: (id: string | null) => void
}) {
  const { session, review_record: record, files } = group
  const title = session?.title
  const place = session?.repository ?? session?.folder
  return (
    <section aria-label={title ?? group.session_id} className="space-y-3 border-b py-4" data-session={group.session_id}>
      <div className="space-y-1">
        <div className="flex flex-col gap-0.5 sm:flex-row sm:items-baseline sm:justify-between sm:gap-4">
          <h2 className="min-w-0 truncate text-sm font-semibold" data-session-title>
            <Link href={agentSessionPath(slug, group.session_id)} title={title ?? group.session_id} className="underline-offset-2 hover:underline">
              {title ?? <span className="font-mono text-xs font-normal">{group.session_id.slice(0, 8)}</span>}
            </Link>
          </h2>
          <time dateTime={group.newest_at} className="shrink-0 font-mono text-xs text-muted-foreground" data-newest>
            {format(new Date(group.newest_at), 'MMM d, HH:mm')}
          </time>
        </div>
        <div className="flex flex-wrap gap-x-4 gap-y-0.5 text-xs text-muted-foreground" data-session-facts>
          {session && <span>{whoText(session)}</span>}
          {place && <span className="min-w-0 truncate font-mono">{place}</span>}
          {record && (
            <Link href={sessionRecordPath(slug, record)} className="text-foreground underline underline-offset-2" data-review-record-link>
              Review record, round {record.round}
            </Link>
          )}
          <span>{files.length === 1 ? '1 file' : `${files.length} files`}</span>
        </div>
      </div>
      <EvidenceStrip files={files} openId={openId} onOpenChange={onOpenChange} />
    </section>
  )
}
