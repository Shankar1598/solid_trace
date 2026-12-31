import { useState } from 'react'
import { Segmented } from '@/components/ui/segmented'
import { casesText, type TestRun } from '@/lib/testRuns'

export function Suites({ run }: { run: TestRun }) {
  const [chosen, setChosen] = useState(() => (run.parts.find(part => part.failed > 0) ?? run.parts[0]).batch)
  const part = run.parts.find(p => p.batch === chosen) ?? run.parts[0]
  return (
    <section className="border p-4" aria-labelledby="suites">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="suites" className="text-sm font-semibold">Suites</h2>
        <Segmented label="Part" value={part.batch} onChange={setChosen} className="max-w-full overflow-x-auto"
          options={run.parts.map(({ batch }) => ({ value: batch, label: `Part ${batch}` }))} />
      </div>
      {part.suites.length === 0 ? <p className="mt-3 text-sm text-muted-foreground">No case of this part has a result.</p> : (
        <ul className="mt-3 gap-x-10 md:columns-2">
          {part.suites.map(suite => (
            <li key={suite.spec} className="flex break-inside-avoid justify-between gap-3 border-b py-1.5 text-xs" data-suite={suite.spec}>
              <span className="min-w-0 font-mono break-all">{suite.spec}</span>
              <span className="shrink-0 font-mono text-muted-foreground tabular-nums">
                {suite.working && 'runs now, '}{casesText(suite.done)}
                {suite.failed > 0 && <span className="text-destructive">, {suite.failed} failed</span>}
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
