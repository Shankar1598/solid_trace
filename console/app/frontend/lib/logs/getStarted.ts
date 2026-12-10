export interface IngestTarget {
  url: string
  projectId: number
  key: string | null
}

export interface Snippet {
  id: 'curl' | 'vector' | 'fluent-bit' | 'sentry' | 'otel-collector' | 'otel-sdk'
  label: string
  note: string
  code: string
}

const NO_KEY = 'YOUR_PROJECT_KEY'

function logsRoute({ url }: IngestTarget): URL {
  const base = new URL(url)
  base.pathname = `${base.pathname.replace(/\/+$/, '')}/api/logs`
  return base
}

export function sentryDsn(target: IngestTarget): string {
  const base = new URL(target.url)
  return `${base.protocol}//${target.key ?? NO_KEY}@${base.host}${base.pathname.replace(/\/+$/, '')}/${target.projectId}`
}

function otlpEndpoint({ url }: IngestTarget): string {
  return new URL(url).href.replace(/\/+$/, '')
}

export function snippets(target: IngestTarget): Snippet[] {
  const key = target.key ?? NO_KEY
  const route = logsRoute(target)
  const https = route.protocol === 'https:'
  const otlp = otlpEndpoint(target)
  const port = route.port || (https ? '443' : '80')
  return [
    {
      id: 'curl',
      label: 'curl',
      note: 'Sends one Log. A JSON array or NDJSON sends many.',
      code: [
        `curl -X POST '${route}' \\`,
        `  -H 'Authorization: Bearer ${key}' \\`,
        `  -H 'Content-Type: application/json' \\`,
        `  -d '{"message": "Hello from curl", "level": "info", "service": "api"}'`,
      ].join('\n'),
    },
    {
      id: 'vector',
      label: 'Vector',
      note: "A sink for vector.yaml. Set inputs to your sources' names.",
      code: [
        'sinks:',
        '  solidtrace:',
        '    type: http',
        '    inputs: [app_logs]',
        `    uri: ${route}`,
        '    encoding:',
        '      codec: json',
        '    auth:',
        '      strategy: bearer',
        `      token: ${key}`,
      ].join('\n'),
    },
    {
      id: 'fluent-bit',
      label: 'Fluent Bit',
      note: 'An output for fluent-bit.conf.',
      code: [
        '[OUTPUT]',
        '    Name             http',
        '    Match            *',
        `    Host             ${route.hostname}`,
        `    Port             ${port}`,
        `    URI              ${route.pathname}`,
        ...(https ? ['    tls              On'] : []),
        '    Format           json',
        '    Json_date_key    time',
        '    Json_date_format iso8601',
        `    Header           Authorization Bearer ${key}`,
      ].join('\n'),
    },
    {
      id: 'sentry',
      label: 'Sentry SDK',
      note: 'JavaScript (@sentry/node). Other Sentry SDKs take the same DSN.',
      code: [
        "import * as Sentry from '@sentry/node'",
        '',
        'Sentry.init({',
        `  dsn: '${sentryDsn(target)}',`,
        '  enableLogs: true,',
        '})',
        '',
        "Sentry.logger.info('Hello from Sentry', { service: 'api' })",
      ].join('\n'),
    },
    {
      id: 'otel-collector',
      label: 'OpenTelemetry Collector',
      note: 'A config file for an OpenTelemetry Collector. It sends Logs and metrics.',
      code: [
        'receivers:',
        '  otlp:',
        '    protocols:',
        '      grpc: {}',
        '      http: {}',
        '',
        'exporters:',
        '  otlp_http:',
        `    endpoint: ${otlp}`,
        '    headers:',
        `      Authorization: "Bearer ${key}"`,
        '',
        'service:',
        '  pipelines:',
        '    logs:',
        '      receivers: [otlp]',
        '      exporters: [otlp_http]',
        '    metrics:',
        '      receivers: [otlp]',
        '      exporters: [otlp_http]',
      ].join('\n'),
    },
    {
      id: 'otel-sdk',
      label: 'OpenTelemetry SDK',
      note: 'Environment variables for an OpenTelemetry SDK, for Logs and metrics. EventStore takes OTLP over HTTP, not gRPC.',
      code: [
        `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=${otlp}/v1/logs`,
        `OTEL_EXPORTER_OTLP_LOGS_HEADERS=Authorization=Bearer%20${key}`,
        'OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=http/protobuf',
        `OTEL_EXPORTER_OTLP_METRICS_ENDPOINT=${otlp}/v1/metrics`,
        `OTEL_EXPORTER_OTLP_METRICS_HEADERS=Authorization=Bearer%20${key}`,
        'OTEL_EXPORTER_OTLP_METRICS_PROTOCOL=http/protobuf',
        'OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE=delta',
      ].join('\n'),
    },
  ]
}

const sleepFor = (ms: number) => new Promise<void>(resolve => setTimeout(resolve, ms))

export async function waitFor(
  check: () => Promise<boolean>,
  { tries = 20, delayMs = 500, sleep = sleepFor }: { tries?: number; delayMs?: number; sleep?: (ms: number) => Promise<void> } = {},
): Promise<boolean> {
  for (let i = 0; i < tries; i++) {
    if (i > 0) await sleep(delayMs)
    if (await check()) return true
  }
  return false
}
