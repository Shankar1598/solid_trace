import type { ReactNode } from 'react'
import { Link, usePage } from '@inertiajs/react'
import { AlertTriangle, ChevronRight, Copy, Link2 } from 'lucide-react'
import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { FormSection } from '@/components/FormSection'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { copyText } from '@/components/copyText'
import { cn } from '@/lib/utils'
import { SharedProps } from '@/types'

// Organization settings → Agent sessions → Capture setup (CaptureSetupsController).
interface CaptureSetupProps {
  on: boolean
  captured_repositories: string[]
  version: string
  version_note: string | null
  setup_command: string
  install_prompt: string
  skills_command: string
  install_command: string
  plugin_commands: string[]
  plugin_check_command: string
  managed_settings: string
  login_command: string
  status_command: string
  telemetry: {
    user_settings: string
    managed_settings: string
    has_key: boolean
    project_slug: string
  } | null
}

const DOCS = 'https://github.com/Shankar1598/solid_trace/blob/main/docs/agent-sessions.md'
const LINK = 'underline underline-offset-4'

// A block of text to copy: a command or a settings file. Long lines wrap, so
// the block never scrolls sideways on a phone.
function Snippet({ code, what }: { code: string; what: string }) {
  return (
    <div className="flex items-start border bg-muted/40">
      <pre className="min-w-0 flex-1 whitespace-pre-wrap break-words p-3 font-mono text-xs leading-5">{code}</pre>
      <Button
        variant="ghost"
        size="icon-sm"
        className="m-1.5"
        onClick={() => copyText(code, what)}
        aria-label={`Copy the ${what.toLowerCase()}`}
        title={`Copy the ${what.toLowerCase()}`}
      >
        <Copy />
      </Button>
    </div>
  )
}

// One way to set up the machine: an outlined panel with its text to copy and
// one primary button that copies it.
function Method({ title, badge, description, children, copy, className }: {
  title: string
  badge?: ReactNode
  description: ReactNode
  children: ReactNode
  copy: { text: string; what: string; label: string }
  className?: string
}) {
  return (
    <section aria-label={title} className={cn('space-y-3 border p-4', className)}>
      <div className="space-y-1">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="text-base font-semibold">{title}</h3>
          {badge}
        </div>
        <p className="text-sm text-muted-foreground">{description}</p>
      </div>
      {children}
      <Button onClick={() => copyText(copy.text, copy.what)} className="w-full sm:w-auto">
        <Copy /> {copy.label}
      </Button>
    </section>
  )
}

// A part of the page that most readers skip: closed until a click.
function Disclosure({ title, description, children }: { title: string; description: string; children: ReactNode }) {
  return (
    <details className="group mt-6 border-t pt-6">
      <summary className="flex cursor-pointer list-none items-start gap-2 [&::-webkit-details-marker]:hidden">
        <ChevronRight className="mt-0.5 h-4 w-4 shrink-0 transition-transform group-open:rotate-90" aria-hidden />
        <span className="space-y-1">
          <span className="block text-sm font-semibold">{title}</span>
          <span className="block text-xs text-muted-foreground">{description}</span>
        </span>
      </summary>
      <div className="mt-4 space-y-4 pl-6">{children}</div>
    </details>
  )
}

function Warning({ children }: { children: ReactNode }) {
  return (
    <div role="status" className="mb-6 flex items-start gap-2 border border-warning/50 p-3 text-sm">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden />
      <p>{children}</p>
    </div>
  )
}

const Help = ({ children }: { children: ReactNode }) => <p className="text-sm text-muted-foreground">{children}</p>
const Code = ({ children }: { children: ReactNode }) => <code className="font-mono text-xs">{children}</code>

