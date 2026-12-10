import { usePage } from '@inertiajs/react'
import { AppWindow, FileText, Film, ImageOff } from 'lucide-react'
import { ArtifactViewer } from '@/components/ArtifactViewer'
import { cn } from '@/lib/utils'
import { artifactBytesPath, artifactKind, artifactPath, artifactTitle, isPlainClick, type Artifact } from '@/lib/artifacts'
import { bytesText } from '@/lib/overview'
import type { SharedProps } from '@/types'

export function ArtifactThumb({ file, className }: { file: Artifact; className?: string }) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const mark = cn('flex items-center justify-center bg-muted text-muted-foreground', className)
  switch (artifactKind(file).kind) {
    case 'deleted': return <span className={mark} title="Deleted" data-mark="deleted"><ImageOff className="h-4 w-4" aria-hidden /></span>
    case 'video': return <span className={mark} title="Video" data-mark="video"><Film className="h-4 w-4" aria-hidden /></span>
    case 'html':
      return (
        <span className={cn(mark, 'flex-col gap-1')} title="Page" data-mark="html">
          <AppWindow className="h-4 w-4" aria-hidden />
          <span className="font-mono text-xs">{bytesText(file.byte_size)}</span>
        </span>
      )
    case 'text':
      return (
        <span className={cn(mark, 'flex-col gap-1')} title="Text" data-mark="text">
          <FileText className="h-4 w-4" aria-hidden />
          <span className="font-mono text-xs">{bytesText(file.byte_size)}</span>
        </span>
      )
    case 'image': return <img src={artifactBytesPath(slug, file.id)} alt="" loading="lazy" className={cn('bg-muted object-cover', className)} />
  }
}

/**
 * The tiles of some Artifacts, each a link to its page, and their
 * popup. A plain click opens the file in the popup (`openId`), whose
 * Previous and Next move through these files only; a click with Cmd,
 * Ctrl, Shift or the middle button opens its page, as a link does.
 */
export function ArtifactStrip({ files, openId, onOpenChange }: {
  files: Artifact[]
  openId: string | null
  onOpenChange: (id: string | null) => void
}) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  return (
    <>
      <ul className="grid grid-cols-2 gap-3 sm:flex sm:flex-wrap" data-strip>
        {files.map(file => (
          <li key={file.id} data-artifact={file.id} className="min-w-0">
            <a
              href={artifactPath(slug, file.id)}
              onClick={e => {
                if (!isPlainClick(e)) return
                e.preventDefault()
                onOpenChange(file.id)
              }}
              className="flex flex-col gap-1 border p-1 text-xs hover:bg-muted/50 focus-visible:outline-2 focus-visible:outline-ring sm:w-40"
            >
              <ArtifactThumb file={file} className="h-24 w-full" />
              <span className="truncate" title={artifactTitle(file)}>{artifactTitle(file)}</span>
            </a>
          </li>
        ))}
      </ul>
      <ArtifactViewer files={files} openId={openId} onOpenChange={onOpenChange} />
    </>
  )
}

/** The Artifacts of a page, as a strip under a heading. */
export function ArtifactList({ files, openId, onOpenChange }: {
  files: Artifact[]
  openId: string | null
  onOpenChange: (id: string | null) => void
}) {
  if (files.length === 0) return null
  return (
    <section aria-label="Artifacts" data-section="artifacts" className="space-y-2">
      <h2 className="text-sm font-semibold">Artifacts</h2>
      <ArtifactStrip files={files} openId={openId} onOpenChange={onOpenChange} />
    </section>
  )
}
