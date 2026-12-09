import { Link, usePage } from '@inertiajs/react'
import { AppWindow, ChevronLeft, ChevronRight, ImageOff, TriangleAlert } from 'lucide-react'
import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { Button, buttonVariants } from '@/components/ui/button'
import { Markdown } from '@/components/Markdown'
import { Card, CardContent } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Segmented } from '@/components/ui/segmented'
import { artifactBytesPath, artifactDeletedText, artifactKind, artifactPath, artifactTitle, chapterAt, chapterSpans, readSpeed, saveSpeed, SPEEDS, videoClock, type Artifact, type Chapter, type Speed } from '@/lib/artifacts'
import { browserStorage } from '@/lib/recentQueries'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'

const SPEED_OPTIONS = SPEEDS.map(speed => ({ value: speed, label: `${speed}x` }))

/**
 * A video of an Artifact, with the speed control under it. The speed
 * is kept for the next video. A video with chapters also has its chapter
 * bar under it, and its list of chapters at the side, or under it on a
 * narrow screen. className caps them together, and the video shrinks to fit.
 */
function ArtifactPlayer({ src, title, chapters, className }: { src: string; title: string; chapters: Chapter[] | null; className?: string }) {
  const video = useRef<HTMLVideoElement>(null)
  const [speed, setSpeed] = useState(() => readSpeed(browserStorage()))
  const [timeMs, setTimeMs] = useState(0)
  const [durationMs, setDurationMs] = useState(0)
  useEffect(() => {
    if (!video.current) return
    video.current.defaultPlaybackRate = Number(speed)
    video.current.playbackRate = Number(speed)
  }, [speed])
  const change = (next: Speed) => {
    saveSpeed(browserStorage(), next)
    setSpeed(next)
  }
  const play = (chapter: Chapter) => {
    if (!video.current) return
    video.current.currentTime = chapter.start_ms / 1000
    setTimeMs(chapter.start_ms)
    // A browser can refuse to play, as before the viewer's first click: the video then waits at the chapter.
    video.current.play().catch(() => {})
  }
  const current = chapters ? chapterAt(chapters, timeMs) : -1
  return (
    <div className={cn('flex min-h-0 flex-col items-center gap-2 lg:flex-row lg:items-start lg:justify-center', className)}>
      <div className="flex min-h-0 max-w-full flex-col items-center gap-2 lg:max-h-full">
        <video
          ref={video} src={src} controls preload="metadata" aria-label={title} className="min-h-0 max-w-full border bg-black" data-artifact="video"
          onTimeUpdate={e => setTimeMs(e.currentTarget.currentTime * 1000)}
          onDurationChange={e => setDurationMs(Number.isFinite(e.currentTarget.duration) ? e.currentTarget.duration * 1000 : 0)}
        />
        {chapters && durationMs > 0 && (
          <div className="relative h-2 w-full shrink-0 bg-muted" data-chapter-bar>
            {chapterSpans(chapters, durationMs).map((span, i) => (
              <button
                key={i} type="button" title={`${videoClock(span.start_ms)} ${span.title}`} aria-label={`Play from chapter ${span.title}`} tabIndex={-1}
                onClick={() => play(span)}
                className={cn('absolute inset-y-0 border-l-2 border-background', i === current ? 'bg-primary' : 'bg-muted-foreground/40 hover:bg-muted-foreground/70')}
                style={{ left: `${span.from * 100}%`, width: `${span.width * 100}%` }}
              />
            ))}
          </div>
        )}
        <Segmented label="Speed" value={speed} options={SPEED_OPTIONS} onChange={change} />
      </div>
      {chapters && (
        <ol aria-label="Chapters" className="w-full max-w-md shrink-0 overflow-y-auto border text-sm lg:max-h-full lg:w-64" data-chapters>
          {chapters.map((chapter, i) => (
            <li key={i}>
              <button
                type="button" onClick={() => play(chapter)} aria-current={i === current ? 'true' : undefined}
                className={cn('flex w-full gap-3 px-3 py-1.5 text-left hover:bg-muted', i === current && 'bg-muted font-medium')}
              >
                <span className="shrink-0 font-mono text-xs leading-5 text-muted-foreground">{videoClock(chapter.start_ms)}</span>
                <span className="min-w-0 break-words">{chapter.title}</span>
              </button>
            </li>
          ))}
        </ol>
      )}
    </div>
  )
}

