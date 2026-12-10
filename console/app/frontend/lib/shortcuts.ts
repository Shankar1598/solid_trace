export type ShortcutId = 'palette' | 'run' | 'focus-query' | 'close' | 'older' | 'newer' | 'help'

export interface Shortcut {
  id: ShortcutId
  keys: string[]
  does: string
  whileTyping: boolean
}

export const SHORTCUTS: Shortcut[] = [
  { id: 'palette', keys: ['Mod', 'k'], does: 'Open the command palette', whileTyping: true },
  { id: 'run', keys: ['Mod', 'Enter'], does: 'Run the Query', whileTyping: true },
  { id: 'focus-query', keys: ['/'], does: 'Focus the Query; in the Builder, add a filter', whileTyping: false },
  { id: 'close', keys: ['Escape'], does: 'Close the top panel', whileTyping: true },
  { id: 'older', keys: ['j'], does: 'Next Log in the inspector (older)', whileTyping: false },
  { id: 'newer', keys: ['k'], does: 'Previous Log in the inspector (newer)', whileTyping: false },
  { id: 'help', keys: ['?'], does: 'Show these shortcuts', whileTyping: false },
]

export interface KeyPress {
  key: string
  metaKey: boolean
  ctrlKey: boolean
  altKey: boolean
}

export type Place = 'page' | 'input' | 'popup'

export function shortcutOf(press: KeyPress, place: Place): ShortcutId | null {
  const found = SHORTCUTS.find(s => matches(s.keys, press))
  if (!found) return null
  if (place === 'popup') return found.id === 'palette' ? found.id : null
  return place === 'page' || found.whileTyping ? found.id : null
}

function matches(keys: string[], press: KeyPress): boolean {
  const wantsMod = keys.includes('Mod')
  const key = keys[keys.length - 1]
  if (press.altKey || wantsMod !== (press.metaKey || press.ctrlKey)) return false
  return wantsMod ? press.key.toLowerCase() === key.toLowerCase() : press.key === key
}

const POPUP = '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]'
const INPUT = 'input, textarea, select, [contenteditable]:not([contenteditable="false"])'

export function placeOf(target: { closest: (selector: string) => unknown } | null): Place {
  if (!target || typeof target.closest !== 'function') return 'page'
  if (target.closest(POPUP)) return 'popup'
  return target.closest(INPUT) ? 'input' : 'page'
}

export function keyLabel(keys: string[], mac: boolean): string {
  const names = keys.map(key => {
    if (key === 'Mod') return mac ? '⌘' : 'Ctrl'
    if (key === 'Enter') return mac ? '↵' : 'Enter'
    if (key === 'Escape') return 'Esc'
    return key.length === 1 && keys.length > 1 ? key.toUpperCase() : key
  })
  return names.join(mac ? '' : '+')
}

type Handler = () => boolean
const bound: { id: ShortcutId; handler: Handler }[] = []

export function bindShortcut(id: ShortcutId, handler: Handler): () => void {
  const entry = { id, handler }
  bound.push(entry)
  return () => {
    const at = bound.indexOf(entry)
    if (at >= 0) bound.splice(at, 1)
  }
}

export function dispatchShortcut(press: KeyPress, place: Place): boolean {
  const id = shortcutOf(press, place)
  if (!id) return false
  for (let i = bound.length - 1; i >= 0; i--) {
    if (bound[i].id === id && bound[i].handler()) return true
  }
  return false
}
