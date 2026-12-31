import { useState } from 'react'
import { ImageOff } from 'lucide-react'
import { cn } from '@/lib/utils'

// The files of a run stay where its sender keeps them, so a picture can need a sign-in there.
export function Screenshot({ src, alt, className, missing }: { src: string | null; alt: string; className?: string; missing?: string }) {
  const [failed, setFailed] = useState<string | null>(null)
  if (!src || failed === src) {
    return (
      <span className={cn('flex items-center justify-center gap-2 border border-dashed text-muted-foreground', className)}>
        <ImageOff className="h-4 w-4 shrink-0" aria-hidden />
        {missing ? <span className="text-xs">{missing}</span> : <span className="sr-only">No screenshot</span>}
      </span>
    )
  }
  return (
    <img key={src} src={src} alt={alt} loading="lazy" referrerPolicy="no-referrer" onError={() => setFailed(src)}
      className={cn('border bg-muted object-cover object-top', className)} />
  )
}
