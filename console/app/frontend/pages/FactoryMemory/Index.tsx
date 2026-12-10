import { Link, router, useForm } from '@inertiajs/react'
import { format } from 'date-fns'
import { BrainCircuit, FileText, Plus } from 'lucide-react'
import { useState } from 'react'
import DashboardLayout from '@/components/layouts/DashboardLayout'
import { MemoryWriterLink } from '@/components/MemoryWriterLink'
import { PageHeader } from '@/components/PageHeader'
import { Panel } from '@/components/Panel'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
import { WarningNotice } from '@/components/WarningNotice'
import { railClass } from '@/components/StateSignal'
import { agoText } from '@/lib/agentSessions'
import type { MemoryFile, WithPath } from '@/lib/factoryMemory'
import { cn } from '@/lib/utils'

interface FactoryMemoryProps {
  projects: { name: string; slug: string }[]
  filter: string | null
  files: WithPath<MemoryFile>[]
  index: string | null
  error: string | null
  list_path: string
}

const ALL = '__all'

const DESCRIPTION = 'The memory files that the Runs of each Project keep for their later Runs. Each Execution starts with the current files. A change here applies to the next Execution.'

export default function FactoryMemoryIndex({ factory_memory: view }: { factory_memory: FactoryMemoryProps }) {
  const [adding, setAdding] = useState(false)
  return (
    <DashboardLayout>
      <PageHeader
        title="Factory memory"
        description={DESCRIPTION}
        actions={view.projects.length > 0 && !adding && (
          <Button onClick={() => setAdding(true)} data-action="add-memory"><Plus aria-hidden /> Add a file</Button>
        )}
      />
      <div className="space-y-4">
        {adding && <AddFile view={view} onCancel={() => setAdding(false)} />}
        <Filter view={view} />
        {view.error && <WarningNotice notice="dispatcher-error">{view.error}</WarningNotice>}
        {!view.error && (view.files.length === 0 ? <NoFiles filtered={view.filter !== null} /> : <Files view={view} />)}
        {view.filter && view.index !== null && <MadeIndex index={view.index} />}
      </div>
    </DashboardLayout>
  )
}

function Filter({ view }: { view: FactoryMemoryProps }) {
  const path = view.list_path
  const items: Record<string, string> = Object.fromEntries([[ALL, 'All Projects'], ...view.projects.map(p => [p.slug, p.name])])
  const visit = (slug: string | null) => router.visit(slug ? `${path}?project=${encodeURIComponent(slug)}` : path)
  return (
    <div className="flex flex-wrap items-center gap-2">
      <div className="border">
        <Select value={view.filter ?? ALL} items={items} onValueChange={next => next && visit(next === ALL ? null : next)}>
          <SelectTrigger aria-label="Project" className="border-0"><SelectValue /></SelectTrigger>
          <SelectContent>
            {Object.entries(items).map(([value, text]) => <SelectItem key={value} value={value}>{text}</SelectItem>)}
          </SelectContent>
        </Select>
      </div>
      <span className="text-xs text-muted-foreground">{view.files.length.toLocaleString()} {view.files.length === 1 ? 'file' : 'files'}</span>
    </div>
  )
}

function NoFiles({ filtered }: { filtered: boolean }) {
  return (
    <Card className="border-dashed" data-notice="no-memory">
      <CardContent className="flex flex-col items-center justify-center py-12 text-center">
        <BrainCircuit className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
        <h2 className="text-lg font-medium">No Factory memory</h2>
        <p className="max-w-md text-sm text-muted-foreground">
          {filtered ? 'This Project has no memory files. ' : ''}
          A Run saves a memory file when Claude Code learns something that the later Runs of its Project must know. You can also add a file.
        </p>
      </CardContent>
    </Card>
  )
}

function when(time: string): string {
  return format(new Date(time), 'MMM d, HH:mm')
}

