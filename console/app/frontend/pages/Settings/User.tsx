import { Link, router, useForm, usePage } from '@inertiajs/react'
import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { Card, CardHeader, CardTitle, CardContent, CardFooter } from '@/components/ui/card'
import { Button, buttonVariants } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { SecondStepFields, emptySecondStepAnswer, sendWithPasskeyProof, type SecondStepProof } from '@/components/SecondStepFields'
import { PasskeysCard, type PasskeyRow } from '@/components/PasskeysCard'
import { SignedInClientsCard, type SignedInClientRow } from '@/components/SignedInClientsCard'
import { passkeysSupported, type PasskeyOfferHere } from '@/lib/passkeys'
import { User } from '@/types'
import { toast } from 'sonner'
import { useState } from 'react'

interface SettingsUserProps {
  user: User
  authenticator_app: { set_up_at: string } | null
  recovery_codes_left: number | null
  passkey_offer: PasskeyOfferHere
  passkeys: PasskeyRow[]
  signed_in_clients: SignedInClientRow[]
  return_organization: { name: string; slug: string } | null
  forge_token: PersonTokenState | null
  claude_token: PersonTokenState | null
  dev_environment_sign_in: { on_since: string | null; path: string } | null
}

interface PersonTokenState {
  set_at: string | null
  path: string
  error: string | null
}

export default function SettingsUser({ user, authenticator_app, recovery_codes_left, passkey_offer, passkeys, signed_in_clients, return_organization, forge_token, claude_token, dev_environment_sign_in }: SettingsUserProps) {
  const { url } = usePage()
  const proof: SecondStepProof = {
    authenticatorApp: !!authenticator_app,
    passkey: passkey_offer.here && passkeysSupported() && passkeys.some((passkey) => !passkey.other_host),
  }
  const { data, setData, put, processing, errors, transform } = useForm({
    name: user.name,
    email: user.email
  })

  transform((data) => ({
    user: data
  }))

  const submit: React.FormEventHandler = (e) => {
    e.preventDefault()
    put(url, {
      onError: () => toast.error('Failed to update profile')
    })
  }

  return (
    <SettingsLayout>
      <PageHeader title="Account" description="Your name as others in the Organization see it." />
      <div className="space-y-6">
        <Card>
          <form onSubmit={submit} aria-label="Profile">
            <CardHeader>
              <CardTitle>Profile</CardTitle>
            </CardHeader>
            <CardContent className="space-y-6 pb-2">
              <div className="space-y-2">
                <Label htmlFor="email">Email</Label>
                <Input
                  id="email"
                  value={data.email}
                  disabled
                  placeholder="your-email@example.com"
                />
                <p className="text-xs text-muted-foreground">
                  Email usage is managed by your organization administrator or via support.
                </p>
              </div>

              <div className="space-y-2">
                <Label htmlFor="name">Name</Label>
                <Input
                  id="name"
                  value={data.name}
                  onChange={(e) => setData('name', e.target.value)}
                  placeholder="Enter your full name"
                />
                {errors.name && (
                  <p className="text-sm font-medium text-destructive">{errors.name}</p>
                )}
              </div>
            </CardContent>
            <CardFooter className="justify-end">
              <Button type="submit" disabled={processing}>
                {processing ? 'Saving…' : 'Save changes'}
              </Button>
            </CardFooter>
          </form>
        </Card>
        <TwoFactorCard authenticatorApp={authenticator_app} hasPasskeys={passkeys.length > 0} proof={proof} />
        {recovery_codes_left !== null && <RecoveryCodesCard left={recovery_codes_left} proof={proof} />}
        <PasskeysCard
          offer={passkey_offer}
          passkeys={passkeys}
          proof={proof}
          twoFactor={!!authenticator_app || passkeys.length > 0}
          returnOrganization={return_organization?.slug}
        />
        <SignedInClientsCard clients={signed_in_clients} />
        {forge_token && <PersonTokenCard kind={forgeToken} state={forge_token} />}
        {claude_token && <PersonTokenCard kind={claudeToken} state={claude_token} />}
        {dev_environment_sign_in && <DevEnvironmentSignInCard {...dev_environment_sign_in} />}
      </div>
    </SettingsLayout>
  )
}

