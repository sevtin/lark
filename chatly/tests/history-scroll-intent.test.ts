import { expect, it } from 'vitest'
import { HistoryScrollDirection, HistoryScrollIntent } from '../src/models/history-scroll-intent'

it('associates scrolling with recent input and expires after an idle period', () => {
  let now = 0
  const intent = new HistoryScrollIntent(() => now)
  expect(intent.observeScroll(false)).toBe(false)
  intent.begin()
  expect(intent.active).toBe(true)
  now = 300
  expect(intent.observeScroll(false)).toBe(false)
})

it('keeps a continuous momentum stream alive and consumes it when reaching the tail', () => {
  let now = 0
  const intent = new HistoryScrollIntent(() => now)
  intent.begin()
  for (const time of [100, 350, 600]) {
    now = time
    expect(intent.observeScroll(false)).toBe(true)
  }
  expect(intent.observeScroll(true)).toBe(true)
  expect(intent.active).toBe(false)
  expect(intent.observeScroll(false)).toBe(false)
})

it('keeps a held drag active and does not reopen it after release at the bottom', () => {
  let now = 0
  const intent = new HistoryScrollIntent(() => now)
  intent.beginDrag()
  now = 10000
  expect(intent.observeScroll(true)).toBe(true)
  intent.endDrag()
  expect(intent.active).toBe(false)
})

it('invalidates earlier positioning revisions when explicit navigation consumes input', () => {
  const intent = new HistoryScrollIntent(() => 100)
  intent.beginDrag()
  const revision = intent.revision
  intent.consume()
  expect(intent.revision).toBeGreaterThan(revision)
  expect(intent.active).toBe(false)
  intent.endDrag()
  expect(intent.active).toBe(false)
})

it.each([HistoryScrollDirection.Older, HistoryScrollDirection.Newer])(
  'does not associate later layout scrolling with input blocked at boundary %s',
  (direction) => {
    const intent = new HistoryScrollIntent(() => 100)
    intent.begin()
    expect(
      intent.beginMovement(direction, {
        top: direction === HistoryScrollDirection.Older ? 0 : 600,
        maximum: 600,
      }),
    ).toBe(false)
    expect(intent.active).toBe(false)
    expect(intent.observeScroll(false)).toBe(false)
    expect(intent.beginMovement(direction, { top: 300, maximum: 600 })).toBe(true)
    expect(intent.observeScroll(false)).toBe(true)
  },
)
