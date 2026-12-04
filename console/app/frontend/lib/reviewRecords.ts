export type ReviewRecordRow = {
  key: string
  id: string
  session_id: string
  path: string
  version: number
  offset: number
  stored_at: string
  pr: string
  round: number
  title: string
  findings: number
  fixed: number
  missed: number
  confirmations_not_given: number
}

export type PrState = {
  title: string | null
  state: 'open' | 'merged' | 'closed' | null
  base: string | null
  merge_commit: string | null
  closed_at: string | null
  checked_at: string | null
  error: string | null
  after_review: AfterReview | null
}

export type AfterReview =
  | { status: 'known'; reviewed_head: string; commits: AfterReviewCommit[] }
  | { status: 'head_not_in_pr'; reviewed_head: string; commits: [] }
  | { status: 'no_reviewed_head'; reviewed_head: null; commits: [] }

export type AfterReviewCommit = { hash: string; at: string; subject: string }

export type ListedReviewRecord = ReviewRecordRow & { earlier: number; pr_state: PrState | null }

export function recordName(pr: string, prState: PrState | null | undefined): string {
  return prState?.title || pr
}

const PR_STATE_LABELS = { open: 'Open', merged: 'Merged', closed: 'Closed' } as const

export function prStateLabel(prState: PrState | null | undefined): string {
  if (!prState?.state) return ''
  const after = prState.after_review?.status === 'known' ? prState.after_review.commits.length : 0
  return PR_STATE_LABELS[prState.state] + (after > 0 ? ` · ${after} after review` : '')
}

export function shortHash(hash: string): string {
  return hash.slice(0, 12)
}

export function afterReviewLine(afterReview: AfterReview | null | undefined): string | null {
  switch (afterReview?.status) {
    case 'known': {
      const n = afterReview.commits.length
      if (n === 0) return 'no new commits'
      return `${n} ${n === 1 ? 'commit' : 'commits'} that no review saw`
    }
    case 'head_not_in_pr':
      return `the PR no longer has the reviewed head ${shortHash(afterReview.reviewed_head)}: a rebase or a force-push after the review`
    case 'no_reviewed_head':
      return 'not known: the Review record has no reviewed head'
    default:
      return null
  }
}

export function prStateLine(prState: PrState | null | undefined, time: (iso: string) => string): string | null {
  switch (prState?.state) {
    case 'merged':
      return [
        'Merged',
        prState.base && `into ${prState.base}`,
        prState.closed_at && `at ${time(prState.closed_at)}`,
        prState.merge_commit && `as ${shortHash(prState.merge_commit)}`,
      ].filter(Boolean).join(' ')
    case 'closed':
      return prState.closed_at ? `Closed at ${time(prState.closed_at)}` : 'Closed'
    case 'open':
      return prState.checked_at ? `Open (checked ${time(prState.checked_at)})` : 'Open'
    default:
      return null
  }
}

export type SessionReviewRecord = { id: string; pr: string; round: number }

export type ReviewRound = { id: string; session_id: string; path: string; version: number; offset: number; round: number; stored_at: string }

export type RecordEvent = {
  type: string
  run?: number | null
  decision?: string
  why?: string
  tradeoffs?: string
  approved_by?: string
  verdict?: string
  pushed_back?: boolean | null
  said?: string
  asks?: string
  found?: string
  changed?: string[] | null
  files?: string[] | null
  commit?: unknown
  source?: string
}

export type RecordFinding = {
  id: string
  run?: number | null
  after_run?: number | null
  found_by?: { kind?: string; name?: string } | null
  kind?: string | null
  severity?: string | null
  category?: string | null
  file?: string | null
  line?: number | null
  title?: string | null
  scenario?: string | null
  events?: RecordEvent[] | null
  outcome?: string
  confidence?: string
}