/**
 * The text of a Markdown Artifact, read from its bytes path, shown as
 * the PR body shows Markdown, in a panel of at most 72 characters a line.
 */
function ArtifactText({ src, className }: { src: string; className?: string }) {
  const [read, setRead] = useState<{ text: string } | 'loading' | 'failed'>('loading')
  useEffect(() => {
    const abort = new AbortController()
    setRead('loading')
    fetch(src, { signal: abort.signal, credentials: 'same-origin' })
      .then(answer => {
        if (!answer.ok) throw new Error(`${answer.status}`)
        return answer.text()
      })
      .then(text => setRead({ text }))
      .catch(() => {
        if (!abort.signal.aborted) setRead('failed')
      })
    return () => abort.abort()
  }, [src])
  if (read === 'loading') return <p className="text-sm text-muted-foreground" data-artifact-text="loading">Loading the text.</p>
  if (read === 'failed') return <p className="text-sm text-destructive" data-artifact-text="error">Console cannot read the text of this file. Try again shortly.</p>
  return (
    // The panel scrolls with the keys too, so it takes the focus.
    <div tabIndex={0} className={cn('w-full max-w-[72ch] border p-4 focus-visible:outline-2 focus-visible:outline-ring', className)} data-artifact="text">
      <Markdown text={read.text} className="text-sm" />
    </div>
  )
}

/** The notice of an Artifact that Artifact Retention deleted. */
function ArtifactDeletedNotice({ createdAt, deletedAt }: { createdAt: string; deletedAt: string }) {
  return (
    <Card className="border-dashed" data-notice="artifact-deleted">
      <CardContent className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
        <ImageOff className="h-4 w-4 shrink-0" aria-hidden />
        {artifactDeletedText(createdAt, deletedAt)}
      </CardContent>
    </Card>
  )
}

/**
 * The notice in place of an HTML page when Console is not on HTTPS. Over
 * plain HTTP a browser does not tell Console that a request comes from a
 * frame, so Console does not send the page (ADR 0028).
 */
function ArtifactHttpsNotice() {
  return (
    <Card className="border-dashed" data-notice="artifact-needs-https">
      <CardContent className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
        <AppWindow className="h-4 w-4 shrink-0" aria-hidden />
        Console shows an HTML page only when you open Console with HTTPS.
      </CardContent>
    </Card>
  )
}

/**
 * An HTML page in its sandboxed frame, with a warning above it. The page's
 * script can still send data to another host, for example by WebRTC
 * (ADR 0028), so a person must not type a secret in it.
 */
function ArtifactPage({ src, title, fit }: { src: string; title: string; fit: { box: string; frame: string } }) {
  return (
    <div className={cn('flex w-full flex-col gap-1', fit.box)}>
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground" data-notice="artifact-runs-script">
        <TriangleAlert className="h-3.5 w-3.5 shrink-0" aria-hidden />
        This page runs the agent's script. Do not type a password in it.
      </p>
      <iframe src={src} sandbox="allow-scripts" referrerPolicy="no-referrer" title={title} className={cn('w-full border bg-white', fit.frame)} data-artifact="html" />
    </div>
  )
}

const FIT = {
  popup: { video: 'max-h-full', html: { box: 'h-full', frame: 'min-h-0 flex-1' }, text: 'max-h-full overflow-y-auto', image: 'max-h-full' },
  page: { video: 'max-h-[75vh]', html: { box: '', frame: 'h-[80vh]' }, text: '', image: 'max-h-[75vh]' },
} as const

/**
 * What an Artifact shows, by its kind: the notice of a deleted file,
 * the video with its speed control, an HTML page in a sandboxed frame,
 * the text of a Markdown file, or the image. In the popup each fits the
 * window; on the file's page, the page.
 */
