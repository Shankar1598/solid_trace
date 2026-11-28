import { Link, router, useForm, usePage } from '@inertiajs/react'
import { format } from 'date-fns'
import { AlertTriangle, Pencil, Trash2 } from 'lucide-react'
import { useState } from 'react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { PageHeader } from '@/components/PageHeader'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { cn } from '@/lib/utils'
import {
  changeText,
  diffLines,
  memoryFilePath,
  writerRunPath,
  writerText,
  type MemoryFile,
  type MemoryVersion,
} from '@/lib/factoryMemory'
import type { SharedProps } from '@/types'

interface MemoryFileProps {
  project: { name: string; slug: string }
  name: string
  /** The file as it is now, with its text; null after a delete. */
  current: MemoryFile | null
  /** Each version with its text, newest first. */
  history: MemoryVersion[]
  /** The version that the URL opens, or null for the newest. */
  version: number | null
  error: string | null
  list_path: string
  /** Where the edit and the delete go. */
  path: string
}

function when(time: string): string {
  return format(new Date(time), 'MMM d, HH:mm:ss')
}

/**
 * The page of one Factory memory file: its text with edit and delete, its
 * history, and the diff of one version (the URL's, else the newest) to the
 * version before.
 */
export default function FactoryMemoryShow({ memory_file: view }: { memory_file: MemoryFileProps }) {
  const [editing, setEditing] = useState(false)
  const current = view.current
  const remove = () => {
    if (window.confirm(`Delete ${view.name}? The next Execution of each Run of ${view.project.name} does not get it. Its history stays.`)) {
      router.delete(view.path)
    }
  }
  return (
    <DashboardLayout>
      <PageHeader
        breadcrumbs={[
          { label: 'Factory memory', href: view.list_path.split('?')[0] },
          { label: view.project.name, href: view.list_path },
          { label: view.name },
        ]}
        title={<span className="font-mono">{view.name}</span>}
        tabTitle={view.name}
        badge={
          <span className="flex items-center gap-1.5">
            {current ? <Badge variant="count">Version {current.version}</Badge> : <Badge variant="error" data-mark="deleted">Deleted</Badge>}
            {current?.two_writers && <Badge variant="warn" data-mark="two-writers">Changed by two writers</Badge>}
          </span>
        }
        description={current?.description}
        actions={current && !editing && (
          <span className="flex gap-2">
            <Button variant="outline" onClick={() => setEditing(true)} data-action="edit-memory"><Pencil aria-hidden /> Edit</Button>
            <Button variant="destructive" onClick={remove} data-action="delete-memory"><Trash2 aria-hidden /> Delete</Button>
          </span>
        )}
      />
      {view.error ? (
        <div role="alert" className="flex items-start gap-2 border border-warning/40 px-3 py-2 text-sm" data-notice="dispatcher-error">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
          <span>{view.error}</span>
        </div>
      ) : (
        <div className="space-y-4">
          {current?.two_writers && (
            <div className="border border-warning/40 bg-warning/10 px-3 py-2 text-sm" data-notice="two-writers">
              Two writers changed this file from different versions. The history keeps the two versions. Compare them, then save the file to clear the mark.
            </div>
          )}
          {current && (editing
            ? <Edit current={current} path={view.path} onDone={() => setEditing(false)} />
            : <Text current={current} />)}
          {!current && (
            <p className="text-sm text-muted-foreground" data-notice="deleted">
              This file is deleted. The Runs do not get it. Its history stays below. To add it again, use Add a file on the Factory memory page.
            </p>
          )}
          <History view={view} />
        </div>
      )}
    </DashboardLayout>
  )
}

function Text({ current }: { current: MemoryFile }) {
  return (
    <Card data-section="text">
      <CardHeader className="pb-2">
        <CardTitle className="text-base">Text</CardTitle>
        <p className="text-xs text-muted-foreground">Each Execution of a Run of the Project starts with this text.</p>
      </CardHeader>
      <CardContent>
        <pre className="max-h-[32rem] overflow-auto bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-words" data-memory-text>{current.text}</pre>
      </CardContent>
    </Card>
  )
}

