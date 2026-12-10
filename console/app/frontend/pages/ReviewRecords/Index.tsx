import { Link, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import { AlertTriangle, Bot, ClipboardCheck, GitPullRequest } from 'lucide-react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { StateLabel, railClass } from '@/components/StateSignal'
import { buttonVariants } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { agentSessionPath, agoText } from '@/lib/agentSessions'
import { prHref, prStateLabel, recordName, recordPath, type ListedReviewRecord } from '@/lib/reviewRecords'
import type { Tone } from '@/lib/runs'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'

type ReviewRecordsProps =
  | { on: false; can_turn_on: boolean; settings_path: string }
  | { on: true; settings_path: string; event_store: { available: boolean; error?: string }; rows: ListedReviewRecord[]; more: boolean }

const STATE_TONE: Record<string, Tone> = { open: 'info', merged: 'ok', closed: 'neutral' }

const DESCRIPTION = 'The newest Review record of each PR: what the reviews found, what happened to each finding, and what they missed.'

export default function ReviewRecordsIndex({ review_records: view }: { review_records: ReviewRecordsProps }) {
  return (
    <DashboardLayout>
      <PageHeader title="Review records" description={DESCRIPTION} />
      {view.on ? <RecordsList view={view} /> : <TurnOn canTurnOn={view.can_turn_on} settingsPath={view.settings_path} />}
    </DashboardLayout>
  )
}

function TurnOn({ canTurnOn, settingsPath }: { canTurnOn: boolean; settingsPath: string }) {
  return (
    <Card className="border-dashed" data-notice="agent-sessions-off">
      <CardContent className="flex flex-col items-center justify-center py-12 text-center">
        <ClipboardCheck className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
        <h2 className="text-lg font-medium">Agent sessions are off</h2>
        <p className="mb-4 max-w-md text-sm text-muted-foreground">
          Review records come with the Agent sessions that upload.{' '}
          {canTurnOn
            ? 'Turn them on in Settings → Agent sessions, with the repositories whose Agent sessions upload.'
            : 'An Admin of this Organization turns them on in Settings → Agent sessions.'}
        </p>
        <Link href={settingsPath} className={buttonVariants({ variant: canTurnOn ? 'default' : 'outline' })}>
          {canTurnOn ? 'Turn on Agent sessions' : 'Open the settings'}
        </Link>
      </CardContent>
    </Card>
  )
}

function RecordsList({ view }: { view: Extract<ReviewRecordsProps, { on: true }> }) {
  const { current_org } = usePage<SharedProps>().props
  const slug = current_org?.slug ?? ''
  const path = `/${slug}/review_records`
  if (!view.event_store.available) {
    return (
      <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm">
        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
        <span>{view.event_store.error}</span>
      </div>
    )
  }
  if (view.rows.length === 0) {
    return (
      <Card className="border-dashed" data-notice="no-review-records">
        <CardContent className="flex flex-col items-center justify-center py-12 text-center">
          <ClipboardCheck className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
          <h2 className="text-lg font-medium">No Review records</h2>
          <p className="max-w-md text-sm text-muted-foreground">
            The open-pr and update-pr skills of the solidtrace plugin end by writing the PR's Review record with solidtrace review final. It shows here when the Agent session uploads.
          </p>
        </CardContent>
      </Card>
    )
  }
  const now = new Date()
  return (
    <div className="space-y-2">
      <div className="overflow-x-auto border">
        <Table aria-label="Review records" className="table-fixed">
          <TableHeader>
            <TableRow>
              <TableHead className="pl-5">PR</TableHead>
              <TableHead className="w-44 max-sm:hidden">State</TableHead>
              <TableHead className="w-24 text-right">Round</TableHead>
              <TableHead className="w-24 text-right">Findings</TableHead>
              <TableHead className="w-16 text-right max-sm:hidden">Fixed</TableHead>
              <TableHead className="w-16 text-right max-sm:hidden">Missed</TableHead>
              <TableHead className="w-28 text-right max-lg:hidden">Not confirmed</TableHead>
              <TableHead className="w-32 max-md:hidden">Stored</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {view.rows.map(row => {
              const tone = STATE_TONE[row.pr_state?.state ?? ''] ?? 'neutral'
              return (
              <TableRow key={row.key} data-review-record={row.key} className={railClass(tone)}>
                <TableCell className="py-3 pl-5 align-top whitespace-normal" data-cell="pr">
                  <Link href={recordPath(path, { key: row.key })} title={row.pr || row.key} className="block truncate font-medium underline-offset-2 hover:underline">
                    {recordName(row.pr, row.pr_state) || <span className="font-normal text-muted-foreground">No PR</span>}
                  </Link>
                  <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                    {row.title && <span className="min-w-0 truncate text-foreground/80" title={row.title}>{row.title}</span>}
                    {prHref(row.pr) && (
                      <a href={prHref(row.pr)!} target="_blank" rel="noreferrer noopener" className="inline-flex items-center gap-1 underline-offset-2 hover:text-foreground hover:underline">
                        <GitPullRequest className="size-3" aria-hidden />Open the PR
                      </a>
                    )}
                    <span className="inline-flex items-center gap-1">
                      <Bot className="size-3" aria-hidden />
                      <Link href={agentSessionPath(slug, row.session_id)} className="font-mono underline-offset-2 hover:text-foreground hover:underline">
                        {row.session_id.slice(0, 8)}
                      </Link>
                    </span>
                  </div>
                </TableCell>
                <TableCell className="py-3 align-top max-sm:hidden" data-cell="state" title={row.pr_state?.error ?? undefined}>
                  {row.pr_state?.state && <StateLabel tone={tone} className="whitespace-normal">{prStateLabel(row.pr_state)}</StateLabel>}
                </TableCell>
                <TableCell className="py-3 text-right align-top font-mono text-sm tabular-nums" data-cell="round">
                  {row.round}
                  {row.earlier > 0 && <span className="block font-sans text-xs text-muted-foreground" title={`${row.earlier} earlier`}>({row.earlier} earlier)</span>}
                </TableCell>
                <TableCell className="py-3 text-right align-top" data-cell="findings">
                  <span className={cn('font-mono text-sm tabular-nums', row.findings === 0 && 'text-muted-foreground')}>{row.findings}</span>
                  {row.findings > 0 && (
                    <span aria-hidden className="mt-1.5 ml-auto flex h-1 w-14 gap-px overflow-hidden bg-muted">
                      <span className="bg-success" style={{ flexGrow: row.fixed }} />
                      <span className="bg-warning" style={{ flexGrow: row.missed }} />
                      <span style={{ flexGrow: Math.max(0, row.findings - row.fixed - row.missed) }} />
                    </span>
                  )}
                </TableCell>
                <TableCell className={cn('py-3 text-right align-top font-mono text-sm tabular-nums max-sm:hidden', row.fixed === 0 ? 'text-muted-foreground' : 'text-success')} data-cell="fixed">{row.fixed}</TableCell>
                <TableCell className={cn('py-3 text-right align-top font-mono text-sm tabular-nums max-sm:hidden', row.missed === 0 ? 'text-muted-foreground' : 'text-warning')} data-cell="missed">{row.missed}</TableCell>
                <TableCell className={cn('py-3 text-right align-top font-mono text-sm tabular-nums max-lg:hidden', row.confirmations_not_given === 0 ? 'text-muted-foreground' : 'text-warning')} data-cell="not-given">{row.confirmations_not_given}</TableCell>
                <TableCell className="py-3 align-top text-xs whitespace-nowrap text-muted-foreground max-md:hidden">
                  <time dateTime={row.stored_at} title={format(new Date(row.stored_at), 'MMM d, yyyy HH:mm')}>{agoText(row.stored_at, now)}</time>
                </TableCell>
              </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
      {view.more && <p className="text-xs text-muted-foreground">The {view.rows.length.toLocaleString()} PRs stored last.</p>}
    </div>
  )
}
