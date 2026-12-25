import { useRef } from 'react'
import { Link, useForm, usePage } from '@inertiajs/react'
import { TriangleAlert } from 'lucide-react'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Button, buttonVariants } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { FactoryRoutes, FactorySchedules } from '@/components/FactoryRoutesAndSchedules'
import { factorySectionShown } from '@/lib/dispatcher'
import type { FactorySectionData, FactorySectionPaths, FactorySettingsValues } from '@/lib/dispatcher'

/**
 * It does not use <Deferred>: after a save, the redirect has no `factory`
 * until the page loads it again, and <Deferred> would then unmount the form
 * with the Dispatcher's error and the typed values. The section shows the
 * last settings in that time (factorySectionShown).
 */
export function FactorySection({ paths, canEdit }: { paths: FactorySectionPaths; canEdit: boolean }) {
  const { factory } = usePage<{ factory?: FactorySectionData }>().props
  const last = useRef<FactorySectionData | undefined>(undefined)
  const shown = factorySectionShown(factory, last.current)
  last.current = shown
  return (
    <Card data-section="factory">
      <CardHeader>
        <CardTitle>Factory</CardTitle>
        <CardDescription>
          The code that this Project's Runs work on. The Dispatcher keeps these settings.
        </CardDescription>
      </CardHeader>
      {shown ? <FactoryBody factory={shown} paths={paths} canEdit={canEdit} /> : <FactoryLoading />}
    </Card>
  )
}

function FactoryLoading() {
  return (
    <CardContent className="space-y-3 pb-6">
      <Skeleton className="h-9 w-full" />
      <Skeleton className="h-9 w-full" />
      <Skeleton className="h-9 w-full" />
    </CardContent>
  )
}

function FactoryBody({ factory, paths, canEdit }: {
  factory: FactorySectionData
  paths: FactorySectionPaths
  canEdit: boolean
}) {
  if (!('settings' in factory)) {
    return (
      <>
        <CardContent className="pb-6">
          <p className="flex items-start gap-1.5 text-sm font-medium text-destructive" role="alert" data-testid="factory-error">
            <TriangleAlert className="mt-0.5 size-4 shrink-0" aria-hidden />
            {factory.error}
          </p>
        </CardContent>
        <CardFooter>
          <RunsLink paths={paths} />
        </CardFooter>
      </>
    )
  }
  return (
    <>
      <FactoryForm key={JSON.stringify(factory.settings)} paths={paths} canEdit={canEdit} settings={factory.settings} />
      <CardContent className="space-y-6 border-t pt-6 pb-6">
        <FactoryRoutes
          routes={factory.routes}
          trackerConnections={factory.tracker_connections ?? []}
          path={paths.routes_path}
          canEdit={canEdit}
          hasSettings={factory.settings !== null}
        />
        <FactorySchedules schedules={factory.schedules} />
      </CardContent>
    </>
  )
}

function RunsLink({ paths }: { paths: FactorySectionPaths }) {
  return (
    <Link href={paths.runs_path} className={buttonVariants({ variant: 'outline' })} data-action="open-runs">
      Open this Project's Runs
    </Link>
  )
}

type TextField = Exclude<keyof FactorySettingsValues, 'task_list' | 'pr_gate'>

const FIELDS: { name: TextField; label: string; placeholder: string; hint: string }[] = [
  { name: 'repository', label: 'Repository', placeholder: 'bitbucket.org/workspace/name', hint: 'host/workspace/name, or a clone URL.' },
  { name: 'folder', label: 'Folder', placeholder: 'The root of the repository', hint: "The Project's folder in the repository." },
  { name: 'base_branch', label: 'Default base branch', placeholder: "The repository's default branch", hint: 'The branch that a Run starts from when it names none.' },
]

const PR_GATE_MODES: Record<string, string> = { record: 'Record', enforce: 'Enforce' }

function FactoryForm({ paths, canEdit, settings }: {
  paths: FactorySectionPaths
  canEdit: boolean
  settings: FactorySettingsValues | null
}) {
  const form = useForm<FactorySettingsValues & { factory?: string }>({
    repository: settings?.repository ?? '',
    folder: settings?.folder ?? '',
    base_branch: settings?.base_branch ?? '',
    task_list: settings?.task_list ?? false,
    pr_gate: settings?.pr_gate,
  })
  form.transform(({ repository, folder, base_branch, task_list, pr_gate }) => ({
    factory: settings
      ? { repository, folder, base_branch, task_list, ...(settings.pr_gate && { pr_gate }) }
      : { repository, folder, base_branch },
  }))

  const submit: React.FormEventHandler = (e) => {
    e.preventDefault()
    form.patch(paths.path, { preserveScroll: true })
  }

  return (
    <form onSubmit={submit}>
      <CardContent className="space-y-4 pb-6">
        {!settings && (
          <p className="text-sm text-muted-foreground" data-testid="factory-none">
            This Project has no Factory settings yet.{canEdit && ' Give a repository to send Runs to it.'}
          </p>
        )}
        {FIELDS.map((field) => (
          <div key={field.name} className="space-y-2">
            <Label htmlFor={`factory-${field.name}`}>{field.label}</Label>
            <Input
              id={`factory-${field.name}`}
              className="font-mono text-xs"
              value={form.data[field.name]}
              onChange={(e) => form.setData(field.name, e.target.value)}
              placeholder={field.placeholder}
              readOnly={!canEdit}
            />
            <p className="text-xs text-muted-foreground">{field.hint}</p>
          </div>
        ))}
        {settings && (
          <div className="flex items-start gap-2">
            <Checkbox
              id="factory-task_list"
              className="mt-0.5"
              checked={form.data.task_list}
              onCheckedChange={(value) => form.setData('task_list', value === true)}
              disabled={!canEdit}
            />
            <div className="space-y-1">
              <Label htmlFor="factory-task_list">Agent task list</Label>
              <p className="text-xs text-muted-foreground">
                Tell the agents of this Project's Runs to keep a list of their Agent tasks, which you can
                read over MCP. A change applies to the Runs that start after the save.
              </p>
            </div>
          </div>
        )}
        {settings?.pr_gate && (
          <div className="space-y-2">
            <Label htmlFor="factory-pr_gate">PR gate</Label>
            <Select
              value={form.data.pr_gate}
              items={PR_GATE_MODES}
              onValueChange={(mode) => mode && form.setData('pr_gate', mode)}
              disabled={!canEdit}
            >
              <SelectTrigger id="factory-pr_gate"><SelectValue /></SelectTrigger>
              <SelectContent>
                {Object.entries(PR_GATE_MODES).map(([mode, label]) => <SelectItem key={mode} value={mode}>{label}</SelectItem>)}
              </SelectContent>
            </Select>
            <p className="text-xs text-muted-foreground">
              Record keeps what each PR call of a Run misses, such as a passed check. Enforce also opens no PR while
              something is missing.
            </p>
          </div>
        )}
        {form.errors.factory && (
          <p className="text-sm font-medium text-destructive" role="alert">{form.errors.factory}</p>
        )}
        {!canEdit && (
          <p className="text-xs text-muted-foreground">Only organization admins can change this.</p>
        )}
      </CardContent>
      <CardFooter className="justify-between gap-2">
        <RunsLink paths={paths} />
        {canEdit && (
          <Button type="submit" disabled={form.processing}>
            {form.processing ? 'Saving…' : 'Save'}
          </Button>
        )}
      </CardFooter>
    </form>
  )
}
