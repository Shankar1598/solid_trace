export const THEME_CHANGED = 'solidtrace:theme'

export function isDark(): boolean {
  return document.documentElement.classList.contains('dark')
}

export function setDark(dark: boolean) {
  document.documentElement.classList.toggle('dark', dark)
  try {
    localStorage.theme = dark ? 'dark' : 'light'
  } catch {
  }
  window.dispatchEvent(new Event(THEME_CHANGED))
}

export function toggleTheme() {
  setDark(!isDark())
}
