import { describe, expect, it } from 'vitest'
import { BOARD_REFRESH_MS, nextBoardWait } from './runBoard'

const CAP_MS = 60_000

describe('the wait before the next poll of the board', () => {
  it('is 5000 ms with no failed read', () => {
    expect(nextBoardWait(0)).toBe(BOARD_REFRESH_MS)
    expect(nextBoardWait(0)).toBe(5000)
  })

  it('is longer than 5000 ms after one failed read', () => {
    expect(nextBoardWait(1)).toBeGreaterThan(5000)
  })

  it('grows with the failed reads in a row', () => {
    expect(nextBoardWait(2)).toBeGreaterThan(nextBoardWait(1))
    const waits = Array.from({ length: 30 }, (_, failures) => nextBoardWait(failures))
    for (let i = 1; i < waits.length; i++) expect(waits[i]).toBeGreaterThanOrEqual(waits[i - 1])
  })

  it('stops at a cap of at most 60000 ms', () => {
    for (let failures = 0; failures <= 1000; failures++) expect(nextBoardWait(failures)).toBeLessThanOrEqual(CAP_MS)
    const cap = nextBoardWait(1000)
    expect(cap).toBeGreaterThan(nextBoardWait(1))
    expect(nextBoardWait(100)).toBe(cap)
    expect(nextBoardWait(30)).toBe(cap)
  })

  it('is 5000 ms again after a success, which resets the count of failures to 0', () => {
    const failures = 7
    expect(nextBoardWait(failures)).toBeGreaterThan(5000)
    expect(nextBoardWait(0)).toBe(5000)
  })
})
