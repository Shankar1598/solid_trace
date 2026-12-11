import type { AgentSessionRow } from './agentSessions'
import type { StorageLike } from './recentQueries'
import type { SessionReviewRecord } from './reviewRecords'

export interface Artifact {
  id: string
  caption: string | null
  content_type: string
  byte_size: number
  agent_session_id: string
  uploaded_by: string | null
  created_at: string
  changed_at: string | null
  deleted_at: string | null
  deleted_by: string | null
  chapters: Chapter[] | null
}

export interface Chapter {
  start_ms: number
  title: string
}

export interface ChapterSpan extends Chapter {
  from: number
  width: number
}

export function chapterSpans(chapters: Chapter[], durationMs: number): ChapterSpan[] {
  const at = (ms: number) => Math.min(Math.max(ms / durationMs, 0), 1)
  return chapters.map((chapter, i) => {
    const from = at(chapter.start_ms)
    const to = at(chapters[i + 1]?.start_ms ?? durationMs)
    return { ...chapter, from, width: Math.max(to - from, 0) }
  })
}

export function chapterAt(chapters: Chapter[], ms: number): number {
  const next = chapters.findIndex(chapter => chapter.start_ms > ms)
  return next === -1 ? chapters.length - 1 : next - 1
}

export function videoClock(ms: number): string {
  const seconds = Math.floor(ms / 1000)
  const [h, m, s] = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
  const two = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${two(m)}:${two(s)}` : `${m}:${two(s)}`
}

export type ArtifactSession = Pick<AgentSessionRow, 'person' | 'run'> & {
  title: string | null
  repository: string | null
  folder: string | null
}

export interface ArtifactSessionGroup {
  session_id: string
  session: ArtifactSession | null
  review_record: SessionReviewRecord | null
  newest_at: string
  files: Artifact[]
}

export interface ArtifactsProps {
  groups: ArtifactSessionGroup[]
  older: string | null
  before_at: string | null
  review_records_known: boolean
  event_store: { available: boolean; error?: string }
}

export const artifactListPath = (slug: string, before?: string | null) =>
  before ? `/${slug}/artifacts?${new URLSearchParams({ before })}` : `/${slug}/artifacts`

export const artifactPath = (slug: string, id: string) => `/${slug}/artifacts/${id}`

// v0.30.1 let browsers keep the bytes of /file for a year, so a changed file needs a URL of its own.
export const artifactBytesPath = (slug: string, id: string, changedAt: string | null) =>
  changedAt ? `${artifactPath(slug, id)}/file?${new URLSearchParams({ v: changedAt })}` : `${artifactPath(slug, id)}/file`

export type ArtifactKind = { kind: 'deleted'; deletedAt: string } | { kind: StoredKind }

type StoredKind = 'video' | 'html' | 'text' | 'image'

const kindOfType = (type: string): StoredKind =>
  type.startsWith('video/') ? 'video' : type === 'text/html' ? 'html' : type.startsWith('text/') ? 'text' : 'image'

export const artifactKind = (file: Pick<Artifact, 'content_type' | 'deleted_at'>): ArtifactKind =>
  file.deleted_at ? { kind: 'deleted', deletedAt: file.deleted_at } : { kind: kindOfType(file.content_type) }

const KIND_NAMES: Record<StoredKind, string> = { video: 'Video', html: 'Page', text: 'Text', image: 'Screenshot' }

export function artifactTitle(file: Artifact): string {
  const kind = KIND_NAMES[kindOfType(file.content_type)]
  return file.caption ? `${kind}: ${file.caption}` : kind
}

const DAY_MS = 24 * 60 * 60 * 1000

const DELETED_DAY = new Intl.DateTimeFormat('en', { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' })

export function artifactDeletedText(createdAt: string, deletedAt: string, deletedBy: string | null): string {
  const deleted = new Date(deletedAt)
  if (deletedBy) return `This Artifact was deleted on ${DELETED_DAY.format(deleted)} by ${deletedBy}.`
  const days = Math.floor((deleted.getTime() - new Date(createdAt).getTime()) / DAY_MS)
  return `This Artifact was deleted on ${DELETED_DAY.format(deleted)} by Artifact Retention, ${days} ${days === 1 ? 'day' : 'days'} after its upload.`
}

export function isPlainClick(e: { button: number; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; defaultPrevented: boolean }): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && !e.defaultPrevented
}

export function artifactOfLink(href: string | undefined, slug: string, ids: string[]): string | null {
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
  const [, org, id] = url.pathname.match(/^\/([^/]+)\/(?:artifacts|evidence)\/([^/]+)\/?$/) ?? []
  return org === slug && ids.includes(id) ? id : null
}

const THIS_CONSOLE = new URL('http://console.invalid')

export const SPEEDS = ['0.25', '0.5', '1', '2'] as const

export type Speed = (typeof SPEEDS)[number]

const SPEED_KEY = 'solidtrace.artifactVideo.speed'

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
