import { Link } from '@inertiajs/react'
import { Bot } from 'lucide-react'
import { buttonVariants } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'

/** Shown in place of a page's rows while the Organization has no Agent Project: how to turn Agent sessions on. */
export function TurnOnAgentSessions({ canTurnOn, settingsPath }: { canTurnOn: boolean; settingsPath: string }) {
  return (
    <Card className="border-dashed" data-notice="agent-sessions-off">
      <CardContent className="flex flex-col items-center justify-center py-12 text-center">
        <Bot className="mb-4 h-12 w-12 text-muted-foreground opacity-50" aria-hidden />
        <h2 className="text-lg font-medium">Agent sessions are off</h2>
        <p className="mb-4 max-w-md text-sm text-muted-foreground">
          {canTurnOn
            ? 'Turn them on in Settings → Agent sessions, with the repositories whose Agent sessions upload.'
            : 'An Admin of this Organization turns them on in Settings → Agent sessions.'}
        </p>
        <Link href={settingsPath} className={buttonVariants({ variant: canTurnOn ? 'default' : 'outline' })}>
          {canTurnOn ? 'Turn on Agent sessions' : 'Open the settings'}
        </Link>
      </CardContent>
    </Card>
  )
}
