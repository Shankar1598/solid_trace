import { Link, router, useForm, usePage } from '@inertiajs/react'
import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { Card, CardHeader, CardTitle, CardContent, CardFooter } from '@/components/ui/card'
import { Button, buttonVariants } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { SecondStepFields, emptySecondStepAnswer, sendWithPasskeyProof, type SecondStepProof } from '@/components/SecondStepFields'
import { PasskeysCard, type PasskeyRow } from '@/components/PasskeysCard'
import { SignedInClientsCard, type SignedInClientRow } from '@/components/SignedInClientsCard'
import { passkeysSupported, type PasskeyOfferHere } from '@/lib/passkeys'
import { User } from '@/types'
import { toast } from 'sonner'

interface SettingsUserProps {
  user: User
  // The Authenticator app once set up, or null.
  authenticator_app: { set_up_at: string } | null
  // How many Recovery codes are unused, or null without Two-factor.
  recovery_codes_left: number | null
  // Where Passkeys are offered and whether here, and the user's Passkeys,
  // those for another host too.
  passkey_offer: PasskeyOfferHere
  passkeys: PasskeyRow[]
  // The live Grants that have had a token, newest first.
  signed_in_clients: SignedInClientRow[]
  // The Organization the set-up page sent the user from (?org=), which
  // adding a first Passkey returns to.
  return_organization: { name: string; slug: string } | null
  // The user's Personal Bitbucket token for dev environments: when it was set
  // (null: not set), never the token. null on a page with no Organization
  // or no Dispatcher.
  forge_token: ForgeTokenState | null
}

interface ForgeTokenState {
  set_at: string | null
  // Where the form sets and clears the token.
  path: string
  // Why the Dispatcher did not say whether the token is set.
  error: string | null
}

export default function SettingsUser({ user, authenticator_app, recovery_codes_left, passkey_offer, passkeys, signed_in_clients, return_organization, forge_token }: SettingsUserProps) {
  const { url } = usePage()
  // How the user can prove it's them: a code, a Recovery code (always), or
  // one of their Passkeys for this host, on a page opened there.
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
    // Saved where the page was served: User settings live with and without an Organization.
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
        {forge_token && <ForgeTokenCard state={forge_token} />}
      </div>
    </SettingsLayout>
  )
}

// The user's Personal Bitbucket token, which their dev environments clone,
// save and commit with (UserForgeTokensController). The field is
// write-only: the card shows only when the token was set.
function ForgeTokenCard({ state }: { state: ForgeTokenState }) {
  const { data, setData, put, processing, reset } = useForm({ token: '' })
  // Why a set or a clear failed (the page's errors, for the two), else
  // why the Dispatcher did not say whether the token is set.
  const { errors } = usePage<{ errors: Record<string, string | undefined> }>().props
  const error = errors.forge_token ?? state.error
  const submit: React.FormEventHandler = (e) => {
    e.preventDefault()
    put(state.path, { preserveScroll: true, onSuccess: () => reset('token') })
  }
  const clear = () => {
    if (window.confirm('Clear your Personal Bitbucket token? You cannot start a dev environment until you set a new one.')) {
      router.delete(state.path, { preserveScroll: true })
    }
  }

  return (
    <Card data-section="forge-token">
      <form onSubmit={submit} aria-label="Set your Personal Bitbucket token">
        <CardHeader>
          <CardTitle>Personal Bitbucket token</CardTitle>
        </CardHeader>
        <CardContent className="space-y-4 pb-2">
          <p className="text-sm text-muted-foreground">
            Your dev environments clone, save and commit with your Personal Bitbucket token, with your name and email.
            It is a Bitbucket API token of your Atlassian account. Make it at id.atlassian.com (Security → API tokens →
            Create API token with scopes), with the expiry date one year from today (the maximum), for the app
            Bitbucket. Type read:repository write:repository in the scope search, and select the 2 scopes that it
            shows: read:repository:bitbucket and write:repository:bitbucket. When it expires, set a new one.
          </p>
          {!state.error && (
            <p className="text-sm" data-fact="forge-token-state">
              {state.set_at
                ? <>Set on <time dateTime={state.set_at}>{new Date(state.set_at).toLocaleDateString(undefined, { dateStyle: 'medium' })}</time>.</>
                : 'Not set: you cannot start a dev environment.'}
            </p>
          )}
          <div className="space-y-2 max-w-sm">
            <Label htmlFor="forge_token">{state.set_at ? 'New Personal Bitbucket token' : 'Personal Bitbucket token'}</Label>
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
          {state.set_at && (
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

// Two-factor: set up an Authenticator app on its own page, or remove it with
// a code, a Passkey or a Recovery code (AuthenticatorAppsController). Passkeys
// count as Two-factor too, and have their own card.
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

// Recovery codes: how many are left, and a new set, which replaces the old,
// for a code, a Passkey or a Recovery code (RecoveryCodesController). The new set is
// shown once on its own page.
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
