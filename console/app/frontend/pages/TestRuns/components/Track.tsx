import { cn } from '@/lib/utils'

// A red muscle car with two black stripes, seen from above. It drives to the right. The colours are
// the same in both themes and have no meaning.
export function Car({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 84 32" aria-hidden className={cn('h-4 w-[42px]', className)} data-car>
      <g className="fill-black">
        {/* The wing, the splitter and the wheels. */}
        <rect x="0" y="3" width="5" height="26" />
        <rect x="78" y="4" width="5" height="24" />
        <rect x="12" y="0.5" width="13" height="31" />
        <rect x="58" y="0.5" width="13" height="31" />
      </g>
      <g className="fill-red-700">
        <path d="M3 6Q4 2.5 10 2H28L34 3H52L58 2H70Q79 3 81 9Q82 16 81 23Q79 29 70 30H58L52 29H34L28 30H10Q4 29.5 3 26Z" />
        <path d="M50 3L52 0H54L54 3ZM50 29L52 32H54L54 29Z" />
      </g>
      <g className="fill-black">
        {/* The rear window, the side windows and the windscreen. */}
        <path d="M15 8L23 9.5V22.5L15 24Q13 16 15 8Z" />
        <path d="M22 5.5H48L43 8H26ZM22 26.5H48L43 24H26Z" />
        <path d="M45 9.5L54 6.5Q58 16 54 25.5L45 22.5Q46.5 16 45 9.5Z" />
        {/* The stripes, with a thin line of the body between them. */}
        <rect x="3" y="11" width="78.5" height="4" />
        <rect x="3" y="17" width="78.5" height="4" />
      </g>
      <path className="fill-red-500" d="M3 15.2H81.5V16.8H3ZM3 6.5H5.5V10H3ZM3 22H5.5V25.5H3Z" />
      <path className="fill-white" d="M75 5L79.5 7.5L80.5 10L76 8ZM75 27L79.5 24.5L80.5 22L76 24Z" />
    </svg>
  )
}

export function FinishLine({ className }: { className?: string }) {
  return (
    <span
      aria-hidden
      className={cn('absolute w-1.5 bg-[repeating-conic-gradient(var(--foreground)_0_25%,var(--background)_0_50%)] bg-[length:6px_6px]', className)}
    />
  )
}

// The road of one track, with the car at the share of the cases that are done. A finished run's
// car is beyond the finish line. A track that ends where the tracks join has no line of its own.
export function Track({ percent, finished, tone, car = true, line = true }: {
  percent: number
  finished?: boolean
  tone: 'ok' | 'warn' | 'run'
  car?: boolean
  line?: boolean
}) {
  return (
    <div className="relative h-[22px] border-y bg-muted">
      {/* The car needs room after the end of its road, and more when the finish line is there. */}
      <div className={cn('absolute inset-y-0 left-0', line ? 'right-[92px]' : car ? 'right-[42px]' : 'right-0')}>
        <span
          className={cn('absolute left-0 top-[9px] h-0.5', tone === 'ok' ? 'bg-success' : tone === 'warn' ? 'bg-warning' : 'bg-muted-foreground')}
          style={{ width: `${percent}%` }}
        />
        {car && (
          <span
            className="absolute top-0.5 transition-[left] duration-700 motion-reduce:transition-none"
            style={{ left: finished ? 'calc(100% + 50px)' : `${percent}%` }}
            data-finished={finished || undefined}
          >
            <Car />
          </span>
        )}
      </div>
      {line && <FinishLine className="inset-y-0 right-11" />}
    </div>
  )
}
