import { describe, expect, it } from 'vitest'
import { artifactDeletedText, chapterAt, chapterSpans, videoClock, artifactOfLink, artifactKind, artifactTitle, artifactBytesPath, artifactPath, isPlainClick, readSpeed, saveSpeed, type Artifact } from './artifacts'
import type { StorageLike } from './recentQueries'

function memoryStorage(): StorageLike {
  const items = new Map<string, string>()
  return {
    getItem: k => items.get(k) ?? null,
    setItem: (k, v) => { items.set(k, v) },
    removeItem: k => { items.delete(k) },
  }
}

const blocked: StorageLike = {
  getItem: () => { throw new Error('blocked') },
  setItem: () => { throw new Error('blocked') },
  removeItem: () => { throw new Error('blocked') },
}

const file = (content_type: string, caption: string | null = null): Artifact => ({
  id: 'f1', caption, content_type, byte_size: 10, agent_session_id: 's1', uploaded_by: 'Ada', created_at: '2026-11-26T10:00:00Z', changed_at: null, deleted_at: null, deleted_by: null, chapters: null,
})

describe('the video speed', () => {
  it('is 1x before the viewer picks one', () => {
    expect(readSpeed(memoryStorage())).toBe('1')
  })

  it('is the viewer\'s last pick', () => {
    const storage = memoryStorage()
    saveSpeed(storage, '0.5')
    expect(readSpeed(storage)).toBe('0.5')
    saveSpeed(storage, '2')
    expect(readSpeed(storage)).toBe('2')
  })

  it('is the speed that a viewer kept', () => {
    const storage = memoryStorage()
    storage.setItem('solidtrace.artifactVideo.speed', '2')
    expect(readSpeed(storage)).toBe('2')
  })

  it('is 1x for a kept value that is not one of the speeds', () => {
    const storage = memoryStorage()
    storage.setItem('solidtrace.artifactVideo.speed', '16')
    expect(readSpeed(storage)).toBe('1')
  })

  it('works with no storage, or a storage that refuses', () => {
    expect(readSpeed(null)).toBe('1')
    expect(readSpeed(blocked)).toBe('1')
    expect(() => saveSpeed(blocked, '2')).not.toThrow()
    expect(() => saveSpeed(null, '2')).not.toThrow()
  })
})

describe('an Artifact', () => {
  it('has its page and its bytes under the Organization', () => {
    expect(artifactPath('acme', 'f1')).toBe('/acme/artifacts/f1')
    expect(artifactBytesPath('acme', 'f1', null)).toBe('/acme/artifacts/f1/file')
  })

  it('has bytes at a new URL after each change, as browsers keep the bytes of the old URL', () => {
    expect(artifactBytesPath('acme', 'f1', '2026-12-11T09:00:00.000Z')).toBe('/acme/artifacts/f1/file?v=2026-12-11T09%3A00%3A00.000Z')
    expect(artifactBytesPath('acme', 'f1', '2026-12-11T09:00:01.000Z')).not.toBe(artifactBytesPath('acme', 'f1', '2026-12-11T09:00:00.000Z'))
  })

  it('is named by its kind and its caption, as the PR body names it', () => {
    expect(artifactTitle(file('image/png', 'Cart page'))).toBe('Screenshot: Cart page')
    expect(artifactTitle(file('video/webm', 'Checkout'))).toBe('Video: Checkout')
    expect(artifactTitle(file('image/png'))).toBe('Screenshot')
    expect(artifactTitle(file('video/webm'))).toBe('Video')
    expect(artifactTitle(file('text/markdown', 'Flow report'))).toBe('Text: Flow report')
    expect(artifactTitle(file('text/markdown; charset=utf-8'))).toBe('Text')
    expect(artifactTitle(file('text/html', 'Flow report'))).toBe('Page: Flow report')
    expect(artifactTitle(file('text/html'))).toBe('Page')
  })

  it('shows as a video for each video type, as a page for HTML, as text for each other text type, and else as an image', () => {
    for (const type of ['video/webm', 'video/mp4']) expect(artifactKind(file(type))).toEqual({ kind: 'video' })
    expect(artifactKind(file('text/html'))).toEqual({ kind: 'html' })
    for (const type of ['text/markdown', 'text/markdown; charset=utf-8', 'text/plain']) expect(artifactKind(file(type))).toEqual({ kind: 'text' })
    for (const type of ['image/png', 'image/svg+xml', 'application/json']) expect(artifactKind(file(type))).toEqual({ kind: 'image' })
  })

  it('shows as the notice of its delete once Artifact Retention deleted it, whatever its type', () => {
    for (const type of ['image/png', 'video/webm', 'text/html', 'text/markdown']) {
      expect(artifactKind({ ...file(type), deleted_at: '2026-11-26T12:00:00Z' })).toEqual({ kind: 'deleted', deletedAt: '2026-11-26T12:00:00Z' })
    }
  })

  it('keeps the name of what it was once it is deleted', () => {
    expect(artifactTitle({ ...file('video/webm', 'Checkout'), deleted_at: '2026-11-26T12:00:00Z' })).toBe('Video: Checkout')
    expect(artifactTitle({ ...file('text/html', 'Flow report'), deleted_at: '2026-11-26T12:00:00Z' })).toBe('Page: Flow report')
  })
})