function Edit({ current, path, onDone }: { current: MemoryFile; path: string; onDone: () => void }) {
  const form = useForm({ text: current.text ?? '' })
  const errors = form.errors as Record<string, string | undefined>
  const save = (event: React.FormEvent) => {
    event.preventDefault()
    form.patch(path, { preserveState: 'errors', preserveScroll: true, onSuccess: onDone })
  }
  return (
    <Card data-section="edit">
      <CardHeader className="pb-2">
        <CardTitle className="text-base">Edit</CardTitle>
        <p className="text-xs text-muted-foreground">A save makes a new version by you. The next Execution of each Run of the Project gets it.</p>
      </CardHeader>
      <CardContent>
        <form onSubmit={save} className="space-y-3">
          <Textarea aria-label="Text" value={form.data.text} onChange={e => form.setData('text', e.target.value)} rows={16} className="font-mono text-xs" />
          {errors.memory && <p role="alert" className="text-sm text-destructive" data-error="memory">{errors.memory}</p>}
          <div className="flex gap-2">
            <Button type="submit" disabled={form.processing}>Save</Button>
            <Button type="button" variant="outline" onClick={onDone}>Cancel</Button>
          </div>
        </form>
      </CardContent>
    </Card>
  )
}

function History({ view }: { view: MemoryFileProps }) {
  const { current_org } = usePage<SharedProps>().props
  const slug = current_org?.slug ?? ''
  const open = view.history.find(v => v.version === view.version) ?? view.history[0]
  return (
    <>
      <Card data-section="history">
        <CardHeader className="pb-2"><CardTitle className="text-base">History</CardTitle></CardHeader>
        <CardContent>
          <div className="overflow-x-auto border">
            <Table aria-label="History">
              <TableHeader>
                <TableRow>
                  <TableHead>Version</TableHead>
                  <TableHead>Change</TableHead>
                  <TableHead>Writer</TableHead>
                  <TableHead className="max-sm:hidden">Written</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {view.history.map(version => {
                  const runPath = writerRunPath(slug, version.writer)
                  return (
                    <TableRow key={version.version} data-version={version.version} data-open={version === open || undefined}
                      className={cn(version === open && 'bg-muted/60')}>
                      <TableCell>
                        <Link href={memoryFilePath(slug, view.project.slug, view.name, version.version)} preserveScroll
                          className="font-mono text-xs underline underline-offset-2">
                          {version.version}
                        </Link>
                      </TableCell>
                      <TableCell className="text-sm">
                        {changeText(version)}
                        {version.base_version > 0 && version.base_version !== version.version - 1 && (
                          <span className="text-muted-foreground" data-base={version.base_version}> from version {version.base_version}</span>
                        )}
                      </TableCell>
                      <TableCell className="text-sm" data-cell="writer">
                        {runPath
                          ? <Link href={runPath} className="font-mono text-xs underline underline-offset-2">{writerText(version.writer)}</Link>
                          : writerText(version.writer)}
                      </TableCell>
                      <TableCell className="font-mono text-xs whitespace-nowrap max-sm:hidden">
                        <time dateTime={version.written_at}>{when(version.written_at)}</time>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
        </CardContent>
      </Card>
      {open && <VersionDiff version={open} before={view.history.find(v => v.version === open.version - 1) ?? null} />}
    </>
  )
}

function VersionDiff({ version, before }: { version: MemoryVersion; before: MemoryVersion | null }) {
  const lines = diffLines(before?.text ?? '', version.text ?? '')
  const against = before && !before.deleted ? `version ${before.version}` : 'no file'
  return (
    <Card data-section="version" data-version-open={version.version}>
      <CardHeader className="pb-2">
        <CardTitle className="text-base">Version {version.version}</CardTitle>
        <p className="text-xs text-muted-foreground">
          {changeText(version)} by {writerText(version.writer)} at {when(version.written_at)}. The diff is against {against}.
        </p>
      </CardHeader>
      <CardContent>
        <pre className="max-h-[32rem] overflow-auto border font-mono text-xs" data-diff>
          {lines.length === 0 && <div className="px-3 py-1 text-muted-foreground">No text.</div>}
          {lines.map((line, i) => (
            <div key={i} data-line={line.kind}
              className={cn('px-3 whitespace-pre-wrap break-words',
                line.kind === 'added' && 'bg-success/10 text-success',
                line.kind === 'removed' && 'bg-destructive/10 text-destructive')}>
              <span className="mr-2 select-none text-muted-foreground" aria-hidden>{line.kind === 'added' ? '+' : line.kind === 'removed' ? '-' : ' '}</span>
              {line.text || ' '}
            </div>
          ))}
        </pre>
      </CardContent>
    </Card>
  )
}
