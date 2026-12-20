import { createElement, type ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'

vi.mock('@inertiajs/react', () => ({
  usePage: () => ({ url: '/acme/settings/agent_sessions', props: { current_org: { slug: 'acme', name: 'Acme' }, current_user: { instance_admin: false }, errors: {} } }),
  useForm: (initial: Record<string, unknown>) => ({
    data: initial, setData: () => {}, post: () => {}, patch: () => {}, put: () => {}, transform: () => {}, processing: false, errors: {},
  }),
  router: { patch: () => {}, post: () => {}, delete: () => {} },
  Link: ({ href, children }: { href: string; children: ReactNode }) => createElement('a', { href }, children),
  Head: () => null,
}))

const { default: SettingsAgentSessions } = await import('./AgentSessions')

const row = (key: string, type: string, shown: Record<string, unknown>) => ({
  key, scope: 'agent_sessions', type, description: `About ${key}.`, role: 'organization_admin', can_change: true, needs_confirm: false, ...shown,
})

const moreSettings = {
  rows: [
    row('agent_sessions.task_list_repositories', 'string_list', { value: ['github.com/acme/shop', 'github.com/acme/api'] }),
    row('agent_sessions.artifact_retention_days', 'integer', { value: 30, min: 1, max: 3650 }),
    row('agent_sessions.bitbucket_token', 'secret', { secret_state: 'unset' }),
    row('agent_sessions.bitbucket_email', 'string', { value: null, nullable: true }),
    row('agent_sessions.github_token', 'secret', { secret_state: 'set' }),
  ],
  prompt: 'Use solidtrace to set Artifact Retention to 30 days',
}

type Props = {
  canManage: boolean
  box?: typeof moreSettings | null
  prStatesProblem?: string | null
}

// A page that throws is a failed check, not a crash of the test run.
function html({ canManage, box = canManage ? moreSettings : null, prStatesProblem = null }: Props): string {
  try {
    return renderToStaticMarkup(createElement(SettingsAgentSessions as never, {
      agent_sessions: {
        on: true,
        project: { name: 'Agent sessions', slug: 'agent-sessions', log_retention_days: 180 },
        captured_repositories: ['github.com/acme/shop', 'github.com/acme/api'],
        pr_states_problem: prStatesProblem,
      },
      more_settings: box,
      notice_text: 'Tell the engineers first.',
      can_manage: canManage,
    }))
  } catch (error) {
    return `the page did not render: ${error}`
  }
}

const text = (markup: string) => markup.replace(/<[^>]+>/g, ' ').replace(/&amp;/g, '&').replace(/\s+/g, ' ')

function settingRow(markup: string, key: string): string {
  const start = markup.indexOf(`data-setting="${key}"`)
  if (start < 0) return ''
  const next = markup.indexOf('data-setting="', start + 1)
  return text(markup.slice(start, next < 0 ? undefined : next))
}

describe('the Agent sessions page of an Admin', () => {
  it('keeps the captured repositories form with the confirm of the notice', () => {
    const markup = html({ canManage: true })
    expect(markup).toContain('id="captured_repositories"')
    expect(markup).toContain('Tell the engineers first.')
  })

  it('has the Agent Project as one status line, with its link and no link to Capture setup', () => {
    const markup = html({ canManage: true })
    const status = markup.match(/<[^>]*data-fact="agent-project"[^>]*>[\s\S]*?<\/(p|div)>/)?.[0] ?? ''
    expect(status).toContain('href="/acme/projects/agent-sessions"')
    expect(markup).not.toContain('/settings/agent_sessions/setup')
    expect(markup).not.toContain('Capture setup')
  })

  it('has no form for Artifact Retention, the task lists or the forge tokens, and no Confirms table', () => {
    const markup = html({ canManage: true })
    expect(markup).not.toContain('id="artifact_retention_days"')
    expect(markup).not.toContain('id="task-list-')
    expect(markup).not.toContain('id="bitbucket_token"')
    expect(markup).not.toContain('id="github_token"')
    expect(markup).not.toMatch(/>\s*Confirms\s*</)
    expect(markup).not.toMatch(/>\s*PR states\s*</)
  })

  it('ends with the More settings box: each value read-only, and the prompt to copy', () => {
    const markup = html({ canManage: true })
    const box = markup.slice(markup.indexOf('data-section="more-settings"'))
    expect(markup).toContain('data-section="more-settings"')
    expect(text(box)).toContain('More settings')
    expect(text(box)).toContain('Ask your Claude')
    expect(text(box)).toContain('Use solidtrace to set Artifact Retention to 30 days')
    expect(box).toMatch(/<button[^>]*>[\s\S]*?Copy prompt[\s\S]*?<\/button>/)
    expect(box).not.toMatch(/<(input|textarea|select)\b/)

    expect(settingRow(box, 'agent_sessions.artifact_retention_days')).toContain('30')
    expect(settingRow(box, 'agent_sessions.task_list_repositories')).toContain('github.com/acme/shop')
    expect(settingRow(box, 'agent_sessions.task_list_repositories')).toContain('github.com/acme/api')
    expect(settingRow(box, 'agent_sessions.github_token')).toMatch(/\bSet\b/)
    expect(settingRow(box, 'agent_sessions.bitbucket_token')).toContain('Not set')
    expect(settingRow(box, 'agent_sessions.bitbucket_email')).toContain('Not set')
  })

  it('shows a status line when a PR state read failed, and none when no read failed', () => {
    const failed = html({ canManage: true, prStatesProblem: '2 PRs had an error on their last read.' })
    expect(failed).toContain('data-fact="pr-states-problem"')
    expect(text(failed)).toContain('2 PRs had an error on their last read.')
    expect(html({ canManage: true })).not.toContain('data-fact="pr-states-problem"')
  })
})

describe('the Agent sessions page of a member', () => {
  it('shows the captured repositories read-only, and no More settings box', () => {
    const markup = html({ canManage: false })
    expect(text(markup)).toContain('github.com/acme/shop')
    expect(markup).toContain('data-fact="agent-project"')
    expect(markup).not.toContain('id="captured_repositories"')
    expect(markup).not.toContain('data-section="more-settings"')
  })
})