describe('the sentence of a deleted file', () => {
  it('gives the date and the whole days from the upload to the delete', () => {
    expect(artifactDeletedText('2026-08-28T10:00:00Z', '2026-11-26T12:00:00Z', null))
      .toBe('This Artifact was deleted on Nov 26, 2026 by Artifact Retention, 90 days after its upload.')
  })

  it('says 1 day for one day', () => {
    expect(artifactDeletedText('2026-11-25T10:00:00Z', '2026-11-26T12:00:00Z', null))
      .toBe('This Artifact was deleted on Nov 26, 2026 by Artifact Retention, 1 day after its upload.')
  })

  it('names the person who deleted it, with no days', () => {
    expect(artifactDeletedText('2026-11-25T10:00:00Z', '2026-12-11T09:00:00Z', 'Ada'))
      .toBe('This Artifact was deleted on Dec 11, 2026 by Ada.')
  })

  it('gives the UTC day of the delete in each time zone', () => {
    expect(artifactDeletedText('2026-11-20T23:00:00Z', '2026-11-26T23:30:00Z', null)).toContain('deleted on Nov 26, 2026 ')
    expect(artifactDeletedText('2026-11-20T00:00:00Z', '2026-11-26T00:10:00Z', null)).toContain('deleted on Nov 26, 2026 ')
  })
})

describe('a click on an Artifact', () => {
  const click = { button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false, defaultPrevented: false }

  it('opens the popup when it is a plain click', () => {
    expect(isPlainClick(click)).toBe(true)
  })

  it('opens the page in the browser\'s way with Cmd, Ctrl, Shift, Alt or another button', () => {
    for (const other of [{ metaKey: true }, { ctrlKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }, { defaultPrevented: true }]) {
      expect(isPlainClick({ ...click, ...other })).toBe(false)
    }
  })
})

describe('the Artifact of a link', () => {
  const id = '7c1d2e3f-4a5b-4c6d-8e9f-0a1b2c3d4e5f'

  it('is the file of a link to its page, as solidtrace artifact add prints it, on any host', () => {
    expect(artifactOfLink(`https://console.example.com/acme/artifacts/${id}`, 'acme', [id])).toBe(id)
    expect(artifactOfLink(`/acme/artifacts/${id}/`, 'acme', [id])).toBe(id)
  })

  it('is the file of an old link to its Evidence page, as the PR bodies before the rename have it', () => {
    expect(artifactOfLink(`https://console.example.com/acme/evidence/${id}`, 'acme', [id])).toBe(id)
    expect(artifactOfLink(`/acme/evidence/${id}/`, 'acme', [id])).toBe(id)
    expect(artifactOfLink(`https://console.example.com/acme/evidence/${id}/file`, 'acme', [id])).toBeNull()
  })

  it('is none for a file that is not in the list, of another Organization, or another page of the file', () => {
    expect(artifactOfLink('https://console.example.com/acme/artifacts/00000000-0000-4000-8000-000000000000', 'acme', [id])).toBeNull()
    expect(artifactOfLink(`https://console.example.com/other/artifacts/${id}`, 'acme', [id])).toBeNull()
    expect(artifactOfLink(`https://console.example.com/acme/artifacts/${id}/file`, 'acme', [id])).toBeNull()
  })

  it('is none for a link that is not a web address, or no link', () => {
    expect(artifactOfLink(`javascript:alert(1)//acme/artifacts/${id}`, 'acme', [id])).toBeNull()
    expect(artifactOfLink(undefined, 'acme', [id])).toBeNull()
  })

  it('is none for a path that only ends in the Organization, artifacts and the id', () => {
    expect(artifactOfLink(`https://evil.example/x/acme/artifacts/${id}`, 'acme', [id])).toBeNull()
    expect(artifactOfLink(`https://console.example.com/acme/artifacts/${id}/x`, 'acme', [id])).toBeNull()
  })

  it('is none for a link with no scheme to another host, or a relative link', () => {
    expect(artifactOfLink(`//evil.example/acme/artifacts/${id}`, 'acme', [id])).toBeNull()
    expect(artifactOfLink(`/\\evil.example/acme/artifacts/${id}`, 'acme', [id])).toBeNull()
    expect(artifactOfLink(`acme/artifacts/${id}`, 'acme', [id])).toBeNull()
    expect(artifactOfLink(`../acme/artifacts/${id}`, 'acme', [id])).toBeNull()
  })

  it('is the file for a link to it on another host, as a Console can have more than one address', () => {
    expect(artifactOfLink(`http://10.0.0.5:3000/acme/artifacts/${id}`, 'acme', [id])).toBe(id)
  })
})

describe('the chapters of a video', () => {
  const chapters = [{ start_ms: 0, title: 'Intro' }, { start_ms: 25_000, title: 'Columns' }, { start_ms: 75_000, title: 'Downloads' }]

  it('each run to the next chapter, and the last to the end of the video', () => {
    expect(chapterSpans(chapters, 100_000).map(c => [c.from, c.width])).toEqual([[0, 0.25], [0.25, 0.5], [0.75, 0.25]])
  })

  it('past the end of the video have no width', () => {
    expect(chapterSpans([...chapters, { start_ms: 200_000, title: 'Late' }], 100_000).at(-1)).toMatchObject({ from: 1, width: 0 })
  })

  it('give the chapter that plays at a time', () => {
    expect([chapterAt(chapters, 0), chapterAt(chapters, 24_999), chapterAt(chapters, 25_000), chapterAt(chapters, 500_000)]).toEqual([0, 0, 1, 2])
    expect(chapterAt([{ start_ms: 5_000, title: 'Late start' }], 1_000)).toBe(-1)
  })

  it('show their start as m:ss, or h:mm:ss from one hour', () => {
    expect([videoClock(0), videoClock(53_666), videoClock(207_916), videoClock(3_723_000)]).toEqual(['0:00', '0:53', '3:27', '1:02:03'])
  })
})
