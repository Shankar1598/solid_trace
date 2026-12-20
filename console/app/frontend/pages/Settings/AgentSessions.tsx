import { Link, useForm, usePage } from '@inertiajs/react'
import { FormEventHandler } from 'react'
import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { FormSection } from '@/components/FormSection'
import { StateDot } from '@/components/StateSignal'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { addedEntries, parseEntries } from '@/lib/capturedRepositories'
import { SharedProps } from '@/types'
import { MoreSettingsBox, type MoreSettings } from './components/MoreSettingsBox'

interface AgentSessionsProps {
  agent_sessions: {
    on: boolean
    project: { name: string; slug: string; log_retention_days: number | null } | null
    captured_repositories: string[]
    pr_states_problem: string | null
  }
  more_settings: MoreSettings | null
  notice_text: string
  can_manage: boolean
}

export default function SettingsAgentSessions({ agent_sessions, more_settings, notice_text, can_manage }: AgentSessionsProps) {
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

      <div className="mb-6 space-y-2 text-sm">
        <p data-fact="agent-project" className="flex items-start gap-2">
          <StateDot tone={agent_sessions.project ? 'ok' : 'neutral'} className="mt-1.5" />
          <span>
            {agent_sessions.project ? (
              <>
                Agent Project:{' '}
                <Link href={`/${current_org!.slug}/projects/${agent_sessions.project.slug}`} className="font-medium underline underline-offset-4">
                  {agent_sessions.project.name}
                </Link>
                , on. It keeps its Logs for{' '}
                <span className="font-mono">{agent_sessions.project.log_retention_days ?? 'the default number of'}</span> days.
                Engineers set up their machines in{' '}
                <Link href={`/${current_org!.slug}/settings`} className="font-medium underline underline-offset-4">Settings → Get started</Link>.
              </>
            ) : (
              <>Agent Project: off. {can_manage ? 'Add at least one captured repository and confirm to turn it on.' : 'An Admin turns it on.'}</>
            )}
          </span>
        </p>
        {agent_sessions.pr_states_problem && (
          <p data-fact="pr-states-problem" className="flex items-start gap-2">
            <StateDot tone="warn" className="mt-1.5" />
            <span>{agent_sessions.pr_states_problem}</span>
          </p>
        )}
      </div>

      <FormSection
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

            {needsConfirm ? (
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
            ) : (
              <p className="text-xs text-muted-foreground">To add a repository, you confirm: {notice_text}.</p>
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

      {more_settings && <MoreSettingsBox {...more_settings} />}
    </SettingsLayout>
  )
}
