import { isComplete, partNowText, partStateText, progress, progressText, suitesText, type TestRun, type TestRunPart } from '@/lib/testRuns'
import { cn } from '@/lib/utils'
import { Car, FinishLine, Track } from './Track'

// The height of one part's track, and where its road's middle is in it.
const LANE = 104
const ROAD = 35

function toneOf(part: TestRunPart): 'ok' | 'warn' | 'run' {
  if (part.problems.length > 0) return 'warn'
  return part.state === 'ended' ? 'ok' : 'run'
}

// One track for each part. The tracks join into one, and the run is done only when all parts are done.
export function PartTracks({ run }: { run: TestRun }) {
  const complete = isComplete(run.state)
  return (
    <div className="grid grid-cols-[minmax(0,1fr)_clamp(130px,24%,240px)] tabular-nums">
      <ul aria-label="Parts">
        {run.parts.map(part => (
          <li key={part.batch} style={{ height: LANE }} data-part={part.batch}>
            <div className="flex h-6 gap-3 overflow-hidden whitespace-nowrap text-sm">
              <span className="font-medium">Part <span className="font-mono">{part.batch}</span></span>
              <span className="hidden text-muted-foreground md:inline">{suitesText(part.suites.length)}</span>
              <span className="hidden text-muted-foreground sm:inline">{progressText(part.done, part.planned)}</span>
              {part.failed > 0 && <span className="text-destructive">{part.failed} failed</span>}
              <span className={cn('ml-auto pr-3', part.problems.length > 0 ? 'text-warning' : part.state === 'ended' && 'text-success')}>
                {partStateText(part)}
              </span>
            </div>
            <Track percent={progress(part.done, part.planned)} tone={toneOf(part)} car={!complete && part.state !== 'not_seen'} line={false} />
            <Blocks part={part} />
            <p className="line-clamp-2 pr-3 pt-1 text-xs break-words text-muted-foreground" title={partNowText(part, !run.active)}>
              {partNowText(part, !run.active)}
            </p>
          </li>
        ))}
      </ul>
      <Join run={run} complete={complete} />
    </div>
  )
}

const BLOCKS = { done: 'bg-success', working: 'bg-foreground', failed: 'bg-destructive', waits: 'bg-muted-foreground/30' }

// One block for each suite, as wide as its cases, and one for the cases that have no result yet.
function Blocks({ part }: { part: TestRunPart }) {
  const waits = (part.planned ?? 0) - part.done
  return (
    <div className="mt-1.5 mr-3 flex h-[5px] gap-0.5" aria-hidden>
      {part.suites.map(suite => (
        <i key={suite.spec} title={suite.spec} style={{ flexGrow: suite.done }}
          className={cn('basis-0', suite.failed > 0 ? BLOCKS.failed : suite.working ? BLOCKS.working : BLOCKS.done)} />
      ))}
      {waits > 0 && <i style={{ flexGrow: waits }} className={cn('basis-0', BLOCKS.waits)} />}
    </div>
  )
}

export function BlocksKey() {
  return (
    <p className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
      Each block below a track is one suite:
      {([['done', 'done'], ['working', 'runs now'], ['failed', 'has a failed case'], ['waits', 'no result yet']] as const).map(([block, text]) => (
        <span key={block} className="inline-flex items-center gap-1.5"><i className={cn('h-[5px] w-3', BLOCKS[block])} aria-hidden />{text}</span>
      ))}
    </p>
  )
}

function Join({ run, complete }: { run: TestRun; complete: boolean }) {
  const count = run.parts.length
  const height = count * LANE
  const y = (index: number) => index * LANE + ROAD
  const middle = (y(0) + y(count - 1)) / 2
  const label = complete ? 'All parts done' : run.active ? 'Running' : 'Not done'
  const way = (index: number) => `M0 ${y(index)}C30 ${y(index)} 20 ${middle} 50 ${middle}`
  return (
    <div className="relative" style={{ height }} role="img" aria-label={`${label}: ${run.parts_ended} of ${count} parts ended`}>
      <svg className="absolute inset-0 h-full w-full" viewBox={`0 0 100 ${height}`} preserveAspectRatio="none" fill="none">
        {['stroke-border [stroke-width:22px]', 'stroke-muted [stroke-width:20px]'].map(road => (
          <g key={road} className={road}>
            {run.parts.map((part, index) => <path key={part.batch} d={way(index)} vectorEffect="non-scaling-stroke" />)}
            <path d={`M49 ${middle}H100`} vectorEffect="non-scaling-stroke" />
          </g>
        ))}
        <g className="[stroke-width:2px]">
          {run.parts.map((part, index) => {
            const done = toneOf(part) === 'ok'
            return (
              <path key={part.batch} d={way(index)} vectorEffect="non-scaling-stroke" strokeDasharray={done ? undefined : '4 6'}
                className={done ? 'stroke-success' : toneOf(part) === 'warn' ? 'stroke-warning' : 'stroke-muted-foreground'} />
            )
          })}
          <path d={`M50 ${middle}H100`} vectorEffect="non-scaling-stroke" strokeDasharray={complete ? undefined : '4 6'}
            className={complete ? 'stroke-success' : 'stroke-muted-foreground'} />
        </g>
      </svg>
      <span className="absolute right-12" style={{ top: middle - 10 }}>
        <FinishLine className="relative block h-5" />
      </span>
      {complete && (
        <span className="absolute right-0.5" style={{ top: middle - 8 }} data-finished>
          <Car />
        </span>
      )}
      <div className="absolute right-0 text-right" style={{ top: middle + 18 }}>
        <p className={cn('text-sm font-semibold', complete && 'text-success')}>{label}</p>
        <p className="text-xs text-muted-foreground">{run.parts_ended} of {count} parts</p>
      </div>
    </div>
  )
}
