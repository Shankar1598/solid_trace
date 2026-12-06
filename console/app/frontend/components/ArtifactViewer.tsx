import { Link, usePage } from '@inertiajs/react'
import { ChevronLeft, ChevronRight, ImageOff } from 'lucide-react'
import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { Button, buttonVariants } from '@/components/ui/button'
import { Markdown } from '@/components/Markdown'
import { Card, CardContent } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Segmented } from '@/components/ui/segmented'
import { evidenceBytesPath, evidenceDeletedText, evidenceKind, evidencePath, evidenceTitle, readSpeed, saveSpeed, SPEEDS, type EvidenceFile, type Speed } from '@/lib/evidenceFiles'
import { browserStorage } from '@/lib/recentQueries'
import { cn } from '@/lib/utils'
import type { SharedProps } from '@/types'

const SPEED_OPTIONS = SPEEDS.map(speed => ({ value: speed, label: `${speed}x` }))

/**
 * A video of an Evidence file, with the speed control under it. The speed
 * is kept for the next video. className caps the two together, and the
 * video shrinks to fit.
 */
function EvidencePlayer({ src, title, className }: { src: string; title: string; className?: string }) {
  const video = useRef<HTMLVideoElement>(null)
  const [speed, setSpeed] = useState(() => readSpeed(browserStorage()))
  useEffect(() => {
    if (!video.current) return
    video.current.defaultPlaybackRate = Number(speed)
    video.current.playbackRate = Number(speed)
  }, [speed])
  const change = (next: Speed) => {
    saveSpeed(browserStorage(), next)
    setSpeed(next)
  }
  return (
    <div className={cn('flex min-h-0 flex-col items-center gap-2', className)}>
      <video ref={video} src={src} controls preload="metadata" aria-label={title} className="min-h-0 max-w-full border bg-black" data-evidence="video" />
      <Segmented label="Speed" value={speed} options={SPEED_OPTIONS} onChange={change} />
    </div>
  )
}

/**
 * The text of a Markdown Evidence file, read from its bytes path, shown as
 * the PR body shows Markdown, in a panel of at most 72 characters a line.
 */
function EvidenceText({ src, className }: { src: string; className?: string }) {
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
  if (read === 'loading') return <p className="text-sm text-muted-foreground" data-evidence-text="loading">Loading the text.</p>
  if (read === 'failed') return <p className="text-sm text-destructive" data-evidence-text="error">Console cannot read the text of this file. Try again shortly.</p>
  return (
    // The panel scrolls with the keys too, so it takes the focus.
    <div tabIndex={0} className={cn('w-full max-w-[72ch] border p-4 focus-visible:outline-2 focus-visible:outline-ring', className)} data-evidence="text">
      <Markdown text={read.text} className="text-sm" />
    </div>
  )
}

/** The notice of an Evidence file that Evidence Retention deleted. */
function EvidenceDeletedNotice({ createdAt, deletedAt }: { createdAt: string; deletedAt: string }) {
  return (
    <Card className="border-dashed" data-notice="evidence-deleted">
      <CardContent className="flex items-center gap-2 py-6 text-sm text-muted-foreground">
        <ImageOff className="h-4 w-4 shrink-0" aria-hidden />
        {evidenceDeletedText(createdAt, deletedAt)}
      </CardContent>
    </Card>
  )
}

const FIT = {
  popup: { video: 'max-h-full', text: 'max-h-full overflow-y-auto', image: 'max-h-full' },
  page: { video: 'max-h-[75vh]', text: '', image: 'max-h-[75vh]' },
} as const

/**
 * What an Evidence file shows, by its kind: the notice of a deleted file,
 * the video with its speed control, the text of a Markdown file, or the
 * image. In the popup each fits the window; on the file's page, the page.
 */
export function EvidenceBody({ file, fit }: { file: EvidenceFile; fit: keyof typeof FIT }) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const src = evidenceBytesPath(slug, file.id)
  const shown = evidenceKind(file)
  switch (shown.kind) {
    case 'deleted': return <EvidenceDeletedNotice createdAt={file.created_at} deletedAt={shown.deletedAt} />
    case 'video': return <EvidencePlayer src={src} title={evidenceTitle(file)} className={FIT[fit].video} />
    case 'text': return <EvidenceText src={src} className={FIT[fit].text} />
    case 'image': return <img src={src} alt={evidenceTitle(file)} className={cn('max-w-full border object-contain', FIT[fit].image)} data-evidence="image" />
  }
}

/**
 * The popup of one Evidence file of `files`, the one whose id is `openId`:
 * the image fit to the window, the video with its speed control, the text
 * of a Markdown file, which scrolls in its panel, or the notice of a
 * deleted file; its whole caption; and the previous and the
 * next file (the buttons, or ← and →). Esc closes it. "More info" opens the
 * file's own page.
 */
export function EvidenceViewer({ files, openId, onOpenChange }: {
  files: EvidenceFile[]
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
    if ((e.target as HTMLElement).closest('video, [data-evidence="text"]')) return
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
          data-evidence-viewer={file.id}
        >
          <DialogHeader className="pr-8">
            <DialogTitle className="whitespace-pre-wrap [overflow-wrap:anywhere]">{evidenceTitle(file)}</DialogTitle>
            <DialogDescription data-position>{index + 1} of {files.length}</DialogDescription>
          </DialogHeader>
          {/* The file fits the space left by the caption, and at least 10rem: below that, the popup scrolls. */}
          <div className="flex min-h-40 flex-1 items-center justify-center">
            <EvidenceBody key={file.id} file={file} fit="popup" />
          </div>
          {/* Previous and Next in the centre, More info at the right; on a phone, More info under them. */}
          <div className="flex flex-col items-center gap-2 sm:grid sm:grid-cols-[1fr_auto_1fr]">
            {/* A button at the end stays focusable, so the focus stays in the popup for the arrows. */}
            <div className="flex items-center gap-2 sm:col-start-2" data-evidence-nav>
              <Button variant="outline" size="sm" onClick={() => move(-1)} disabled={index === 0} focusableWhenDisabled
                className="data-disabled:opacity-50" aria-label="Previous Evidence file">
                <ChevronLeft aria-hidden /> Previous
              </Button>
              <Button ref={next} variant="outline" size="sm" onClick={() => move(1)} disabled={index === files.length - 1} focusableWhenDisabled
                className="data-disabled:opacity-50" aria-label="Next Evidence file">
                Next <ChevronRight aria-hidden />
              </Button>
            </div>
            <Link href={evidencePath(slug, file.id)} className={cn(buttonVariants({ variant: 'outline', size: 'sm' }), 'sm:justify-self-end')} data-open-page>More info</Link>
          </div>
        </DialogContent>
      )}
    </Dialog>
  )
}