export default function SettingsCaptureSetup(props: CaptureSetupProps) {
  const { current_org } = usePage<SharedProps>().props
  const settingsPath = `/${current_org!.slug}/settings/agent_sessions`
  const settingsLink = <Link href={settingsPath} className={LINK}>Agent sessions</Link>
  // A development build installs the newest release (CaptureSetup.setup_command).
  const release = props.version_note ? 'the newest release' : props.version

  return (
    <SettingsLayout>
      <PageHeader
        title="Capture setup"
        description="Upload Claude Code's Agent sessions in a captured repository to this Organization."
        actions={
          <Button variant="outline" size="sm" onClick={() => copyText(`${window.location.origin}${window.location.pathname}`, 'Link')}>
            <Link2 /> Copy link
          </Button>
        }
      />

      {!props.on ? (
        <Warning>Agent sessions are off, so no Agent session uploads. An Admin turns them on in {settingsLink}.</Warning>
      ) : props.captured_repositories.length === 0 ? (
        <Warning>The captured repositories list is empty, so no Agent session uploads. An Admin adds repositories in {settingsLink}.</Warning>
      ) : (
        <div className="mb-6 flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm" aria-label="Captured repositories">
          <span className="text-muted-foreground">Uploads from</span>
          {props.captured_repositories.map(entry => <code key={entry} className="font-mono text-xs">{entry}</code>)}
        </div>
      )}

      <FormSection title="Set up this machine" description="Do this on each laptop or dev VM where you use Claude Code.">
        <Method
          title="Run one command"
          badge={<Badge>Recommended</Badge>}
          description="Run it in a terminal on the machine. It installs SolidTrace for Claude Code and signs this machine in."
          copy={{ text: props.setup_command, what: 'Setup command', label: 'Copy command' }}
          className="border-foreground"
        >
          <pre className="whitespace-pre-wrap break-words border bg-muted/40 p-3 font-mono text-xs leading-5">{props.setup_command}</pre>
          <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
            <li>It installs the <Code>solidtrace</Code> CLI in <Code>~/.local/bin</Code>, after a check of its SHA-256.</li>
            <li>It adds the <Code>solidtrace</Code> plugin at {release}.</li>
            <li>It turns on auto-update: after an upload, when this instance runs a newer release, the CLI installs that release, at most once each hour. <Code>solidtrace auto-update off</Code> turns it off.</li>
            <li>It opens Console in the browser, where you approve the sign-in. With no browser, it gives a code for the device page.</li>
          </ul>
        </Method>

        <Method
          title="If the command fails, ask Claude Code"
          description="Use this when the command stops with an error. Claude Code reads the install guide, does each step, and asks you to approve the sign-in."
          copy={{ text: props.install_prompt, what: 'Install prompt', label: 'Copy prompt' }}
        >
          <p className="whitespace-pre-wrap break-words border bg-muted/40 p-3 text-sm leading-6">{props.install_prompt}</p>
          <Help>
            Paste it into Claude Code on the machine. If the machine cannot reach <Code>raw.githubusercontent.com</Code>, the command and the prompt both
            fail: use "Install step by step" below.
          </Help>
        </Method>
      </FormSection>

      <FormSection className="mt-6" title="Check it works" description="Restart Claude Code: a running session does not load a new plugin. Then run this.">
        <Snippet code={props.status_command} what="Status command" />
        <Help>
          It marks the sign-in, the plugin, the captured repositories and the uploads with ✓ or ✗, and tells you what to do for each ✗.
          More in the <a href={DOCS} className={LINK} target="_blank" rel="noreferrer">Agent sessions docs</a>.
        </Help>
      </FormSection>

      <FormSection
        className="mt-6"
        title="Add the review skills (optional)"
        description="Run this in Claude Code. It installs pstack and sets up its models, and installs /wait-what and deslop, when they are not there."
      >
        <Snippet code={props.skills_command} what="Skills command" />
      </FormSection>

      <Disclosure title="Install step by step" description="The commands that the one command runs, for when you want to do each step yourself.">
        {props.version_note && <Help>{props.version_note}</Help>}
        <div className="space-y-2">
          <h3 className="text-sm font-medium">1. Install the CLI</h3>
          <Help>The <Code>solidtrace</Code> CLI of {release}. The script checks the SHA-256 of the file before it installs it in <Code>~/.local/bin</Code>.</Help>
          <Snippet code={props.install_command} what="Install command" />
        </div>
        <div className="space-y-2">
          <h3 className="text-sm font-medium">2. Install the plugin</h3>
          <Help>Claude Code adds the SolidTrace marketplace from GitHub, and clones only the folders of the marketplace and the plugin. The plugin starts the upload when a turn or an Agent session ends. It holds no URL and no secret.</Help>
          <Snippet code={props.plugin_commands.join('\n')} what="Plugin commands" />
          <Help>Then check that the list shows <Code>solidtrace@solidtrace</Code> as enabled:</Help>
          <Snippet code={props.plugin_check_command} what="Plugin check command" />
        </div>
        <div className="space-y-2">
          <h3 className="text-sm font-medium">3. Sign in</h3>
          <Help>It opens Console in the browser, or gives a code for the device page on a machine with no browser. The approval page tells you which repositories upload.</Help>
          <Snippet code={props.login_command} what="Login command" />
        </div>
      </Disclosure>

      <Disclosure
        title="For Admins: push the plugin to every machine"
        description="For a team that uses Claude Code's managed settings. Each engineer still installs the CLI and signs in."
      >
        <Help>
          Add this to the managed settings. Each machine then gets the plugin, and a person cannot turn it off. Claude Code gets the plugin when it starts on a machine, and the plugin runs from the next start.
        </Help>
        <Snippet code={props.managed_settings} what="Managed settings" />
      </Disclosure>

      <FormSection
        id="telemetry"
        className="mt-6"
        title="Send telemetry (optional)"
        description="Claude Code then sends its OpenTelemetry events and metrics to the Agent Project, as Logs. Ingest keeps only the records of a captured repository."
      >
        {!props.telemetry ? (
          <Help>Agent sessions are off, so there is no Agent Project to send telemetry to.</Help>
        ) : (
          <>
            {!props.telemetry.has_key && (
              <Help>
                The Agent Project has no key yet, so the blocks show &lt;key&gt;. An Admin makes the key on the{' '}
                <Link href={`/${current_org!.slug}/projects/${props.telemetry.project_slug}`} className={LINK}>Agent Project's page</Link>.
              </Help>
            )}
            <Help>
              Add this to <Code>~/.claude/settings.json</Code> on the machine. Claude Code reads it when it starts.
            </Help>
            <Snippet code={props.telemetry.user_settings} what="User settings" />
            <Help>
              Or, if your team uses Claude Code's managed settings, use this in place of the block of "For Admins". It pushes the plugin and the telemetry to each machine.
            </Help>
            <Snippet code={props.telemetry.managed_settings} what="Managed settings with telemetry" />
            <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
              <li>
                The block does not set <Code>OTEL_LOG_USER_PROMPTS</Code> or <Code>OTEL_LOG_TOOL_DETAILS</Code>,
                because they send prompt text and Bash commands. So the records hold counts, durations, tool names and the estimated cost.
              </li>
              <li>
                Claude Code reads only the <Code>origin</Code> remote. So the records of a captured repository arrive
                only from a clone whose <Code>origin</Code> is that repository.
              </li>
              <li>When the captured repositories list is empty, Ingest drops every record.</li>
              <li>A change to the captured repositories applies to the next request.</li>
            </ul>
          </>
        )}
      </FormSection>
    </SettingsLayout>
  )
}
