export interface ClipboardWays {
  /** navigator.clipboard.writeText, which browsers give only to secure pages (HTTPS or localhost). */
  writeText?: (text: string) => Promise<void>
  execCopy: (text: string) => boolean
}

export async function copyToClipboard(text: string, ways: ClipboardWays = browserClipboard()): Promise<boolean> {
  if (ways.writeText) {
    try {
      await ways.writeText(text)
      return true
    } catch {
    }
  }
  try {
    return ways.execCopy(text)
  } catch {
    return false
  }
}

export function browserClipboard(): ClipboardWays {
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard
  return {
    writeText: clipboard ? (text) => clipboard.writeText(text) : undefined,
    execCopy: (text) => {
      const textarea = document.createElement('textarea')
      textarea.value = text
      textarea.setAttribute('readonly', '')
      textarea.style.position = 'fixed'
      textarea.style.opacity = '0'
      document.body.appendChild(textarea)
      try {
        textarea.select()
        return document.execCommand('copy')
      } finally {
        textarea.remove()
      }
    },
  }
}
