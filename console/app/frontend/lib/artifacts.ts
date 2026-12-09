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
  deleted_at: string | null
  /** The chapter markers of an MP4 video, in order. Null when it has none. */
  chapters: Chapter[] | null
}

export interface Chapter {
  start_ms: number
  title: string
}

/** One chapter on the chapter bar: where it starts and its part of the video, from 0 to 1. */
export interface ChapterSpan extends Chapter {
  from: number
  width: number
}

/**
 * The chapters of a video of `durationMs` on its chapter bar. A chapter
 * ends where the next one starts, and the last one at the end of the
 * video. A chapter past the end has no width.
 */
export function chapterSpans(chapters: Chapter[], durationMs: number): ChapterSpan[] {
  const at = (ms: number) => Math.min(Math.max(ms / durationMs, 0), 1)
  return chapters.map((chapter, i) => {
    const from = at(chapter.start_ms)
    const to = at(chapters[i + 1]?.start_ms ?? durationMs)
    return { ...chapter, from, width: Math.max(to - from, 0) }
  })
}

/** The index of the chapter that plays at `ms`, or -1 before the first one. */
export function chapterAt(chapters: Chapter[], ms: number): number {
  const next = chapters.findIndex(chapter => chapter.start_ms > ms)
  return next === -1 ? chapters.length - 1 : next - 1
}

/** A time in the video as `m:ss`, or `h:mm:ss` from one hour. */
export function videoClock(ms: number): string {
  const seconds = Math.floor(ms / 1000)
  const [h, m, s] = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
  const two = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${h}:${two(m)}:${two(s)}` : `${m}:${two(s)}`
}

/** The facts of an Agent session that EventStore gives, for the header of its group. */
export type ArtifactSession = Pick<AgentSessionRow, 'person' | 'run'> & {
  title: string | null
  repository: string | null
  folder: string | null
}

/** One Agent session of the Artifacts page, with its files. */
export interface ArtifactSessionGroup {
  session_id: string
  /** Null when EventStore cannot answer, or has not stored the session yet. */
  session: ArtifactSession | null
  review_record: SessionReviewRecord | null
  newest_at: string
  /** In upload order, the oldest first. */
  files: Artifact[]
}

export interface ArtifactsProps {
  groups: ArtifactSessionGroup[]
  /** The before of the next page, with older sessions. Null on the last page. */
  older: string | null
  /** The newest upload that this page starts before. Null on the first page. */
  before_at: string | null
  /** False when EventStore cannot give the Review records: then no session shows one. */
  review_records_known: boolean
  event_store: { available: boolean; error?: string }
}

export const artifactListPath = (slug: string, before?: string | null) =>
  before ? `/${slug}/artifacts?${new URLSearchParams({ before })}` : `/${slug}/artifacts`

export const artifactPath = (slug: string, id: string) => `/${slug}/artifacts/${id}`

export const artifactBytesPath = (slug: string, id: string) => `${artifactPath(slug, id)}/file`

/**
 * What an Artifact shows: the notice of a file that Artifact Retention
 * deleted, a video, an HTML page, the text of a Markdown file (EventStore
 * keeps another text body as text/markdown), or else an image.
 */
export type ArtifactKind = { kind: 'deleted'; deletedAt: string } | { kind: StoredKind }

type StoredKind = 'video' | 'html' | 'text' | 'image'

const kindOfType = (type: string): StoredKind =>
  type.startsWith('video/') ? 'video' : type.startsWith('text/html') ? 'html' : type.startsWith('text/') ? 'text' : 'image'

export const artifactKind = (file: Pick<Artifact, 'content_type' | 'deleted_at'>): ArtifactKind =>
  file.deleted_at ? { kind: 'deleted', deletedAt: file.deleted_at } : { kind: kindOfType(file.content_type) }

const KIND_NAMES: Record<StoredKind, string> = { video: 'Video', html: 'Page', text: 'Text', image: 'Screenshot' }

/** The name of a file by its kind and its caption, as the PR body names it. A deleted file keeps the name of what it was. */
export function artifactTitle(file: Artifact): string {
  const kind = KIND_NAMES[kindOfType(file.content_type)]
  return file.caption ? `${kind}: ${file.caption}` : kind
}

const DAY_MS = 24 * 60 * 60 * 1000

const DELETED_DAY = new Intl.DateTimeFormat('en', { year: 'numeric', month: 'short', day: 'numeric', timeZone: 'UTC' })

export function artifactDeletedText(createdAt: string, deletedAt: string): string {
  const deleted = new Date(deletedAt)
  const days = Math.floor((deleted.getTime() - new Date(createdAt).getTime()) / DAY_MS)
  return `This Artifact was deleted on ${DELETED_DAY.format(deleted)} by Artifact Retention, ${days} ${days === 1 ? 'day' : 'days'} after its upload.`
}

/**
 * Whether a click on a link to an Artifact opens the popup: the main
 * button with no Cmd, Ctrl, Shift or Alt. Any other click keeps the
 * browser's way, such as a new tab.
 */
export function isPlainClick(e: { button: number; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; defaultPrevented: boolean }): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey && !e.defaultPrevented
}

/**
 * The id of the Artifact in `ids` whose page `href` links, in the
 * Organization `slug`, or null. The link is `<console>/<slug>/artifacts/<id>`,
 * as `solidtrace artifact add` prints it, on any host: a Console can have
 * more than one address. A link from the root of this Console
 * (`/<slug>/artifacts/<id>`) counts too. The path must be exactly that, with
 * an optional `/` at the end. The old link `<console>/<slug>/evidence/<id>`,
 * which the PR bodies from before the rename of Evidence files have, counts too.
 */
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

// The name from before the rename of Evidence files: a viewer's browser keeps it.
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
