import { useRef } from 'react'
import { useBoardRefresh } from '@/lib/useBoardRefresh'
import type { EventStoreState } from '@/lib/performance'

// Reads the page's test_runs or test_run again as the Runs board reads its board, and keeps the
// last answer that EventStore gave.
export function useTestRunsRefresh<Answer extends { event_store: EventStoreState }>(
  only: 'test_runs' | 'test_run', answer: Answer, isActive: (answer: Answer) => boolean,
): Answer {
  const last = useRef(answer)
  if (answer.event_store.available || !last.current.event_store.available) last.current = answer
  useBoardRefresh({
    only: [only],
    active: isActive(last.current),
    result: props => ((props[only] as Answer).event_store.available ? 'succeeded' : 'failed'),
  })
  return last.current
}
