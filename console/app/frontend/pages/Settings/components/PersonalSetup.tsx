import { useState } from 'react'
import { router, useForm, usePage } from '@inertiajs/react'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

export interface ForgeTokenState {
  set_at: string | null
  path: string
  error: string | null
}

const NAME = 'Personal Bitbucket token'
const ATLASSIAN_TOKENS = 'https://id.atlassian.com/manage-profile/security/api-tokens'
const LINK = 'underline underline-offset-4'

const day = (iso: string) => new Date(iso).toLocaleDateString(undefined, { dateStyle: 'medium' })

// `state` is undefined while Console asks the Dispatcher. The form shows at
// once, because its path does not need the answer.
export function ForgeTokenCard({ path, state }: { path: string; state: ForgeTokenState | undefined }) {
  const { data, setData, put, processing, reset } = useForm({ token: '' })
  const { errors } = usePage<{ errors: Record<string, string | undefined> }>().props
  const error = errors.forge_token ?? state?.error
  const setAt = state?.set_at
  const submit: React.FormEventHandler = (e) => {
    e.preventDefault()
    put(path, { preserveScroll: true, onSuccess: () => reset('token') })
  }
  const clear = () => {
    if (window.confirm(`Clear your ${NAME}? You cannot start a dev environment until you set a new one.`)) {
      router.delete(path, { preserveScroll: true })
    }
  }

  return (
    <Card data-section="forge-token">
      <form onSubmit={submit} aria-label={`Set your ${NAME}`}>
        <CardHeader>
          <CardTitle>{NAME}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4 pb-2">
          <p className="text-sm text-muted-foreground">
            Your dev environments clone, save and commit with this token, with your name and email. When it expires, set a new one.
          </p>
          <p className="text-sm">
            How to get it: on <a href={ATLASSIAN_TOKENS} target="_blank" rel="noreferrer" className={LINK}>id.atlassian.com</a>,
            create an API token with scopes for the app Bitbucket, with the scopes <code className="font-mono text-xs">read:repository:bitbucket</code> and{' '}
            <code className="font-mono text-xs">write:repository:bitbucket</code>, and an expiry of one year.
          </p>
          {!state ? (
            <p className="text-sm text-muted-foreground">Checking the token…</p>
          ) : !state.error && (
            <p className="text-sm" data-fact="forge-token-state">
              {setAt
                ? <>Set on <time dateTime={setAt}>{day(setAt)}</time>.</>
                : 'Not set: you cannot start a dev environment.'}
            </p>
          )}
          <div className="max-w-sm space-y-2">
            <Label htmlFor="forge_token">{setAt ? `New ${NAME}` : NAME}</Label>
            <Input
              id="forge_token"
              type="password"
              autoComplete="off"
              value={data.token}
              onChange={(e) => setData('token', e.target.value)}
            />
            {error && <p className="text-sm font-medium text-destructive" data-fact="forge-token-error">{error}</p>}
          </div>
        </CardContent>
        <CardFooter className="justify-end gap-2">
          {setAt && (
            <Button type="button" variant="outline" onClick={clear} data-action="clear-forge-token">Clear</Button>
          )}
          <Button type="submit" disabled={processing || data.token.trim() === ''} data-action="set-forge-token">
            {processing ? 'Saving…' : 'Set token'}
          </Button>
        </CardFooter>
      </form>
    </Card>
  )
}

export function DevEnvironmentSignInCard({ on_since, path }: { on_since: string | null; path: string }) {
  const { errors } = usePage<{ errors: Record<string, string | undefined> }>().props
  const [processing, setProcessing] = useState(false)
  const change = (on: boolean) => {
    if (!on && !window.confirm('Turn off the sign-in of your dev environments? The dev environments that run lose it at once.')) {
      return
    }
    const options = { preserveScroll: true, onStart: () => setProcessing(true), onFinish: () => setProcessing(false) }
    if (on) {
      router.put(path, {}, options)
    } else {
      router.delete(path, options)
    }
  }

  return (
    <Card data-section="dev-environment-sign-in">
      <CardHeader>
        <CardTitle>Sign in my Dev environments</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4 pb-6">
        <p className="text-sm text-muted-foreground">
          On: each dev environment that you start gets its own token, which acts as you until the dev environment ends.
          With it, <code>solidtrace capture</code> uploads your Agent sessions and the solidtrace MCP server works in{' '}
          <code>claude</code>, with no sign-in. It is on by default: Console turns it on for you in 10 minutes or less.
          Off: Console revokes your sign-in token and the token of each dev environment that runs, and does not turn it
          on again. Only you can turn it on again, here.
        </p>
        <div className="flex items-center gap-3">
          <Switch
            id="dev-environment-sign-in"
            checked={!!on_since}
            disabled={processing}
            onCheckedChange={change}
            data-action="dev-environment-sign-in"
          />
          <Label htmlFor="dev-environment-sign-in" data-fact="dev-environment-sign-in-state">
            {on_since
              ? <span>On since <time dateTime={on_since}>{day(on_since)}</time>.</span>
              : 'Off: the CLI and the MCP server in your dev environments ask you to sign in.'}
          </Label>
        </div>
        {errors.dev_environment_sign_in && (
          <p className="text-sm font-medium text-destructive" data-fact="dev-environment-sign-in-error">{errors.dev_environment_sign_in}</p>
        )}
      </CardContent>
    </Card>
  )
}
