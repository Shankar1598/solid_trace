import { Link, router, useForm, usePage } from '@inertiajs/react'
import { FormEventHandler } from 'react'
import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { FormSection } from '@/components/FormSection'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { addedEntries, parseEntries } from '@/lib/capturedRepositories'
import { SharedProps } from '@/types'

// One Admin's confirm of the capture notice: who, when, and the entries it was for.
interface Confirmation {
  user: string | null
  at: string
  entries: string[]
}

// Whether each forge token is set (the page never gets a token), the newest
// good read of the PR states, and how many PRs have an error.
type TokenStatus = 'set' | 'unreadable' | 'none'
interface PrStates {
  bitbucket_token: TokenStatus
  bitbucket_email: string | null
  github_token: TokenStatus
  checked_at: string | null
  errors: number
}

// Organization settings → Agent sessions (AgentSessionSettingsController).
interface AgentSessionsProps {
  agent_sessions: {
    on: boolean
    project: { name: string; slug: string; log_retention_days: number | null } | null
    captured_repositories: string[]
    task_list_repositories: string[]
    artifact_retention_days: number | null
    confirmations: Confirmation[]
    pr_states: PrStates | null
  }
  notice_text: string
  can_manage: boolean
}

export default function SettingsAgentSessions({ agent_sessions, notice_text, can_manage }: AgentSessionsProps) {
  const { current_org } = usePage<SharedProps>().props
  const path = `/${current_org!.slug}/settings/agent_sessions`
  const saved = agent_sessions.captured_repositories

  const { data, setData, post, patch, processing, errors, transform } = useForm({
    entries: saved.join('\n'),
    confirmed: false,
  })
  const draft = parseEntries(data.entries)
  const added = agent_sessions.on ? addedEntries(saved, draft) : draft
  const needsConfirm = added.length > 0

  // A form can't send an empty array, so [""] is the empty list.
  transform((data) => ({
    captured_repositories: draft.length > 0 ? draft : [''],
    confirmed: data.confirmed ? '1' : '0',
  }))

  const submit: FormEventHandler = (e) => {
    e.preventDefault()
    const options = { preserveScroll: true, onSuccess: () => setData('confirmed', false) }
    if (agent_sessions.on) patch(path, options)
    else post(path, options)
  }

  const formErrors = errors as Record<string, string | undefined>

  return (
    <SettingsLayout>
      <PageHeader
        title="Agent sessions"
        description="Record the Agent sessions of this Organization's engineers in its captured repositories. Each member reads them."
      />

      <FormSection
        title="Agent Project"
        description="The Project that holds the Organization's Agent sessions, one Log for each transcript line."
      >
        {agent_sessions.project ? (
          <p className="text-sm">
            On.{' '}
            <Link href={`/${current_org!.slug}/projects/${agent_sessions.project.slug}`} className="font-medium underline underline-offset-4">
              {agent_sessions.project.name}
            </Link>{' '}
            keeps its Logs for{' '}
            <span className="font-mono">{agent_sessions.project.log_retention_days ?? 'the default number of'}</span> days.
            Change its Retention in its settings. Engineers turn on capture with the{' '}
            <Link href={`${path}/setup`} className="font-medium underline underline-offset-4">Capture setup</Link>.
          </p>
        ) : (
          <p className="text-sm text-muted-foreground">
            Off. {can_manage ? 'Add at least one captured repository and confirm to turn it on.' : 'An Admin turns it on.'}
          </p>
        )}
      </FormSection>

      {agent_sessions.artifact_retention_days !== null && (
        <ArtifactRetention path={path} days={agent_sessions.artifact_retention_days} canManage={can_manage} />
      )}

      <FormSection
        className="mt-6"
        title="Captured repositories"
        description="Only Agent sessions in these repositories upload. Each entry is host/workspace/name, or host/workspace/* for each repository of a workspace."
      >
        {can_manage ? (
          <form onSubmit={submit} className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="captured_repositories">One entry on each line</Label>
              <Textarea
                id="captured_repositories"
                value={data.entries}
                onChange={(e) => setData('entries', e.target.value)}
                placeholder={'github.com/acme/shop\ngithub.com/acme/*'}
                className="min-h-24 font-mono"
                aria-invalid={!!formErrors.captured_repositories}
              />
              {formErrors.captured_repositories && (
                <p className="text-sm font-medium text-destructive">Captured repositories {formErrors.captured_repositories}</p>
              )}
              {formErrors.base && <p className="text-sm font-medium text-destructive">{formErrors.base}</p>}
            </div>

            {needsConfirm && (
              <div className="space-y-2">
                {agent_sessions.on && (
                  <p className="text-xs text-muted-foreground">
                    New capture: <span className="font-mono">{added.join(', ')}</span>
                  </p>
                )}
                <div className="flex items-start gap-2">
                  <Checkbox
                    id="confirmed"
                    checked={data.confirmed}
                    onCheckedChange={(value) => setData('confirmed', !!value)}
                    aria-invalid={!!formErrors.confirmed}
                  />
                  <Label htmlFor="confirmed" className="text-sm font-normal leading-snug">{notice_text}</Label>
                </div>
                {formErrors.confirmed && (
                  <p className="text-sm font-medium text-destructive">The confirm {formErrors.confirmed}</p>
                )}
              </div>
            )}

            <div className="flex justify-end">
              <Button type="submit" disabled={processing || (needsConfirm && !data.confirmed)}>
                {agent_sessions.on ? (processing ? 'Saving…' : 'Save') : (processing ? 'Turning on…' : 'Turn on Agent sessions')}
              </Button>
            </div>
          </form>
        ) : saved.length > 0 ? (
          <ul className="space-y-1 font-mono text-sm">
            {saved.map(entry => <li key={entry}>{entry}</li>)}
          </ul>
        ) : (
          <p className="text-sm text-muted-foreground">None. No Agent session uploads.</p>
        )}
        {!can_manage && <p className="text-xs text-muted-foreground">Only an Admin can change this list.</p>}
      </FormSection>

      {/* The form starts again from the props when a save changes the captured entries or the task lists, so that
          it does not send a removed entry again. The empty string divides the two lists in the key: no entry is
          empty, so ["a"] with [] and [] with ["a"] give different keys. */}
      {agent_sessions.on && (
        <TaskLists
          key={[...saved, '', ...agent_sessions.task_list_repositories].join('\n')}
          path={path}
          captured={saved}
          on={agent_sessions.task_list_repositories}
          canManage={can_manage}
        />
      )}

      {agent_sessions.pr_states && <PrStatesSection path={path} states={agent_sessions.pr_states} canManage={can_manage} />}

      {agent_sessions.confirmations.length > 0 && (
        <FormSection className="mt-6" title="Confirms" description="Who confirmed the notice, when, and for which repositories.">
          <div className="border">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>When</TableHead>
                  <TableHead>Who</TableHead>
                  <TableHead>Repositories</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {agent_sessions.confirmations.map(confirmation => (
                  <TableRow key={`${confirmation.at}-${confirmation.entries.join(',')}`}>
                    <TableCell className="font-mono text-xs whitespace-normal" title={confirmation.at}>{new Date(confirmation.at).toLocaleString()}</TableCell>
                    <TableCell>{confirmation.user ?? 'A removed user'}</TableCell>
                    <TableCell className="font-mono text-xs whitespace-normal break-all">{confirmation.entries.join(', ')}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </FormSection>
      )}
    </SettingsLayout>
  )
}

/**
 * The task lists: one checkbox for each captured repository. The agents of
 * the repositories that are on are told to keep a list of their Agent tasks.
 */
function TaskLists({ path, captured, on, canManage }: { path: string; captured: string[]; on: string[]; canManage: boolean }) {
  const { data, setData, patch, processing, errors, transform } = useForm({ entries: on })
  // A form can't send an empty array, so [""] is the empty list.
  transform((data) => ({ task_list_repositories: data.entries.length > 0 ? data.entries : [''] }))
  const toggle = (entry: string, checked: boolean) =>
    setData('entries', checked ? [...data.entries, entry] : data.entries.filter(e => e !== entry))
  const submit: FormEventHandler = (e) => {
    e.preventDefault()
    patch(`${path}/task_lists`, { preserveScroll: true })
  }
  const error = (errors as Record<string, string | undefined>).task_list_repositories
  return (
    <FormSection
      className="mt-6"
      title="Task lists"
      description="Agents in these repositories are told to keep a list of their work, which the Fleet page shows."
    >
      <div data-section="task-lists">
        {captured.length === 0 ? (
          <p className="text-sm text-muted-foreground">No captured repository.</p>
        ) : canManage ? (
          <form onSubmit={submit} className="space-y-4">
            <div className="space-y-2">
              {captured.map(entry => (
                <div key={entry} className="flex items-center gap-2">
                  <Checkbox
                    id={`task-list-${entry}`}
                    checked={data.entries.includes(entry)}
                    onCheckedChange={(value) => toggle(entry, !!value)}
                  />
                  <Label htmlFor={`task-list-${entry}`} className="font-mono text-sm font-normal">{entry}</Label>
                </div>
              ))}
            </div>
            {error && <p className="text-sm font-medium text-destructive">Task lists {error}</p>}
            <div className="flex justify-end">
              <Button type="submit" variant="outline" disabled={processing}>{processing ? 'Saving…' : 'Save'}</Button>
            </div>
          </form>
        ) : on.length > 0 ? (
          <ul className="space-y-1 font-mono text-sm">
            {on.map(entry => <li key={entry}>{entry}</li>)}
          </ul>
        ) : (
          <p className="text-sm text-muted-foreground">None.</p>
        )}
        {!canManage && <p className="text-xs text-muted-foreground">Only an Admin can change this.</p>}
      </div>
    </FormSection>
  )
}

function ArtifactRetention({ path, days, canManage }: { path: string; days: number; canManage: boolean }) {
  const { data, setData, patch, processing, errors } = useForm({ artifact_retention_days: String(days) })
  const submit: FormEventHandler = (e) => {
    e.preventDefault()
    patch(`${path}/artifact_retention`, { preserveScroll: true })
  }
  const error = (errors as Record<string, string | undefined>).artifact_retention_days
  return (
    <FormSection
      className="mt-6"
      title="Artifact Retention"
      description="How many days each screenshot and video that an agent uploads to prove a PR is kept. Then it is deleted, and its link says when. A change applies to the files already uploaded."
    >
      {canManage ? (
        <form onSubmit={submit} className="space-y-2" data-section="artifact-retention">
          <Label htmlFor="artifact_retention_days">Artifact Retention (days)</Label>
          <div className="flex items-center gap-2">
            <Input
              id="artifact_retention_days"
              inputMode="numeric"
              className="max-w-32"
              value={data.artifact_retention_days}
              onChange={(e) => setData('artifact_retention_days', e.target.value)}
              aria-invalid={!!error}
            />
            <Button type="submit" variant="outline" disabled={processing}>{processing ? 'Saving…' : 'Save'}</Button>
          </div>
          {error && <p className="text-sm font-medium text-destructive">Artifact Retention {error}</p>}
          <p className="text-xs text-muted-foreground">Whole days, from 1 to 3650. EventStore deletes older files once a day.</p>
        </form>
      ) : (
        <p className="text-sm" data-section="artifact-retention">
          Kept for <span className="font-mono">{days}</span> days. Only an Admin can change this.
        </p>
      )}
    </FormSection>
  )
}

const TOKEN_TEXT: Record<'bitbucket' | 'github', Record<TokenStatus, string>> = {
  bitbucket: {
    set: 'Set.',
    unreadable: 'Set, but Console cannot read it, as its secret changed. Save it again.',
    none: 'Not set. Console does not read the Bitbucket PRs.',
  },
  github: {
    set: 'Set.',
    unreadable: 'Set, but Console cannot read it, as its secret changed. Save it again.',
    none: 'Not set. Console reads the PRs of public repositories only.',
  },
}

/**
 * The PR states: the tokens with which Console reads, every 10 minutes,
 * whether each PR of the Review records is open, merged or closed. The page
 * shows only whether a token is set, never the token.
 */
function PrStatesSection({ path, states, canManage }: { path: string; states: PrStates; canManage: boolean }) {
  return (
    <FormSection
      className="mt-6"
      title="PR states"
      description="Every 10 minutes, Console reads from Bitbucket Cloud and GitHub whether each PR of the Review records is open, merged or closed. The Review records pages show it."
    >
      <div className="space-y-6" data-section="pr-states">
        <p className="text-sm" data-fact="pr-states-read">
          {states.checked_at
            ? <>Last good read: <time dateTime={states.checked_at}>{new Date(states.checked_at).toLocaleString()}</time>.</>
            : 'No good read yet.'}
          {' '}{states.errors > 0
            ? `${states.errors} ${states.errors === 1 ? 'PR has' : 'PRs have'} an error. Its Review record page shows it.`
            : 'No PR has an error.'}
        </p>
        <ForgeToken
          path={path}
          forge="bitbucket"
          title="Bitbucket token"
          status={states.bitbucket_token}
          email={states.bitbucket_email}
          canManage={canManage}
          help="A repository access token with Pull requests: Read, or a person's API token with their email."
        />
        <ForgeToken
          path={path}
          forge="github"
          title="GitHub token"
          status={states.github_token}
          canManage={canManage}
          help="A token that can read the pull requests of the repositories."
        />
      </div>
    </FormSection>
  )
}

function ForgeToken({ path, forge, title, status, email, canManage, help }: {
  path: string
  forge: 'bitbucket' | 'github'
  title: string
  status: TokenStatus
  email?: string | null
  canManage: boolean
  help: string
}) {
  const { data, setData, patch, processing, errors, reset } = useForm({ forge, token: '', email: email ?? '' })
  const submit: FormEventHandler = (e) => {
    e.preventDefault()
    patch(`${path}/forge_token`, { preserveScroll: true, onSuccess: () => reset('token') })
  }
  const remove = () => router.delete(`${path}/forge_token`, { data: { forge }, preserveScroll: true })
  const formErrors = errors as Record<string, string | undefined>
  const error = formErrors[`${forge}_token`] ?? formErrors.forge
  return (
    <div className="space-y-2" data-forge={forge}>
      <h3 className="text-sm font-medium">{title}</h3>
      <p className="text-sm" data-fact="token-status">
        {TOKEN_TEXT[forge][status]}
        {forge === 'bitbucket' && status !== 'none' && (email
          ? <> With the email <span className="font-mono">{email}</span> (Basic auth).</>
          : ' As an access token (Bearer auth).')}
      </p>
      {canManage ? (
        <form onSubmit={submit} className="space-y-2">
          {forge === 'bitbucket' && (
            <div className="space-y-1">
              <Label htmlFor={`${forge}_email`}>Email (only for a person's API token)</Label>
              <Input id={`${forge}_email`} type="email" className="max-w-sm" value={data.email} onChange={(e) => setData('email', e.target.value)} />
            </div>
          )}
          <div className="space-y-1">
            <Label htmlFor={`${forge}_token`}>{status === 'none' ? 'Token' : 'New token'}</Label>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                id={`${forge}_token`}
                type="password"
                autoComplete="off"
                className="max-w-sm"
                value={data.token}
                onChange={(e) => setData('token', e.target.value)}
                aria-invalid={!!error}
              />
              <Button type="submit" variant="outline" disabled={processing || data.token.trim() === ''}>{processing ? 'Saving…' : 'Save'}</Button>
              {status !== 'none' && <Button type="button" variant="ghost" onClick={remove}>Remove</Button>}
            </div>
          </div>
          {error && <p className="text-sm font-medium text-destructive">The token {error}</p>}
          <p className="text-xs text-muted-foreground">{help} The page does not show it again after the save.</p>
        </form>
      ) : (
        <p className="text-xs text-muted-foreground">Only an Admin can change this.</p>
      )}
    </div>
  )
}
