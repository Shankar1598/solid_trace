export interface UrlFallback {
  url: string
  source: 'CONSOLE_URL' | 'request' | 'PUBLIC_INGEST_URL' | 'console_url'
}

export function fallbackHint(fallback: UrlFallback | null): string {
  if (!fallback) return 'Blank leaves Console without a URL for links built outside a request.'
  switch (fallback.source) {
    case 'CONSOLE_URL': return `Blank uses CONSOLE_URL: ${fallback.url}`
    case 'request': return `Blank uses the address Console was reached at: ${fallback.url}`
    case 'PUBLIC_INGEST_URL': return `Blank uses PUBLIC_INGEST_URL: ${fallback.url}`
    case 'console_url': return `Blank uses Console's host at port 4000: ${fallback.url}`
  }
}

export function requiredScheme(https: string | number | boolean | null | undefined): 'https' | 'http' | null {
  if (https === 'On') return 'https'
  if (https === 'Off') return 'http'
  return null
}
