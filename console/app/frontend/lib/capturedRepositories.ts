export function normaliseEntry(entry: string): string {
  const trimmed = entry.trim()
  const slash = trimmed.indexOf('/')
  const normalised = slash < 0 ? trimmed.toLowerCase() : trimmed.slice(0, slash).toLowerCase() + trimmed.slice(slash)
  return normalised.endsWith('.git') ? normalised.slice(0, -'.git'.length) : normalised
}

export function parseEntries(text: string): string[] {
  return [...new Set(text.split('\n').map(normaliseEntry).filter(entry => entry !== ''))]
}

export function addedEntries(saved: string[], draft: string[]): string[] {
  return draft.filter(entry => !saved.includes(entry))
}