export type RecordReview = {
  run: number
  block_run?: number | null
  skill?: string | null
  trigger?: string | null
  stage?: string | null
  step?: string | null
  skipped?: string | null
  base?: string | null
  head?: string | null
  plugin?: string | null
  cost?: { seconds: number; input_tokens: number; output_tokens: number; cache_read_tokens: number; cache_creation_tokens: number } | null
  dropped?: { reviewer: string; title: string; why: string }[] | null
  reviewers?: { name?: string; model?: string; effort?: string }[] | null
  verifier?: { model?: string; effort?: string } | null
}

export type RecordConfirmation = { id: string; run?: number; reviewer?: string; ask?: string; given?: boolean | null }

export type Story = { started_from?: string; changes?: string[]; reviews?: string[]; after_review?: string[]; sessions?: string[] }

export type ReviewRecord = {
  version: number
  pr?: string | null
  pr_body?: string | null
  round?: number
  notes_by?: { model: string; effort: string; plugin: string | null } | null
  sessions?: { id: string; title?: string }[] | null
  story?: Story | null
  reviews?: RecordReview[] | null
  findings?: RecordFinding[] | null
  confirmations?: RecordConfirmation[] | null
}

export function prHref(pr: string): string | null {
  try {
    const url = new URL(pr)
    return url.protocol === 'https:' || url.protocol === 'http:' ? url.href : null
  } catch {
    return null
  }
}

export function recordPath(listPath: string, which: { key: string } | { id: string }): string {
  const search = new URLSearchParams('key' in which ? { key: which.key } : { id: which.id })
  return `${listPath}/record?${search}`
}

export function sessionRecordPath(slug: string, record: SessionReviewRecord): string {
  return recordPath(`/${slug}/review_records`, { id: record.id })
}

export function foundByText(finding: RecordFinding): string {
  const by = finding.found_by
  if (!by?.kind) return 'unknown'
  return by.name ? `${by.kind} ${by.name}` : by.kind
}

export function missedByTheReviews(finding: RecordFinding): boolean {
  return ['person', 'agent', 'test'].includes(finding.found_by?.kind ?? '')
}

export function decisionText(event: RecordEvent): string | null {
  switch (event.type) {
    case 'found':
      return null
    case 'refound':
      return event.run != null ? `found again in run ${event.run}` : 'found again'
    case 'triage':
      return event.decision || 'triage'
    case 'verify':
      if (event.pushed_back) return 'verifier pushed back'
      return event.verdict ? `verifier ${event.verdict.toLowerCase()}` : 'verified'
    case 'person':
      return event.asks ? `person asks ${event.asks}` : 'person'
    case 'agent':
      return event.changed?.length ? 'agent changed it' : 'agent answered'
    case 'fix':
      return 'fixed'
    default:
      return event.type
  }
}

export function decisionsOf(finding: RecordFinding): string[] {
  return (finding.events ?? []).map(decisionText).filter((text): text is string => text !== null)
}

export function eventWords(event: RecordEvent): string[] {
  const words: string[] = []
  if (event.said) words.push(`“${event.said}”`)
  if (event.why) words.push(event.why)
  if (event.tradeoffs) words.push(event.tradeoffs)
  if (event.found) words.push(event.found)
  const files = event.files ?? event.changed
  if (files?.length) words.push(files.join(', '))
  return words
}

export function givenText(given: boolean | null | undefined): string {
  if (given === true) return 'Given'
  if (given === false) return 'Not given'
  return 'Not known'
}

export function runHasNoData(review: RecordReview): boolean {
  return review.block_run == null && !review.skill && !review.stage && !review.step && !review.skipped && !review.reviewers?.length && !review.verifier
}

export function reviewersText(review: RecordReview): string {
  return (review.reviewers ?? [])
    .map(r => [r.model, r.effort].filter(Boolean).length ? `${r.name ?? '?'} (${[r.model, r.effort].filter(Boolean).join(', ')})` : r.name ?? '?')
    .join(', ')
}
