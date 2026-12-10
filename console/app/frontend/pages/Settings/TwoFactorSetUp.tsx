import { Link, router, useForm } from '@inertiajs/react'
import { FormEventHandler } from 'react'
import { FactorProofFields, emptyFactorProof, passkeyAnswer } from '@/components/SecondStepFields'
import { passkeysSupported } from '@/lib/passkeys'
import SettingsLayout from '@/components/layouts/SettingsLayout'
import { PageHeader } from '@/components/PageHeader'
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from '@/components/ui/card'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

interface TwoFactorSetUpProps {
  secret: string
  uri: string
  qr_code: string
  return_organization: { name: string; slug: string; requires_two_factor: boolean; to_approval_page: boolean } | null
  passkeys_here: boolean
  proof: { two_factor: boolean; passkey: boolean }
}

export default function TwoFactorSetUp({ secret, uri, qr_code, return_organization, passkeys_here, proof }: TwoFactorSetUpProps) {
  const { data, setData, post, processing } = useForm({
    code: '',
    org: return_organization?.slug ?? '',
    proof: emptyFactorProof,
  })
  const reset = () => setData((data) => ({ ...data, code: '', proof: emptyFactorProof }))

  const submit: FormEventHandler = (e) => {
    e.preventDefault()
    post('/authenticator_app', { onFinish: reset })
  }

  const confirmWithPasskey = async () => {
    const credential = await passkeyAnswer('/passkeys/proof_options')
    if (credential) router.post('/authenticator_app', { code: data.code, org: data.org, proof: { credential } }, { onFinish: reset })
  }

  return (
    <SettingsLayout>
      <PageHeader
        title="Set up Two-factor"
        description="Once it's on, signing in asks for a code from your Authenticator app after your password."
      />
      {return_organization?.requires_two_factor && (
        <p role="status" className="mb-4 max-w-xl rounded-md border px-4 py-3 text-sm">
          {return_organization.name} requires Two-factor. Set it up to open {return_organization.name}.
        </p>
      )}
      <Card className="max-w-xl">
        <form onSubmit={submit}>
          <CardHeader>
            <CardTitle>Authenticator app</CardTitle>
          </CardHeader>
          <CardContent className="space-y-6">
            <div className="space-y-3">
              <p className="text-sm">
                1. Scan this QR code with an Authenticator app, such as 1Password, Google Authenticator or Authy.
              </p>
              <div
                className="w-48 bg-white p-3 [&_svg]:h-auto [&_svg]:w-full"
                role="img"
                aria-label="QR code for your Authenticator app"
                dangerouslySetInnerHTML={{ __html: qr_code }}
              />
              <p className="text-sm text-muted-foreground">
                Can't scan it? Enter this key instead:{' '}
                <code aria-label="Secret key" className="whitespace-nowrap font-mono text-foreground">
                  {secret.match(/.{1,4}/g)?.join(' ')}
                </code>
                {' '}or <a href={uri} className="underline underline-offset-2">open it in an app on this device</a>.
              </p>
            </div>

            <div className="space-y-2">
              <Label htmlFor="code">2. Enter the code the app shows</Label>
              <Input
                id="code"
                inputMode="numeric"
                autoComplete="one-time-code"
                placeholder="123456"
                maxLength={7}
                className="max-w-40"
                value={data.code}
                onChange={(e) => setData('code', e.target.value)}
                required
              />
            </div>

            <div className="max-w-xs">
              <FactorProofFields
                id="set-up-proof"
                twoFactor={proof.two_factor}
                proof={{ authenticatorApp: false, passkey: proof.passkey && passkeysSupported() }}
                answer={data.proof}
                onChange={(answer) => setData('proof', answer)}
                onPasskey={confirmWithPasskey}
              />
            </div>
          </CardContent>
          <CardFooter className="justify-between">
            <Link href="/user_settings" className="text-sm text-muted-foreground underline-offset-2 hover:underline">
              Cancel
            </Link>
            <Button type="submit" disabled={processing}>
              {processing ? 'Checking…' : 'Turn on Two-factor'}
            </Button>
          </CardFooter>
        </form>
      </Card>
      {return_organization && (
        <p className="mt-4 text-sm text-muted-foreground">
          {return_organization.to_approval_page
            ? `Once it's on, you'll go back to the approval page for ${return_organization.name}.`
            : `Once it's on, you'll go back to ${return_organization.name}.`}
        </p>
      )}
      {passkeys_here && (
        <p className="mt-4 text-sm text-muted-foreground">
          Rather use your fingerprint, face or PIN?{' '}
          <Link
            href={return_organization ? `/user_settings?org=${encodeURIComponent(return_organization.slug)}` : '/user_settings'}
            className="underline underline-offset-2 hover:text-foreground"
          >
            Add a Passkey on Settings → User
          </Link>{' '}
          instead.
        </p>
      )}
      <p className="mt-4 text-sm text-muted-foreground">
        Not now?{' '}
        <Link href="/session" method="delete" as="button" className="underline underline-offset-2 hover:text-foreground">
          Sign out
        </Link>
      </p>
    </SettingsLayout>
  )
}
