export type AttributeValue = string | number | boolean | null | object

export interface Log {
  id: string
  time: string
  level?: string
  message: string
  service?: string
  environment?: string
  trace_id?: string
  span_id?: string
  attributes: Record<string, AttributeValue>
}

export interface LogPage {
  logs: Log[]
  next_cursor: string | null
  elapsed_ms?: number
}

export interface Stream {
  logs: Log[]
  nextCursor: string | null
  target: number
}

export const MAX_STREAM_LOGS = 10_000

export const PAGE_LOGS = 200

export function startStream(page: LogPage): Stream {
  return { logs: page.logs.slice(0, MAX_STREAM_LOGS), nextCursor: page.next_cursor, target: PAGE_LOGS }
}

export function addOlderPage(stream: Stream, page: LogPage): Stream {
  return {
    ...stream,
    logs: stream.logs.concat(page.logs).slice(0, MAX_STREAM_LOGS),
    nextCursor: page.next_cursor,
  }
}

export function wantOlder(stream: Stream): Stream {
  return { ...stream, target: Math.min(stream.logs.length + PAGE_LOGS, MAX_STREAM_LOGS) }
}

export function keepsFetching(stream: Stream): boolean {
  return stream.nextCursor !== null && stream.logs.length < Math.min(stream.target, MAX_STREAM_LOGS)
}

export async function fillStream(
  stream: Stream,
  fetchPage: (cursor: string) => Promise<LogPage>,
  show: (stream: Stream) => void,
): Promise<Stream> {
  while (keepsFetching(stream)) {
    stream = addOlderPage(stream, await fetchPage(stream.nextCursor!))
    show(stream)
  }
  return stream
}

export function streamEnd(stream: Stream): 'more' | 'end' | 'capped' {
  if (stream.nextCursor === null) return 'end'
  return stream.logs.length >= MAX_STREAM_LOGS ? 'capped' : 'more'
}

export function seekLog(stream: Stream, id: string): 'found' | 'older' | 'missing' {
  if (stream.logs.some(l => l.id === id)) return 'found'
  return streamEnd(stream) === 'more' ? 'older' : 'missing'
}
