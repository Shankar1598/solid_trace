export const MAX_IN_FLIGHT = 4

export type Task<T> = (signal: AbortSignal) => Promise<T>

export interface FetchQueue {
  run<T>(key: string, task: Task<T>): Promise<T>
  cancel(key: string): void
  abortAll(): void
  counts(): { inFlight: number; queued: number }
}

interface Entry {
  key: string
  task: Task<unknown>
  controller: AbortController
  resolve: (value: unknown) => void
  reject: (error: unknown) => void
}

export function isAbort(error: unknown): boolean {
  return error instanceof Error && error.name === 'AbortError'
}

function abortError(): Error {
  const error = new Error('The run was aborted.')
  error.name = 'AbortError'
  return error
}

export function createFetchQueue(limit = MAX_IN_FLIGHT): FetchQueue {
  const waiting: Entry[] = []
  const inFlight = new Map<string, Entry>()

  const pump = () => {
    while (inFlight.size < limit && waiting.length > 0) start(waiting.shift()!)
  }

  const start = (entry: Entry) => {
    inFlight.set(entry.key, entry)
    let answer: Promise<unknown>
    try {
      answer = Promise.resolve(entry.task(entry.controller.signal))
    } catch (error) {
      answer = Promise.reject(error)
    }
    answer.then(
      value => settle(entry, () => entry.resolve(value)),
      error => settle(entry, () => entry.reject(error)),
    )
  }

  const settle = (entry: Entry, done: () => void) => {
    if (entry.controller.signal.aborted) return
    inFlight.delete(entry.key)
    done()
    pump()
  }

  const abort = (entry: Entry) => {
    entry.controller.abort()
    entry.reject(abortError())
    if (inFlight.get(entry.key) === entry) inFlight.delete(entry.key)
    else waiting.splice(waiting.indexOf(entry), 1)
  }

  const find = (key: string) => inFlight.get(key) ?? waiting.find(e => e.key === key)

  return {
    run<T>(key: string, task: Task<T>): Promise<T> {
      const older = find(key)
      if (older) abort(older)
      const answer = new Promise<T>((resolve, reject) => {
        waiting.push({ key, task, controller: new AbortController(), resolve: resolve as (value: unknown) => void, reject })
      })
      pump()
      return answer
    },
    cancel(key: string) {
      const entry = find(key)
      if (!entry) return
      abort(entry)
      queueMicrotask(pump)
    },
    abortAll() {
      for (const entry of [...inFlight.values(), ...waiting]) abort(entry)
    },
    counts: () => ({ inFlight: inFlight.size, queued: waiting.length }),
  }
}
