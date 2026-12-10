import { withSource } from '../dashboards/dashboard'
import { searchOf } from '../logs/explorerState'

export interface ProgramProblem {
  message: string
  code: number
  start: number
  end: number
  text: string
}

export interface ProgramCheck {
  errors: ProgramProblem[]
  warnings: ProgramProblem[]
}

export interface ProgramMark {
  from: number
  to: number
  severity: 'error' | 'warning'
  message: string
}

export function marksOf(program: string, check: ProgramCheck): ProgramMark[] {
  const mark = (severity: ProgramMark['severity']) => (p: ProgramProblem): ProgramMark => {
    const from = offsetOf(program, p.start)
    let to = Math.max(from, offsetOf(program, p.end))
    if (to === from && from < program.length) to = from + charLength(program, from)
    return { from, to, severity, message: p.message }
  }
  return [...check.errors.map(mark('error')), ...check.warnings.map(mark('warning'))]
}

function offsetOf(text: string, bytes: number): number {
  let offset = 0
  let counted = 0
  while (offset < text.length && counted < bytes) {
    const code = text.codePointAt(offset)!
    counted += code < 0x80 ? 1 : code < 0x800 ? 2 : code < 0x10000 ? 3 : 4
    offset += charLength(text, offset)
  }
  return offset
}

function charLength(text: string, offset: number): number {
  return text.codePointAt(offset)! > 0xffff ? 2 : 1
}

export function failuresHref(orgSlug: string, projectSlug: string): string {
  const query = withSource(`['']\n| where isnotnull(solidtrace.transform_error)`, projectSlug)
  const search = searchOf({ range: { kind: 'relative', span: '24h' }, mode: 'builder', query, sql: '', viz: 'auto' })
  return `/${orgSlug}/projects/${projectSlug}/logs${search}`
}
