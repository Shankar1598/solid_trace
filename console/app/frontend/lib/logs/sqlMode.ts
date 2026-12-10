import { draftIn, searchOf, type Explorer, type Mode } from './explorerState'

export const SQL_PLACEHOLDER = 'SELECT level, count(*) FROM logs GROUP BY level'

export function enterSql(explorer: Explorer, sql: string): { explorer: Explorer; replace: string } {
  const current = { ...explorer.current, mode: 'sql' as const, sql }
  return { explorer: { current, draft: { ...explorer.draft, mode: 'sql', sql } }, replace: searchOf(current) }
}

export type LeaveSql =
  | { kind: 'switch'; explorer: Explorer; replace: string }
  | { kind: 'ask'; mode: Mode }

export function leaveSql(explorer: Explorer, seed: string | null, mode: Mode): LeaveSql {
  const edited = [explorer.current.sql, explorer.draft.sql].some(sql => sql !== '' && sql !== seed)
  if (edited) return { kind: 'ask', mode }
  return { kind: 'switch', ...discardSql(explorer, mode) }
}

export function discardSql(explorer: Explorer, mode: Mode): { explorer: Explorer; replace: string } {
  const current = { ...explorer.current, mode, sql: '' }
  return { explorer: { current, draft: draftIn({ ...explorer.draft, sql: '' }, current) }, replace: searchOf(current) }
}
