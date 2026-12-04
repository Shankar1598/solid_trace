import { createContext, useContext, useMemo, useSyncExternalStore } from 'react'

export interface HoverTime {
  time: number
  source: string
}

interface HoverTimeStore {
  get: () => HoverTime | null
  set: (next: HoverTime | null) => void
  subscribe: (listener: () => void) => () => void
}

const HoverTimeContext = createContext<HoverTimeStore | null>(null)

export function HoverTimeProvider({ children }: { children: React.ReactNode }) {
  const store = useMemo<HoverTimeStore>(() => {
    let current: HoverTime | null = null
    const listeners = new Set<() => void>()
    return {
      get: () => current,
      set: next => {
        if (next?.time === current?.time && next?.source === current?.source) return
        current = next
        listeners.forEach(l => l())
      },
      subscribe: listener => {
        listeners.add(listener)
        return () => listeners.delete(listener)
      },
    }
  }, [])
  return <HoverTimeContext.Provider value={store}>{children}</HoverTimeContext.Provider>
}

const noSubscribe = () => () => {}

export function useHoverTime(source: string): [number | null, (time: number | null) => void] {
  const store = useContext(HoverTimeContext)
  const marked = useSyncExternalStore(store?.subscribe ?? noSubscribe, () => {
    const hover = store?.get()
    return hover && hover.source !== source ? hover.time : null
  })
  const set = useMemo(
    () => (time: number | null) => {
      if (!store) return
      if (time === null) {
        if (store.get()?.source === source) store.set(null)
      } else store.set({ time, source })
    },
    [store, source],
  )
  return [marked, set]
}