export function ArtifactBody({ file, fit }: { file: Artifact; fit: keyof typeof FIT }) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const src = artifactBytesPath(slug, file.id)
  const shown = artifactKind(file)
  switch (shown.kind) {
    case 'deleted': return <ArtifactDeletedNotice createdAt={file.created_at} deletedAt={shown.deletedAt} />
    case 'video': return <ArtifactPlayer src={src} title={artifactTitle(file)} chapters={file.chapters} className={FIT[fit].video} />
    case 'html': return window.isSecureContext
      ? <ArtifactPage src={src} title={artifactTitle(file)} fit={FIT[fit].html} />
      : <ArtifactHttpsNotice />
    case 'text': return <ArtifactText src={src} className={FIT[fit].text} />
    case 'image': return <img src={src} alt={artifactTitle(file)} className={cn('max-w-full border object-contain', FIT[fit].image)} data-artifact="image" />
  }
}

/**
 * The popup of one Artifact of `files`, the one whose id is `openId`:
 * the image fit to the window, the video with its speed control, an HTML
 * page or the text of a Markdown file, which scroll in their panel, or
 * the notice of a deleted file; its whole caption; and the previous and the
 * next file (the buttons, or ← and →). Esc closes it. "More info" opens the
 * file's own page.
 */
export function ArtifactViewer({ files, openId, onOpenChange }: {
  files: Artifact[]
  openId: string | null
  onOpenChange: (id: string | null) => void
}) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const index = files.findIndex(f => f.id === openId)
  const next = useRef<HTMLButtonElement>(null)
  const file = index >= 0 ? files[index] : null
  const move = (step: number) => {
    const to = files[index + step]
    if (to) onOpenChange(to.id)
  }
  const keys = (e: KeyboardEvent) => {
    // A video's own controls take the arrows to seek, and the text panel takes them to scroll.
    if ((e.target as HTMLElement).closest('video, [data-artifact="text"]')) return
    if (e.key === 'ArrowLeft') move(-1)
    else if (e.key === 'ArrowRight') move(1)
    else return
    e.preventDefault()
  }
  return (
    <Dialog open={file !== null} onOpenChange={open => !open && onOpenChange(null)}>
      {file && (
        <DialogContent
          onKeyDown={keys}
          // The first focus goes to Next, not to a video, so ← and → move between the files when the popup opens.
          initialFocus={next}
          // One height for every file, so Previous and Next stay where they are.
          className="flex h-[calc(100dvh-2rem)] flex-col overflow-y-auto sm:max-w-[min(72rem,calc(100%-2rem))]"
          data-artifact-viewer={file.id}
        >
          <DialogHeader className="pr-8">
            <DialogTitle className="whitespace-pre-wrap [overflow-wrap:anywhere]">{artifactTitle(file)}</DialogTitle>
            <DialogDescription data-position>{index + 1} of {files.length}</DialogDescription>
          </DialogHeader>
          {/* The file fits the space left by the caption, and at least 10rem: below that, the popup scrolls. */}
          <div className="flex min-h-40 flex-1 items-center justify-center">
            <ArtifactBody key={file.id} file={file} fit="popup" />
          </div>
          {/* Previous and Next in the centre, More info at the right; on a phone, More info under them. */}
          <div className="flex flex-col items-center gap-2 sm:grid sm:grid-cols-[1fr_auto_1fr]">
            {/* A button at the end stays focusable, so the focus stays in the popup for the arrows. */}
            <div className="flex items-center gap-2 sm:col-start-2" data-artifact-nav>
              <Button variant="outline" size="sm" onClick={() => move(-1)} disabled={index === 0} focusableWhenDisabled
                className="data-disabled:opacity-50" aria-label="Previous Artifact">
                <ChevronLeft aria-hidden /> Previous
              </Button>
              <Button ref={next} variant="outline" size="sm" onClick={() => move(1)} disabled={index === files.length - 1} focusableWhenDisabled
                className="data-disabled:opacity-50" aria-label="Next Artifact">
                Next <ChevronRight aria-hidden />
              </Button>
            </div>
            <Link href={artifactPath(slug, file.id)} className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'sm:justify-self-end')} data-open-page>More info</Link>
          </div>
        </DialogContent>
      )}
    </Dialog>
  )
}
