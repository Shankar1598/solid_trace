import { Link, router, useForm } from '@inertiajs/react'
import { format } from 'date-fns'
import { Pencil, Trash2 } from 'lucide-react'
import { useState } from 'react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { MemoryWriterLink } from '@/components/MemoryWriterLink'
import { PageHeader } from '@/components/PageHeader'
import { Panel } from '@/components/Panel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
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
  current: MemoryFile | null
  history: WithPath<MemoryVersion>[]
  older_versions: boolean
  version: number | null
  error: string | null
  list_path: string
  project_list_path: string
  path: string
}

function when(time: string): string {
  return format(new Date(time), 'MMM d, HH:mm:ss')
}

export default function FactoryMemoryShow({ memory_file: view }: { memory_file: MemoryFileProps }) {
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
        {!view.error && state === 'deleted' && (
          <p className="text-sm text-muted-foreground" data-notice="deleted">
            This file is deleted. The Runs do not get it. Its history stays. To add it again, use Add a file on the Factory memory page.
          </p>
        )}
        <div className="flex flex-col gap-4 xl:grid xl:grid-cols-[minmax(0,1fr)_24rem] xl:items-start">
          <div className="min-w-0 space-y-4">
            {editing
              ? <Edit opened={editing} path={view.path} onDone={() => setEditing(null)} />
              : current && <Text current={current} />}
            {!view.error && <OpenVersion view={view} />}
          </div>
          {!view.error && <History view={view} />}
        </div>
      </div>
    </DashboardLayout>
  )
}

function Text({ current }: { current: MemoryFile }) {
  return (
    <Panel title="Text" actions={<span className="text-xs text-muted-foreground">Each Execution of a Run of the Project starts with this text.</span>} data-section="text">
      <pre className="max-h-[32rem] overflow-auto px-4 py-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-words" data-memory-text>{current.text}</pre>
    </Panel>
  )
}

function Edit({ opened, path, onDone }: { opened: MemoryFile; path: string; onDone: () => void }) {
  const form = useForm({ text: opened.text ?? '', base_version: opened.version })
  const errors = form.errors as Record<string, string | undefined>
  const save = (event: React.FormEvent) => {
    event.preventDefault()
    form.patch(path, { preserveState: 'errors', preserveScroll: true, onSuccess: onDone })
  }
  return (
    <Panel title={`Edit version ${opened.version}`} actions={<span className="text-xs text-muted-foreground">A save makes a new version by you. The next Execution of each Run of the Project gets it.</span>} data-section="edit">
      <div className="px-4 py-3">
        <form onSubmit={save} className="space-y-3">
          <Textarea aria-label="Text" value={form.data.text} onChange={e => form.setData('text', e.target.value)} rows={16} className="font-mono text-xs" />
          {errors.memory && <p role="alert" className="text-sm text-destructive" data-error="memory">{errors.memory}</p>}
          <div className="flex gap-2">
            <Button type="submit" disabled={form.processing}>Save</Button>
            <Button type="button" variant="outline" onClick={onDone}>Cancel</Button>
          </div>
        </form>
      </div>
    </Panel>
  )
}

function openRow(view: MemoryFileProps): { rows: HistoryRow<WithPath<MemoryVersion>>[]; open: HistoryRow<WithPath<MemoryVersion>> | undefined } {
  const rows = historyRows(view.history)
  return { rows, open: rows.find(row => row.version.version === view.version) ?? rows[0] }
}

function OpenVersion({ view }: { view: MemoryFileProps }) {
  const { open } = openRow(view)
  return open ? <VersionDiff row={open} /> : null
}

function History({ view }: { view: MemoryFileProps }) {
  const { rows, open } = openRow(view)
  return (
      <Panel title="History" className="xl:sticky xl:top-4" data-section="history">
          <div className="overflow-x-auto">
            <Table aria-label="History">
              <TableHeader>
                <TableRow>
                  <TableHead className="w-16 pl-4">Version</TableHead>
                  <TableHead>Change</TableHead>
                  <TableHead>Writer</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map(row => (
                  <TableRow key={row.version.version} data-version={row.version.version} data-open={row === open || undefined}
                    className={cn('align-top', row === open && 'bg-muted/60 shadow-[inset_3px_0_0_var(--color-foreground)]')}>
                    <TableCell className="pl-4">
                      <Link href={row.version.path} preserveScroll className="font-mono text-xs underline underline-offset-2">
                        {row.version.version}
                      </Link>
                    </TableCell>
                    <TableCell className="text-sm whitespace-normal">
                      {row.change}
                      {row.from && <span className="text-muted-foreground" data-base={row.version.base_version}> {row.from}</span>}
                      <time dateTime={row.version.written_at} className="block font-mono text-xs text-muted-foreground">{when(row.version.written_at)}</time>
                    </TableCell>
                    <TableCell className="text-sm break-words whitespace-normal" data-cell="writer"><MemoryWriterLink writer={row.version.writer} /></TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          {view.older_versions && (
            <p className="border-t px-4 py-2 text-xs text-muted-foreground" data-notice="older-versions">
              This file has older versions. The history shows only the newest {view.history.length}.
            </p>
          )}
      </Panel>
  )
}

function VersionDiff({ row }: { row: HistoryRow }) {
  const { version, before } = row
  const shown = before && !before.deleted ? before : null
  const lines = diffLines(shown?.text ?? '', version.text ?? '')
  return (
    <Panel title={`Version ${version.version}`} data-section="version" data-version-open={version.version}>
      <div className="space-y-3 px-4 py-3">
        <p className="text-xs text-muted-foreground">
          {row.change} by {writerText(version.writer)} at {when(version.written_at)}. The diff is against {shown ? `version ${shown.version}` : 'no file'}.
        </p>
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
      </div>
    </Panel>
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
