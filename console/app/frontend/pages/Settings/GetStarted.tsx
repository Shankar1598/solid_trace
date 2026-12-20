import type { ReactNode } from 'react'
import { Link } from '@inertiajs/react'
import { ChevronRight, Copy } from 'lucide-react'
import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { StateDot } from '@/components/StateSignal'
import { Button, buttonVariants } from '@/components/ui/button'
import { copyText } from '@/components/copyText'
import { ApiTokens, type ApiTokensProps } from './components/ApiTokens'
import { Step, stepState } from './components/Checklist'
import { McpSignIn } from './components/McpSignIn'
import { DevEnvironmentSignInCard, ForgeTokenCard, type ForgeTokenState } from './components/PersonalSetup'

interface GetStartedProps {
  recording: { on: boolean; repositories: string[]; can_turn_on: boolean; agent_sessions_path: string }
  machine: {
    setup_command: string
    version_note: string | null
    trouble: {
      install_prompt: string
      install_command: string
      plugin_commands: string[]
      plugin_check_command: string
      login_command: string
      status_command: string
    }
  }
  // Deferred: undefined until EventStore answers, null when it does not.
  machine_done?: boolean | null
  dev_environments: { sign_in: { on_since: string | null; path: string }; forge_token_path: string } | null
  // Deferred: undefined until the Dispatcher answers.
  forge_token?: ForgeTokenState | null
  mcp: ApiTokensProps & { done: boolean; browser_sign_in_note: string | null }
}

const Code = ({ children }: { children: ReactNode }) => <code className="font-mono text-xs">{children}</code>
const Help = ({ children }: { children: ReactNode }) => <p className="text-sm text-muted-foreground">{children}</p>

export default function SettingsGetStarted({ recording, machine, machine_done, dev_environments, forge_token, mcp }: GetStartedProps) {
  return (
    <SettingsLayout>
      <PageHeader
        title="Get started"
        description="Send your Agent sessions to SolidTrace, and use SolidTrace from Claude. Each step shows a check mark when it is done."
      />
      <Recording {...recording} />
      <ol>
        <Step
          number={1}
          title="Set up this machine"
          description="Do this on each laptop or dev VM where you use Claude Code."
          state={stepState(machine_done)}
        >
          <Machine {...machine} />
        </Step>
        {dev_environments && (
          <Step
            number={2}
            title="Set up your dev environments"
            description="Set your Personal Bitbucket token, so that you can start a dev environment."
            state={stepState(forge_token === undefined ? undefined : forge_token?.error ? null : !!forge_token?.set_at)}
          >
            <ForgeTokenCard path={dev_environments.forge_token_path} state={forge_token ?? undefined} />
            <DevEnvironmentSignInCard {...dev_environments.sign_in} />
          </Step>
        )}
        <Step
          id="mcp"
          number={dev_environments ? 3 : 2}
          title="Connect Claude to SolidTrace (MCP)"
          description="Claude Code, Cursor and other MCP clients then use SolidTrace as you: they read your Logs and Issues, and change your Dashboards."
          state={stepState(mcp.done)}
        >
          <McpSignIn mcpUrl={mcp.mcp_url} note={mcp.browser_sign_in_note} />
          <ApiTokens {...mcp} reload="mcp" />
        </Step>
      </ol>
    </SettingsLayout>
  )
}

// One line: where Console records Agent sessions, or who must turn them on.
function Recording({ on, repositories, can_turn_on, agent_sessions_path }: GetStartedProps['recording']) {
  const action = (label: string) => (
    <Link href={agent_sessions_path} className={buttonVariants({ variant: 'outline', size: 'sm', className: 'ml-auto' })}>{label}</Link>
  )
  return (
    <div data-section="recording" className="mb-8 flex min-h-11 flex-wrap items-center gap-x-3 gap-y-2 border px-3 py-2 text-sm">
      {!on ? (
        <>
          <StateDot tone="neutral" />
          <span>Agent sessions are off, so Console records nothing.</span>
          {can_turn_on ? action('Turn on Agent sessions') : <span className="text-muted-foreground">An Admin turns on Agent sessions first.</span>}
        </>
      ) : repositories.length === 0 ? (
        <>
          <StateDot tone="warn" />
          <span>Recording in: no repository yet.</span>
          {can_turn_on ? action('Add repositories') : <span className="text-muted-foreground">An Admin adds repositories in Agent sessions first.</span>}
        </>
      ) : (
        <>
          <StateDot tone="ok" />
          <span className="text-muted-foreground">Recording in:</span>
          {repositories.map(entry => <Code key={entry}>{entry}</Code>)}
        </>
      )}
    </div>
  )
}

