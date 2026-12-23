import { useRef, useState } from 'react'
import { router } from '@inertiajs/react'
import { useEvery } from '@/components/AutoRefreshPicker'
import { BOARD_IDLE, boardRefreshed, canReadBoard, nextBoardWait, type BoardRefresh, type BoardRefreshEvent } from './runBoard'

// Reads the props `only` of the page again while `active`, by the refresh rules of lib/runBoard.ts.
export function useBoardRefresh({ only, active, result }: {
  only: string[]
  active: boolean
  result: (props: Record<string, unknown>) => 'succeeded' | 'failed'
}): BoardRefresh {
  const [state, setState] = useState(BOARD_IDLE)
  const current = useRef(BOARD_IDLE)
  const step = (event: BoardRefreshEvent) => {
    current.current = boardRefreshed(current.current, event)
    setState(current.current)
  }

  useEvery(nextBoardWait(state.failures), active, () => {
    if (!canReadBoard(current.current, active, document.hidden)) return
    step('read')
    router.reload({
      only,
      onSuccess: page => step(result(page.props)),
      onHttpException: () => { step('failed'); return false },
      onNetworkError: () => { step('failed'); return false },
      onFinish: () => step('finished'),
    })
  })
  return state
}
