import type { AgentSessionRow } from './agentSessions'
import type { StorageLike } from './recentQueries'
import type { SessionReviewRecord } from './reviewRecords'

export interface EvidenceFile {
  id: string
  caption: string | null
  content_type: string
  byte_size: number
  agent_session_id: string
  uploaded_by: string | null
  created_at: string
  deleted_at: string | null
}

export type EvidenceSession = Pick<AgentSessionRow, 'person' | 'run'> & {
  title: string | null
  repository: string | null
  folder: string | null
}

export interface EvidenceSessionGroup {
  session_id: string
  session: EvidenceSession | null
  review_record: SessionReviewRecord | null
  newest_at: string
  files: EvidenceFile[]
}

export interface EvidenceFilesProps {
  groups: EvidenceSessionGroup[]
  older: string | null
  before_at: string | null
  review_records_known: boolean
  event_store: { available: boolean; error?: string }
}

export const evidenceListPath = (slug: string, before?: string | null) =>
  before ? `/${slug}/evidence?${new URLSearchParams({ before })}` : `/${slug}/evidence`

export const evidencePath = (slug: string, id: string) => `/${slug}/evidence/${id}`

export const evidenceBytesPath = (slug: string, id: string) => `${evidencePath(slug, id)}/file`

export type EvidenceKind = { kind: 'deleted'; deletedAt: string } | { kind: StoredKind }

type StoredKind = 'video' | 'text' | 'image'

const kindOfType = (type: string): StoredKind => type.startsWith('video/') ? 'video' : type.startsWith('text/') ? 'text' : 'image'

export const evidenceKind = (file: Pick<EvidenceFile, 'content_type' | 'deleted_at'>): EvidenceKind =>
  file.deleted_at ? { kind: 'deleted', deletedAt: file.deleted_at } : { kind: kindOfType(file.content_type) }

const KIND_NAMES: Record<StoredKind, string> = { video: 'Video', text: 'Text', image: 'Screenshot' }

export function evidenceTitle(file: EvidenceFile): string {
  const kind = KIND_NAMES[kindOfType(file.content_type)]
  return file.caption ? `${kind}: ${file.caption}` : kind
}

const DAY_MS = 24 * 60 * 60 * 1000

const DELETED_DAY = new Intl.DateTimeFormat('en', { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' })

export function evidenceDeletedText(createdAt: string, deletedAt: string): string {
  const deleted = new Date(deletedAt)
  const days = Math.floor((deleted.getTime() - new Date(createdAt).getTime()) / DAY_MS)
  return `This evidence was deleted on ${DELETED_DAY.format(deleted)} by Evidence Retention, ${days} ${days === 1 ? 'day' : 'days'} after its upload.`
}

export function isPlainClick(e: { button: number; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; defaultPrevented: boolean }): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && !e.defaultPrevented
}

export function evidenceFileOfLink(href: string | undefined, slug: string, ids: string[]): string | null {
  if (!href) return null
  const absolute = /^https?:\/\//i.test(href)
  if (!absolute && !href.startsWith('/')) return null
  let url: URL
  try {
    url = new URL(href, THIS_CONSOLE)
  } catch {
    return null
  }
  if (!absolute && url.host !== THIS_CONSOLE.host) return null
  const [, org, id] = url.pathname.match(/^\/([^/]+)\/evidence\/([^/]+)\/?$/) ?? []
  return org === slug && ids.includes(id) ? id : null
}

const THIS_CONSOLE = new URL('http://console.invalid')

export const SPEEDS = ['0.25', '0.5', '1', '2'] as const

export type Speed = (typeof SPEEDS)[number]

const SPEED_KEY = 'solidtrace.evidenceVideo.speed'

export function readSpeed(storage: StorageLike | null): Speed {
  try {
    const kept = storage?.getItem(SPEED_KEY)
    return SPEEDS.find(speed => speed === kept) ?? '1'
  } catch {
    return '1'
  }
}

export function saveSpeed(storage: StorageLike | null, speed: Speed) {
  try {
    storage?.setItem(SPEED_KEY, speed)
  } catch {
    return
  }
}
