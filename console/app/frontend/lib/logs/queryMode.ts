import type { QueryProblem, QueryStage, Validation } from './api'
import { builderOf, filterText, queryOf, type Builder, type Chip } from './builder'

export type ToBuilder =
  | { kind: 'switch'; builder: Builder }
  | { kind: 'ask'; stages: string[]; problems: QueryProblem[] }

export function toBuilder(query: string, validation: Validation): ToBuilder {
  if (validation.chips) return { kind: 'switch', builder: builderOf(validation.chips) }
  return {
    kind: 'ask',
    stages: validation.stages.filter(s => !s.builder).map(s => textOf(query, s)),
    problems: validation.errors,
  }
}

export function pivotQuery(query: string, stages: QueryStage[], chip: Chip): string {
  const where = filterText(chip)
  const filters = stages.filter(s => s.filter)
  if (filters.length > 0) {
    const at = offsetOf(query, filters[filters.length - 1].end_line, filters[filters.length - 1].end_column)
    return `${query.slice(0, at)}\n| ${where}${query.slice(at)}`
  }
  if (stages.length > 0) {
    const at = offsetOf(query, stages[0].line, stages[0].column)
    return `${query.slice(0, at)}${where}\n| ${query.slice(at)}`
  }
  return query.trim() === '' ? where : `${query.trimEnd()}\n| ${where}`
}

export function editAsBuilder(validation: Validation, projectSlug: string, edit: (builder: Builder) => Builder): string | null {
  if (validation.errors.length > 0 || !validation.chips) return null
  return queryOf(edit(builderOf(validation.chips)), projectSlug)
}

function textOf(query: string, stage: QueryStage): string {
  return query.slice(offsetOf(query, stage.line, stage.column), offsetOf(query, stage.end_line, stage.end_column))
}

function offsetOf(text: string, line: number, column: number): number {
  let l = 1
  let c = 1
  let at = 0
  for (const char of text) {
    if (l === line && c === column) return at
    if (char === '\n') {
      l++
      c = 1
    } else {
      c++
    }
    at += char.length
  }
  return at
}