function Files({ view }: { view: FactoryMemoryProps }) {
  const projectNames = Object.fromEntries(view.projects.map(p => [p.slug, p.name]))
  return (
    <div className="overflow-x-auto border">
      <Table aria-label="Memory files" className="table-fixed">
        <TableHeader>
          <TableRow>
            <TableHead className="pl-4">File</TableHead>
            <TableHead className="w-44 max-lg:hidden">Project</TableHead>
            <TableHead className="w-40 max-md:hidden">Added</TableHead>
            <TableHead className="w-36">Changed</TableHead>
            <TableHead className="w-48 max-md:hidden">Last writer</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {view.files.map(file => (
            <TableRow key={`${file.project}/${file.name}`} data-memory={`${file.project}/${file.name}`}>
              <TableCell className={cn('py-3 pl-4 align-top whitespace-normal', file.two_writers && railClass('warn'))}>
                <div className="flex flex-wrap items-center gap-1.5">
                  <FileText className="size-3.5 shrink-0 text-muted-foreground" aria-hidden />
                  <Link href={file.path} className="font-mono text-sm font-medium underline-offset-2 hover:underline">
                    {file.name}
                  </Link>
                  {file.two_writers && <Badge variant="warn" data-mark="two-writers" title="Two writers changed this file from different versions. Save it to clear the mark.">Changed by two writers</Badge>}
                </div>
                {file.description && <div className="mt-1 line-clamp-2 max-w-[70ch] pl-5 text-sm text-foreground/80" title={file.description}>{file.description}</div>}
                <div className="mt-0.5 pl-5 text-xs text-muted-foreground lg:hidden">{projectNames[file.project] ?? file.project}</div>
              </TableCell>
              <TableCell className="py-3 align-top text-sm whitespace-normal max-lg:hidden">{projectNames[file.project] ?? file.project}</TableCell>
              <TableCell className="py-3 align-top text-xs whitespace-normal max-md:hidden">
                <time dateTime={file.added_at} title={when(file.added_at)} className="whitespace-nowrap text-muted-foreground">{agoText(file.added_at)}</time>
                <div className="truncate"><MemoryWriterLink writer={file.added_by} /></div>
              </TableCell>
              <TableCell className="py-3 align-top text-xs whitespace-nowrap">
                <time dateTime={file.changed_at} title={when(file.changed_at)}>{agoText(file.changed_at)}</time>
                <div className="mt-0.5"><Badge variant="count">Version {file.version}</Badge></div>
              </TableCell>
              <TableCell className="py-3 align-top text-sm break-words whitespace-normal max-md:hidden" data-cell="last-writer"><MemoryWriterLink writer={file.changed_by} /></TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}

function MadeIndex({ index }: { index: string }) {
  return (
    <Panel title={<span className="font-mono">MEMORY.md</span>} data-section="memory-index">
      <div className="space-y-2 px-4 py-3">
        <p className="text-xs text-muted-foreground">The Dispatcher makes this index from the files of the Project. Each Execution gets it. You cannot change it.</p>
        <pre className="max-h-96 overflow-auto border bg-muted/40 p-3 font-mono text-xs whitespace-pre-wrap break-words">{index || 'The index is empty.'}</pre>
      </div>
    </Panel>
  )
}

function AddFile({ view, onCancel }: { view: FactoryMemoryProps; onCancel: () => void }) {
  const form = useForm({ project: view.filter ?? view.projects[0]?.slug ?? '', name: '', text: '' })
  const errors = form.errors as Record<string, string | undefined>
  const items: Record<string, string> = Object.fromEntries(view.projects.map(p => [p.slug, p.name]))
  const submit = (event: React.FormEvent) => {
    event.preventDefault()
    form.post(view.list_path, { preserveState: 'errors', preserveScroll: true })
  }
  return (
    <Panel title="Add a memory file" data-section="add-memory">
      <div className="px-4 py-3">
        <form onSubmit={submit} className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-1">
              <Label htmlFor="memory-project">Project</Label>
              <Select value={form.data.project} items={items} onValueChange={next => next && form.setData('project', next)}>
                <SelectTrigger id="memory-project" aria-label="Project of the file"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {Object.entries(items).map(([value, text]) => <SelectItem key={value} value={value}>{text}</SelectItem>)}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-1">
              <Label htmlFor="memory-name">Name</Label>
              <Input id="memory-name" value={form.data.name} onChange={e => form.setData('name', e.target.value)} placeholder="testing.md" className="font-mono" required />
            </div>
          </div>
          <div className="space-y-1">
            <Label htmlFor="memory-text">Text</Label>
            <Textarea id="memory-text" value={form.data.text} onChange={e => form.setData('text', e.target.value)} rows={8} className="font-mono text-xs"
              placeholder={'---\nname: Tests\ndescription: Run make dbz before the tests\n---\n\nThe tests need the database. Run make dbz first.'} />
            <p className="text-xs text-muted-foreground">The name ends in .md. MEMORY.md takes the description from the frontmatter, or else the first line.</p>
          </div>
          {errors.memory && <p role="alert" className="text-sm text-destructive" data-error="memory">{errors.memory}</p>}
          <div className="flex gap-2">
            <Button type="submit" disabled={form.processing || !form.data.project}>Add</Button>
            <Button type="button" variant="outline" onClick={onCancel}>Cancel</Button>
          </div>
        </form>
      </div>
    </Panel>
  )
}
