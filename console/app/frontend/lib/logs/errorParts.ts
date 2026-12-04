import type { ProgramMark } from '@/lib/logTransform/program'

export type ErrorPart = { kind: 'prose' | 'pointer'; text: string }

const POSITION = /\bfailed at position (\d+)\b/

export function errorParts(message: string, sql?: string): ErrorPart[] {
  const prose: ErrorPart = { kind: 'prose', text: message }
  const position = POSITION.exec(message)
  if (!position || sql === undefined) return [prose]
  const at = charIndex(sql, Number(position[1]) - 1)
  if (at === null) return [prose]

  const lines = sql.slice(0, at).split('\n')
  const number = lines.length
  const before = lines[number - 1]
  const line = before + sql.slice(at).split('\n')[0]
  const label = `LINE ${number}: `
  const indent = ' '.repeat(label.length) + before.replace(/[^\t]/g, ' ')
  return [prose, { kind: 'pointer', text: `${label}${line}\n${indent}^` }]
}

export function sqlErrorMarks(message: string, sql: string): ProgramMark[] {
  const position = POSITION.exec(message)
  const at = position ? charIndex(sql, Number(position[1]) - 1) : null
  if (at === null || at >= sql.length) return []
  return [{ from: at, to: at + (sql.codePointAt(at)! > 0xffff ? 2 : 1), severity: 'error', message }]
}

function charIndex(text: string, offset: number): number | null {
  const encoder = new TextEncoder()
  let bytes = 0
  let index = 0
  for (const char of text) {
    if (bytes >= offset) break
    bytes += encoder.encode(char).length
    index += char.length
  }
  return bytes === offset ? index : null
}
