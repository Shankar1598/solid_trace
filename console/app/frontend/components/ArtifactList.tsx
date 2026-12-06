import { usePage } from '@inertiajs/react'
import { FileText, Film, ImageOff } from 'lucide-react'
import { EvidenceViewer } from '@/components/EvidenceViewer'
import { cn } from '@/lib/utils'
import { evidenceBytesPath, evidenceKind, evidencePath, evidenceTitle, isPlainClick, type EvidenceFile } from '@/lib/evidenceFiles'
import { bytesText } from '@/lib/overview'
import type { SharedProps } from '@/types'

export function EvidenceThumb({ file, className }: { file: EvidenceFile; className?: string }) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  const mark = cn('flex items-center justify-center bg-muted text-muted-foreground', className)
  switch (evidenceKind(file).kind) {
    case 'deleted': return <span className={mark} title="Deleted" data-mark="deleted"><ImageOff className="h-4 w-4" aria-hidden /></span>
    case 'video': return <span className={mark} title="Video" data-mark="video"><Film className="h-4 w-4" aria-hidden /></span>
    case 'text':
      return (
        <span className={cn(mark, 'flex-col gap-1')} title="Text" data-mark="text">
          <FileText className="h-4 w-4" aria-hidden />
          <span className="font-mono text-xs">{bytesText(file.byte_size)}</span>
        </span>
      )
    case 'image': return <img src={evidenceBytesPath(slug, file.id)} alt="" loading="lazy" className={cn('bg-muted object-cover', className)} />
  }
}

/**
 * The tiles of some Evidence files, each a link to its page, and their
 * popup. A plain click opens the file in the popup (`openId`), whose
 * Previous and Next move through these files only; a click with Cmd,
 * Ctrl, Shift or the middle button opens its page, as a link does.
 */
export function EvidenceStrip({ files, openId, onOpenChange }: {
  files: EvidenceFile[]
  openId: string | null
  onOpenChange: (id: string | null) => void
}) {
  const slug = usePage<SharedProps>().props.current_org?.slug ?? ''
  return (
    <>
      <ul className="grid grid-cols-2 gap-3 sm:flex sm:flex-wrap" data-strip>
        {files.map(file => (
          <li key={file.id} data-evidence-file={file.id} className="min-w-0">
            <a
              href={evidencePath(slug, file.id)}
              onClick={e => {
                if (!isPlainClick(e)) return
                e.preventDefault()
                onOpenChange(file.id)
              }}
              className="flex flex-col gap-1 border p-1 text-xs hover:bg-muted/50 focus-visible:outline-2 focus-visible:outline-ring sm:w-40"
            >
              <EvidenceThumb file={file} className="h-24 w-full" />
              <span className="truncate" title={evidenceTitle(file)}>{evidenceTitle(file)}</span>
            </a>
          </li>
        ))}
      </ul>
      <EvidenceViewer files={files} openId={openId} onOpenChange={onOpenChange} />
    </>
  )
}

/** The Evidence files of a page, as a strip under a heading. */
export function EvidenceFileList({ files, openId, onOpenChange }: {
  files: EvidenceFile[]
  openId: string | null
  onOpenChange: (id: string | null) => void
}) {
  if (files.length === 0) return null
  return (
    <section aria-label="Evidence files" data-section="evidence-files" className="space-y-2">
      <h2 className="text-sm font-semibold">Evidence files</h2>
      <EvidenceStrip files={files} openId={openId} onOpenChange={onOpenChange} />
    </section>
  )
}
