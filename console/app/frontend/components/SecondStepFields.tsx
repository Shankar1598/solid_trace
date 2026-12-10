import { useState } from 'react'
import { router } from '@inertiajs/react'
import { KeyRound } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { getPasskey, passkeyCancelled, passkeyOptions, type PublicKeyCredentialJSON } from '@/lib/passkeys'
import { PasswordInput } from '@/components/PasswordInput'

export type SecondStepAnswer = { code: string; recovery_code: string }

export const emptySecondStepAnswer: SecondStepAnswer = { code: '', recovery_code: '' }

export async function passkeyAnswer(optionsPath: string): Promise<PublicKeyCredentialJSON | null> {
  try {
    return await getPasskey(await passkeyOptions<PublicKeyCredentialRequestOptionsJSON>(optionsPath))
  } catch (error) {
    if (!passkeyCancelled(error)) toast.error(error instanceof Error ? error.message : "That Passkey didn't work.")
    return null
  }
}

export type SecondStepProof = { authenticatorApp: boolean; passkey: boolean }

export async function sendWithPasskeyProof(method: 'post' | 'delete', path: string) {
  const credential = await passkeyAnswer('/passkeys/proof_options')
  if (credential) router.visit(path, { method, data: { credential }, preserveScroll: true })
}

export type FactorProof = SecondStepAnswer & { password: string }

export const emptyFactorProof: FactorProof = { ...emptySecondStepAnswer, password: '' }

export function FactorProofFields({ twoFactor, proof, answer, onChange, id, onPasskey }: {
  twoFactor: boolean
  proof: SecondStepProof
  answer: FactorProof
  onChange: (answer: FactorProof) => void
  id: string
  onPasskey?: () => void
}) {
  if (twoFactor) {
    return (
      <SecondStepFields
        id={id}
        answer={answer}
        onChange={(changed) => onChange({ ...answer, ...changed })}
        authenticatorApp={proof.authenticatorApp}
        onPasskey={proof.passkey ? onPasskey : undefined}
      />
    )
  }
  return (
    <div className="space-y-2">
      <Label htmlFor={`${id}-password`}>Your password</Label>
      <PasswordInput
        id={`${id}-password`}
        autoComplete="current-password"
        value={answer.password}
        onChange={(e) => onChange({ ...answer, password: e.target.value })}
        required
      />
    </div>
  )
}

export function SecondStepFields({ answer, onChange, id = 'code', autoFocus, authenticatorApp = true, onPasskey }: {
  answer: SecondStepAnswer
  onChange: (answer: SecondStepAnswer) => void
  id?: string
  autoFocus?: boolean
  authenticatorApp?: boolean
  onPasskey?: () => void
}) {
  const [recovery, setRecovery] = useState(!authenticatorApp)
  const switchTo = (useRecovery: boolean) => {
    setRecovery(useRecovery)
    onChange(emptySecondStepAnswer)
  }

  return (
    <div className="space-y-2">
      {onPasskey && (
        <div className="pb-2">
          <Button type="button" variant="outline" className="w-full" onClick={onPasskey}>
            <KeyRound className="mr-2 h-4 w-4" />Use a Passkey
          </Button>
        </div>
      )}
      {recovery ? (
        <>
          <Label htmlFor={`${id}-recovery`}>Recovery code</Label>
          <Input
            id={`${id}-recovery`}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            placeholder="xxxx-xxxx-xxxx-xxxx"
            className="font-mono"
            value={answer.recovery_code}
            onChange={(e) => onChange({ ...answer, recovery_code: e.target.value })}
            autoFocus={authenticatorApp || autoFocus}
            required
          />
        </>
      ) : (
        <>
          <Label htmlFor={id}>Code from your Authenticator app</Label>
          <Input
            id={id}
            inputMode="numeric"
            autoComplete="one-time-code"
            placeholder="123456"
            maxLength={7}
            value={answer.code}
            onChange={(e) => onChange({ ...answer, code: e.target.value })}
            autoFocus={autoFocus}
            required
          />
        </>
      )}
      {authenticatorApp && (
        <button
          type="button"
          className="text-sm text-muted-foreground underline-offset-2 hover:underline"
          onClick={() => switchTo(!recovery)}
        >
          {recovery ? 'Use your Authenticator app instead' : 'Use a Recovery code instead'}
        </button>
      )}
    </div>
  )
}