interface PersonTokenKind {
  key: string
  slug: string
  name: string
  about: React.ReactNode
  notSet: string
  clearConfirm: string
}

const forgeToken: PersonTokenKind = {
  key: 'forge_token',
  slug: 'forge-token',
  name: 'Personal Bitbucket token',
  about: <>
    Your dev environments clone, save and commit with your Personal Bitbucket token, with your name and email.
    It is a Bitbucket API token of your Atlassian account. Make it at id.atlassian.com (Security → API tokens →
    Create API token with scopes), with the expiry date one year from today (the maximum), for the app
    Bitbucket. Type read:repository write:repository in the scope search, and select the 2 scopes that it
    shows: read:repository:bitbucket and write:repository:bitbucket. When it expires, set a new one.
  </>,
  notSet: 'Not set: you cannot start a dev environment.',
  clearConfirm: 'Clear your Personal Bitbucket token? You cannot start a dev environment until you set a new one.',
}

const claudeToken: PersonTokenKind = {
  key: 'claude_token',
  slug: 'claude-token',
  name: 'Personal Claude token',
  about: <>
    Each shell of your dev environments starts <code>claude</code> signed in to your Claude account with your Personal
    Claude token. Run <code>claude setup-token</code> on your computer, and paste the token that it prints. Each VM of a
    dev environment gets the token when that VM starts: a set or a clear reaches the next VM, not the VM that runs.
    When the token expires, set a new one.
  </>,
  notSet: 'Not set: you cannot start a dev environment.',
  clearConfirm: 'Clear your Personal Claude token? A dev environment that runs keeps it until its VM ends. You cannot start a dev environment until you set a new one.',
}

function PersonTokenCard({ kind, state }: { kind: PersonTokenKind; state: PersonTokenState }) {
  const { data, setData, put, processing, reset } = useForm({ token: '' })
  const { errors } = usePage<{ errors: Record<string, string | undefined> }>().props
  const error = errors[kind.key] ?? state.error
  const submit: React.FormEventHandler = (e) => {
    e.preventDefault()
    put(state.path, { preserveScroll: true, onSuccess: () => reset('token') })
  }
  const clear = () => {
    if (window.confirm(kind.clearConfirm)) {
      router.delete(state.path, { preserveScroll: true })
    }
  }

  return (
    <Card data-section={kind.slug}>
      <form onSubmit={submit} aria-label={`Set your ${kind.name}`}>
        <CardHeader>
          <CardTitle>{kind.name}</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4 pb-2">
          <p className="text-sm text-muted-foreground">{kind.about}</p>
          {!state.error && (
            <p className="text-sm" data-fact={`${kind.slug}-state`}>
              {state.set_at
                ? <>Set on <time dateTime={state.set_at}>{new Date(state.set_at).toLocaleDateString(undefined, { dateStyle: 'medium' })}</time>.</>
                : kind.notSet}
            </p>
          )}
          <div className="space-y-2 max-w-sm">
            <Label htmlFor={kind.key}>{state.set_at ? `New ${kind.name}` : kind.name}</Label>
            <Input
              id={kind.key}
              type="password"
              autoComplete="off"
              value={data.token}
              onChange={(e) => setData('token', e.target.value)}
            />
            {error && <p className="text-sm font-medium text-destructive" data-fact={`${kind.slug}-error`}>{error}</p>}
          </div>
        </CardContent>
        <CardFooter className="justify-end gap-2">
          {state.set_at && (
            <Button type="button" variant="outline" onClick={clear} data-action={`clear-${kind.slug}`}>Clear</Button>
          )}
          <Button type="submit" disabled={processing || data.token.trim() === ''} data-action={`set-${kind.slug}`}>
            {processing ? 'Saving…' : 'Set token'}
          </Button>
        </CardFooter>
      </form>
    </Card>
  )
}