function Machine({ setup_command: command, version_note: versionNote, trouble }: GetStartedProps['machine']) {
  return (
    <>
      <div className="border border-foreground">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b px-3 py-2">
          <span className="text-sm font-medium">Copy this command, and run it in a terminal</span>
          <Button size="sm" onClick={() => copyText(command, 'Setup command')}>
            <Copy /> Copy command
          </Button>
        </div>
        <pre className="whitespace-pre-wrap break-all p-3 font-mono text-xs leading-5">{command}</pre>
      </div>
      <Help>
        It installs the <Code>solidtrace</Code> CLI and the Claude Code plugin, and turns on auto-update. Then it opens
        Console in the browser, where you approve the sign-in. After that, start a new Claude Code session. The check mark
        shows after the first upload from this machine.
      </Help>
      <details className="group border-t pt-4">
        <summary className="flex w-fit cursor-pointer list-none items-center gap-1.5 text-sm font-medium [&::-webkit-details-marker]:hidden">
          <ChevronRight className="size-4 transition-transform group-open:rotate-90" />
          Trouble?
        </summary>
        <div className="mt-4 space-y-8 pl-6">
          <div className="space-y-3">
            <h3 className="text-sm font-semibold">Ask Claude Code to do the setup</h3>
            <Help>
              Use this when the command stops with an error. Paste it into Claude Code on this machine. Claude Code reads
              the install guide, does each step, and asks you to approve the sign-in.
            </Help>
            <p className="whitespace-pre-wrap break-words border bg-muted/40 p-3 text-sm leading-6">{trouble.install_prompt}</p>
            <Button variant="outline" size="sm" onClick={() => copyText(trouble.install_prompt, 'Install prompt')}>
              <Copy /> Copy prompt
            </Button>
          </div>
          <div className="space-y-4">
            <div className="space-y-1">
              <h3 className="text-sm font-semibold">Do the steps yourself</h3>
              <Help>
                The command does these steps. Use them when this machine cannot get to <Code>raw.githubusercontent.com</Code>.
              </Help>
              {versionNote && <Help>{versionNote}</Help>}
            </div>
            <ManualStep number={1} title="Install the CLI" about="The script checks the SHA-256 of the CLI before it installs it in ~/.local/bin.">
              <Snippet code={trouble.install_command} what="Install command" />
            </ManualStep>
            <ManualStep number={2} title="Install the plugin" about="Then make sure that the list shows solidtrace@solidtrace as enabled.">
              <Snippet code={trouble.plugin_commands.join('\n')} what="Plugin commands" />
              <Snippet code={trouble.plugin_check_command} what="Plugin check command" />
            </ManualStep>
            <ManualStep number={3} title="Sign in" about="It opens Console in the browser. On a machine with no browser, it gives a code for the device page.">
              <Snippet code={trouble.login_command} what="Login command" />
            </ManualStep>
            <ManualStep number={4} title="Check it works" about="Start a new Claude Code session first. The command marks each part with ✓ or ✗, and tells you what to do for each ✗.">
              <Snippet code={trouble.status_command} what="Status command" />
            </ManualStep>
          </div>
        </div>
      </details>
    </>
  )
}

function ManualStep({ number, title, about, children }: { number: number; title: string; about: string; children: ReactNode }) {
  return (
    <div className="space-y-2">
      <h4 className="text-sm font-medium">{number}. {title}</h4>
      <Help>{about}</Help>
      {children}
    </div>
  )
}

function Snippet({ code, what }: { code: string; what: string }) {
  const label = `Copy the ${what.toLowerCase()}`
  return (
    <div className="flex items-start border bg-muted/40">
      <pre className="min-w-0 flex-1 whitespace-pre-wrap break-words p-3 font-mono text-xs leading-5">{code}</pre>
      <Button variant="ghost" size="icon-sm" className="m-1.5" onClick={() => copyText(code, what)} aria-label={label} title={label}>
        <Copy />
      </Button>
    </div>
  )
}
