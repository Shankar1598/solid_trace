import { QueryEditor } from '@/components/QueryEditor'
import { Button } from '@/components/ui/button'
import type { QueryProblem } from '@/lib/logs/api'
import type { CompletionSources } from '@/lib/logs/completions'

export interface LeavingQuery {
  stages: string[]
  problems: QueryProblem[]
}

interface QueryBoxProps {
  projectSlug: string
  text: string
  onChange: (text: string) => void
  onRun: () => void
  problems: QueryProblem[]
  completions: CompletionSources
  leaving: LeavingQuery | null
  onDiscard: () => void
  onStay: () => void
}

export function QueryBox({ projectSlug, text, onChange, onRun, problems, completions, leaving, onDiscard, onStay }: QueryBoxProps) {
  return (
    <div className="border-b bg-muted/30 px-3 py-2">
      <QueryEditor
        value={text}
        onChange={onChange}
        onRun={onRun}
        language="query"
        label="Query"
        placeholder={`['${projectSlug}']\n| where level == "error"\n| summarize count() by service`}
        problems={problems}
        completions={completions}
        maxLines={8}
        autoFocus
        focusShortcut="focus-query"
        describedBy={problems.length > 0 ? 'query-problems' : undefined}
      />
      {problems.length > 0 && (
        <div id="query-problems">
          {problems.map((p, i) => (
            <div key={i} className="mt-0.5 font-mono text-[11px] text-destructive">
              Line {p.line}, column {p.column}: {p.message}
            </div>
          ))}
        </div>
      )}
      {leaving && (
        <LeavingNotice stay="Stay in Query" onDiscard={onDiscard} onStay={onStay}>
          {leaving.stages.length > 0 ? (
            <>The Builder can't show {leaving.stages.map((s, i) => (
              <code key={i} className="mx-0.5 border bg-background px-1">{s}</code>
            ))}.</>
          ) : leaving.problems.length > 0 ? (
            <>The Builder can't show a Query with mistakes (line {leaving.problems[0].line}, column {leaving.problems[0].column}: {leaving.problems[0].message}).</>
          ) : (
            <>The Builder can't show this Query.</>
          )}
          {' '}Switching discards your Query and returns to the last Builder filters.
        </LeavingNotice>
      )}
    </div>
  )
}

export function LeavingNotice({ children, stay, onDiscard, onStay }: {
  children: React.ReactNode; stay: string; onDiscard: () => void; onStay: () => void
}) {
  return (
    <div className="mt-2 flex flex-wrap items-center gap-3 border border-warning/40 bg-warning/10 p-2 text-xs">
      <span className="min-w-64 flex-1">{children}</span>
      <Button variant="outline" size="sm" onClick={onDiscard}>Discard and switch</Button>
      <Button variant="outline" size="sm" onClick={onStay}>{stay}</Button>
    </div>
  )
}