function DevEnvironmentSignInCard({ on_since, path }: { on_since: string | null; path: string }) {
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
              ? <span>On since <time dateTime={on_since}>{new Date(on_since).toLocaleDateString(undefined, { dateStyle: 'medium' })}</time>.</span>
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

function TwoFactorCard({ authenticatorApp, hasPasskeys, proof }: {
  authenticatorApp: SettingsUserProps['authenticator_app']
  hasPasskeys: boolean
  proof: SecondStepProof
}) {
  const { data, setData, delete: destroy, processing } = useForm(emptySecondStepAnswer)

  const remove: React.FormEventHandler = (e) => {
    e.preventDefault()
    destroy('/authenticator_app', { preserveScroll: true, onFinish: () => setData(emptySecondStepAnswer) })
  }

  if (!authenticatorApp) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>Two-factor</CardTitle>
        </CardHeader>
        <CardContent className="pb-2">
          <p className="text-sm text-muted-foreground">
            {hasPasskeys
              ? 'On with your Passkeys: after your password, signing in asks for one of them. An Authenticator app works too.'
              : 'Off: your password alone signs you in. With an Authenticator app or a Passkey, signing in also asks for a code from the app, or for the Passkey.'}
          </p>
        </CardContent>
        <CardFooter className="justify-end">
          <Link href="/authenticator_app/new" className={buttonVariants()}>Set up an Authenticator app</Link>
        </CardFooter>
      </Card>
    )
  }

  return (
    <Card>
      <form onSubmit={remove} aria-label="Remove Authenticator app">
        <CardHeader>
          <CardTitle>Two-factor</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4 pb-2">
          <p className="text-sm text-muted-foreground">
            On: signing in asks for a code from the authenticator app you set up on{' '}
            {new Date(authenticatorApp.set_up_at).toLocaleDateString(undefined, { dateStyle: 'medium' })}.
            To move to a new phone, remove it and set it up again.
            {hasPasskeys ? ' Your Passkeys keep Two-factor on.' : ' Removing it turns Two-factor off and throws away your Recovery codes.'}
          </p>
          <div className="max-w-xs">
            <SecondStepFields
              id="remove-code"
              answer={data}
              onChange={setData}
              authenticatorApp={proof.authenticatorApp}
              onPasskey={proof.passkey ? () => sendWithPasskeyProof('delete', '/authenticator_app') : undefined}
            />
          </div>
        </CardContent>
        <CardFooter className="justify-end">
          <Button type="submit" variant="destructive" disabled={processing}>
            {processing ? 'Removing…' : 'Remove Authenticator app'}
          </Button>
        </CardFooter>
      </form>
    </Card>
  )
}

function RecoveryCodesCard({ left, proof }: { left: number, proof: SecondStepProof }) {
  const { data, setData, post, processing } = useForm(emptySecondStepAnswer)

  const makeNew: React.FormEventHandler = (e) => {
    e.preventDefault()
    post('/recovery_codes', { preserveScroll: true, onFinish: () => setData(emptySecondStepAnswer) })
  }

  return (
    <Card>
      <form onSubmit={makeNew} aria-label="Make new Recovery codes">
        <CardHeader>
          <CardTitle>Recovery codes</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4 pb-2">
          <p className="text-sm text-muted-foreground">
            {left === 0
              ? 'You have no Recovery codes left. Make new ones, so you can still sign in if you lose your phone or Passkeys.'
              : `You have ${left} Recovery code${left === 1 ? '' : 's'} left. Each signs you in once if you can't use your Authenticator app or Passkeys.`}
            {' '}A new set replaces the old one.
          </p>
          <div className="max-w-xs">
            <SecondStepFields
              id="new-codes-code"
              answer={data}
              onChange={setData}
              authenticatorApp={proof.authenticatorApp}
              onPasskey={proof.passkey ? () => sendWithPasskeyProof('post', '/recovery_codes') : undefined}
            />
          </div>
        </CardContent>
        <CardFooter className="justify-end">
          <Button type="submit" variant="outline" disabled={processing}>
            {processing ? 'Making…' : 'Make new Recovery codes'}
          </Button>
        </CardFooter>
      </form>
    </Card>
  )
}
