import { Link, router, useForm } from '@inertiajs/react'
import { format } from 'date-fns'
import { Pencil, Trash2 } from 'lucide-react'
import { useState } from 'react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { MemoryWriterLink } from '@/components/MemoryWriterLink'
import { PageHeader } from '@/components/PageHeader'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { WarningNotice } from '@/components/WarningNotice'
import { cn } from '@/lib/utils'
import {
  diffLines,
  fileState,
  historyRows,
  writerText,
  type HistoryRow,
  type MemoryFile,
  type MemoryVersion,
  type WithPath,
} from '@/lib/factoryMemory'

interface MemoryFileProps {
  project: { name: string; slug: string }
  name: string
  /** The file as it is now, with its text; null after a delete. */
  current: MemoryFile | null
  /** The newest versions with their text and the path of their version on this page, newest first. */
  history: WithPath<MemoryVersion>[]
  /** True when the file has versions that are older than history. */
  older_versions: boolean
  /** The version that the URL opens, or null for the newest. */
  version: number | null
  error: string | null
  /** The list with no filter, and the list of the file's Project. */
  list_path: string
  project_list_path: string
  /** Where the edit and the delete go. */
  path: string
}

function when(time: string): string {
  return format(new Date(time), 'MMM d, HH:mm:ss')
}

/**
 * The page of one Factory memory file: its text with edit and delete, its
 * history, and the diff of one version (the URL's, else the newest) to the
 * version before. The edit form stays open with its text when the
 * Dispatcher refuses the save or does not answer.
 */
export default function FactoryMemoryShow({ memory_file: view }: { memory_file: MemoryFileProps }) {
  // The version that the person opened to edit, or null.
  const [editing, setEditing] = useState<MemoryFile | null>(null)
  const current = view.current
  const state = fileState(current)
  const remove = () => {
    if (window.confirm(`Delete ${view.name}? The next Execution of each Run of ${view.project.name} does not get it. Its history stays.`)) {
      router.delete(view.path)
    }
  }
  return (
    <DashboardLayout>
      <PageHeader
        breadcrumbs={[
          { label: 'Factory memory', href: view.list_path },
          { label: view.project.name, href: view.project_list_path },
          { label: view.name },
        ]}
        title={<span className="font-mono">{view.name}</span>}
        tabTitle={view.name}
        badge={!view.error && (
          <span className="flex items-center gap-1.5">
            {current ? <Badge variant="count">Version {current.version}</Badge> : <Badge variant="error" data-mark="deleted">Deleted</Badge>}
            {state === 'two-writers' && <Badge variant="warn" data-mark="two-writers">Changed by two writers</Badge>}
          </span>
        )}
        description={current?.description}
        actions={current && !editing && (
          <span className="flex gap-2">
            <Button variant="outline" onClick={() => setEditing(current)} data-action="edit-memory"><Pencil aria-hidden /> Edit</Button>
            <Button variant="destructive" onClick={remove} data-action="delete-memory"><Trash2 aria-hidden /> Delete</Button>
          </span>
        )}
      />
      <div className="space-y-4">
        {view.error && <WarningNotice notice="dispatcher-error">{view.error}</WarningNotice>}
        {!view.error && state === 'two-writers' && (
          <div className="border border-warning/40 bg-warning/10 px-3 py-2 text-sm" data-notice="two-writers">
            Two writers changed this file from different versions. The history keeps the two versions. Compare them, then save the file to clear the mark.
          </div>
        )}
        {editing
          ? <Edit opened={editing} path={view.path} onDone={() => setEditing(null)} />
          : current && <Text current={current} />}
        {!view.error && state === 'deleted' && (
          <p className="text-sm text-muted-foreground" data-notice="deleted">
            This file is deleted. The Runs do not get it. Its history stays below. To add it again, use Add a file on the Factory memory page.
          </p>
        )}
        {!view.error && <History view={view} />}
      </div>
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

function Edit({ opened, path, onDone }: { opened: MemoryFile; path: string; onDone: () => void }) {
  // base_version: the Dispatcher refuses the save when a writer changed the file since the person opened it.
  const form = useForm({ text: opened.text ?? '', base_version: opened.version })
  const errors = form.errors as Record<string, string | undefined>
  const save = (event: React.FormEvent) => {
    event.preventDefault()
    form.patch(path, { preserveState: 'errors', preserveScroll: true, onSuccess: onDone })
  }
  return (
    <Card data-section="edit">
      <CardHeader className="pb-2">
        <CardTitle className="text-base">Edit version {opened.version}</CardTitle>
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
  const rows = historyRows(view.history)
  const open = rows.find(row => row.version.version === view.version) ?? rows[0]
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
                {rows.map(row => (
                  <TableRow key={row.version.version} data-version={row.version.version} data-open={row === open || undefined}
                    className={cn(row === open && 'bg-muted/60')}>
                    <TableCell>
                      <Link href={row.version.path} preserveScroll className="font-mono text-xs underline underline-offset-2">
                        {row.version.version}
                      </Link>
                    </TableCell>
                    <TableCell className="text-sm">
                      {row.change}
                      {row.from && <span className="text-muted-foreground" data-base={row.version.base_version}> {row.from}</span>}
                    </TableCell>
                    <TableCell className="text-sm" data-cell="writer"><MemoryWriterLink writer={row.version.writer} /></TableCell>
                    <TableCell className="font-mono text-xs whitespace-nowrap max-sm:hidden">
                      <time dateTime={row.version.written_at}>{when(row.version.written_at)}</time>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {view.older_versions && (
            <p className="mt-2 text-xs text-muted-foreground" data-notice="older-versions">
              This file has older versions. The history shows only the newest {view.history.length}.
            </p>
          )}
        </CardContent>
      </Card>
      {open && <VersionDiff row={open} />}
    </>
  )
}

function VersionDiff({ row }: { row: HistoryRow }) {
  const { version, before } = row
  const shown = before && !before.deleted ? before : null
  const lines = diffLines(shown?.text ?? '', version.text ?? '')
  return (
    <Card data-section="version" data-version-open={version.version}>
      <CardHeader className="pb-2">
        <CardTitle className="text-base">Version {version.version}</CardTitle>
        <p className="text-xs text-muted-foreground">
          {row.change} by {writerText(version.writer)} at {when(version.written_at)}. The diff is against {shown ? `version ${shown.version}` : 'no file'}.
        </p>
      </CardHeader>
      <CardContent>
        {lines === null ? (
          <div className="space-y-3">
            <p className="text-sm text-muted-foreground" data-notice="diff-too-large">This change is too large to show as a diff. The two texts are below.</p>
            {shown && <VersionText title={`Version ${shown.version}`} text={shown.text ?? ''} />}
            <VersionText title={`Version ${version.version}`} text={version.text ?? ''} />
          </div>
        ) : (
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
        )}
      </CardContent>
    </Card>
  )
}

function VersionText({ title, text }: { title: string; text: string }) {
  return (
    <div className="space-y-1">
      <div className="text-xs font-medium">{title}</div>
      <pre className="max-h-[32rem] overflow-auto bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-words">{text}</pre>
    </div>
  )
}
