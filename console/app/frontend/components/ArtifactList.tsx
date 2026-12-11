import { usePage } from '@inertiajs/react'
import { AppWindow, FileText, Film, ImageOff } from 'lucide-react'
import { ArtifactViewer } from '@/components/ArtifactViewer'
import { Panel } from '@/components/Panel'
import { cn } from '@/lib/utils'
import { artifactBytesPath, artifactKind, artifactPath, artifactTitle, isPlainClick, type Artifact } from '@/lib/artifacts'
import { bytesText } from '@/lib/overview'
import type { SharedProps } from '@/types'

export function ArtifactThumb({ file, className }: { file: Artifact; className?: string }) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const mark = cn('flex items-center justify-center bg-muted text-muted-foreground', className)
  switch (artifactKind(file).kind) {
    case 'deleted': return <span className={mark} title="Deleted" data-mark="deleted"><ImageOff className="size-5" aria-hidden /></span>
    case 'video': return <span className={mark} title="Video" data-mark="video"><Film className="size-6" aria-hidden /></span>
    case 'html':
      return (
        <span className={cn(mark, 'flex-col gap-1')} title="Page" data-mark="html">
          <AppWindow className="size-5" aria-hidden />
          <span className="font-mono text-xs">{bytesText(file.byte_size)}</span>
        </span>
      )
    case 'text':
      return (
        <span className={cn(mark, 'flex-col gap-1')} title="Text" data-mark="text">
          <FileText className="size-5" aria-hidden />
          <span className="font-mono text-xs">{bytesText(file.byte_size)}</span>
        </span>
      )
    case 'image': return <img src={artifactBytesPath(slug, file.id, file.changed_at)} alt="" loading="lazy" className={cn('bg-muted object-cover', className)} />
  }
}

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
              className="group flex flex-col border bg-background text-xs transition-colors hover:border-foreground/40 focus-visible:outline-2 focus-visible:outline-ring sm:w-48"
            >
              <ArtifactThumb file={file} className="h-28 w-full border-b" />
              <span className="truncate px-2 py-1.5 group-hover:text-foreground" title={artifactTitle(file)}>{artifactTitle(file)}</span>
            </a>
          </li>
        ))}
      </ul>
      <ArtifactViewer files={files} openId={openId} onOpenChange={onOpenChange} />
    </>
  )
}

export function ArtifactList({ files, openId, onOpenChange }: {
  files: Artifact[]
  openId: string | null
  onOpenChange: (id: string | null) => void
}) {
  if (files.length === 0) return null
  return (
    <Panel title="Artifacts" actions={<span className="font-mono text-xs text-muted-foreground tabular-nums">{files.length}</span>} aria-label="Artifacts" data-section="artifacts">
      <div className="px-4 py-3">
        <ArtifactStrip files={files} openId={openId} onOpenChange={onOpenChange} />
      </div>
    </Panel>
  )
}
