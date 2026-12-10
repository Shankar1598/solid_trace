import * as Sentry from '@sentry/react'
import type { BrowserErrors } from '@/types'
import { csrfToken } from './apiTokens'

export const TUNNEL = '/browser_errors'

export function reportBrowserErrors(config: BrowserErrors | null | undefined) {
  if (!config) return
  Sentry.init({
    dsn: `${window.location.protocol}//browser@${window.location.host}/0`,
    tunnel: TUNNEL,
    release: config.release ?? undefined,
    environment: config.environment,
    integrations: defaults => defaults.filter(integration => integration.name !== 'BrowserSession'),
    sendClientReports: false,
    transport: options => Sentry.makeFetchTransport(options, (input, init) =>
      window.fetch(input, { ...init, headers: { ...init?.headers, 'X-CSRF-Token': csrfToken() } })),
  })
}
