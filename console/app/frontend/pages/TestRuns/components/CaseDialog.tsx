import { ChevronLeft, ChevronRight, Image, Video } from 'lucide-react'
import { Button, buttonVariants } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { durationText, type TestCase } from '@/lib/testRuns'
import { Screenshot } from './Screenshot'

// One case with its screenshot. The buttons and the arrow keys go through the cases of the list.
export function CaseDialog({ title, cases, open, onOpen }: {
  title: string
  cases: TestCase[]
  open: number | null
  onOpen: (index: number | null) => void
}) {
  const found = open === null ? undefined : cases[open]
  const move = (by: number) => open !== null && cases[open + by] && onOpen(open + by)
  return (
    <Dialog open={found !== undefined} onOpenChange={opened => !opened && onOpen(null)}>
      {found && open !== null && (
        <DialogContent className="max-h-[94vh] overflow-y-auto sm:max-w-5xl"
          onKeyDown={event => {
            if (event.key === 'ArrowLeft') move(-1)
            if (event.key === 'ArrowRight') move(1)
          }}>
          <DialogHeader className="pr-10">
            <DialogTitle className="line-clamp-3 whitespace-pre-line break-words" title={found.title}>
              {found.case_id && <span className="mr-2 font-mono">{found.case_id}</span>}
              {found.title}
            </DialogTitle>
            <DialogDescription className="font-mono break-words">
              {[found.spec, `part ${found.batch}`, found.attempts && `${found.attempts} attempts`, durationText(found.duration_seconds)]
                .filter(Boolean).join(' · ')}
            </DialogDescription>
          </DialogHeader>
          <Screenshot src={found.screenshot} alt={`Screenshot of ${found.title}`} className="max-h-[55vh] min-h-40 w-full object-contain"
            missing={found.screenshot ? 'The picture did not load. Open it in a new tab: it can need a sign-in there.' : 'This case has no screenshot.'} />
          {found.error && (
            <pre className="max-h-60 overflow-auto border bg-muted p-3 font-mono text-xs break-words whitespace-pre-wrap">{found.error}</pre>
          )}
          <div className="flex flex-wrap items-center gap-2">
            {found.screenshot && (
              <a href={found.screenshot} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: 'outline' })}>
                <Image aria-hidden />
                Screenshot
              </a>
            )}
            {found.video && (
              <a href={found.video} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: 'outline' })}>
                <Video aria-hidden />
                Video
              </a>
            )}
            <span className="ml-auto text-muted-foreground">{title}: {open + 1} of {cases.length}</span>
            <Button variant="outline" disabled={open === 0} onClick={() => move(-1)}><ChevronLeft aria-hidden />Previous</Button>
            <Button variant="outline" disabled={open === cases.length - 1} onClick={() => move(1)}>Next<ChevronRight aria-hidden /></Button>
          </div>
        </DialogContent>
      )}
    </Dialog>
  )
}
