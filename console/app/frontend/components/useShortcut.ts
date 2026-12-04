import { useEffect, useRef } from 'react'
import { bindShortcut, dispatchShortcut, placeOf, type ShortcutId } from '@/lib/shortcuts'

export function useShortcut(id: ShortcutId, handler: (() => void | boolean) | null) {
  const latest = useRef(handler)
  latest.current = handler
  const active = handler !== null
  useEffect(() => {
    if (!active) return
    return bindShortcut(id, () => latest.current?.() !== false)
  }, [id, active])
}

export function useShortcutListener() {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || e.isComposing) return
      if (dispatchShortcut(e, placeOf(e.target as Element | null))) e.preventDefault()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
}

export function onMac(): boolean {
  if (typeof navigator === 'undefined') return false
  const platform = (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData?.platform ?? navigator.platform
  return /mac|iphone|ipad/i.test(platform)
}
