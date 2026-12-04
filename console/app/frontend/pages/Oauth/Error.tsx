import AuthLayout from '@/components/layouts/AuthLayout'

export default function OauthError({ message, description }: { message: string; description?: string }) {
  return (
    <AuthLayout title="Sign-in stopped" description={description ?? 'Console did not send you back to the program.'}>
      <p role="alert" className="text-sm">{message}</p>
    </AuthLayout>
  )
}
