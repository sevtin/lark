import { expect, it, vi } from 'vitest'
import { MessageHistoryWindow, type HistoryWindowQuery } from '../src/models/message-history'
import type { LocalHistoryPage } from '../src/models/message-store'
import type { Message } from '../src/models/chat'

const message = (seq: string) => ({ msg_seq: seq, conv_id: '90' }) as Message
const page = (items = [message('1'), message('2')]): LocalHistoryPage => ({
  items,
  range: { lower: '1', upper: '2' },
  confirmed: true,
  windowCovered: true,
  nextSeq: '1',
  hasMore: false,
  gap: false,
})
const query = (window: MessageHistoryWindow): HistoryWindowQuery => ({
  convID: '90',
  convType: 2,
  limit: 50,
  generation: window.generation,
  view: window.view,
})

it('invalidates old navigation while retaining the current follow mode on clear', () => {
  const window = new MessageHistoryWindow()
  window.setFollowing(false)
  const browsing = query(window)
  window.setFollowing(false)
  expect(window.isCurrent(browsing.generation, browsing.view)).toBe(true)
  window.openLatest()
  expect(window.isCurrent(browsing.generation, browsing.view)).toBe(false)
  const latest = query(window)
  window.openLatest()
  expect(window.isCurrent(latest.generation, latest.view)).toBe(false)
  window.serverCursor = 'old-scope'
  window.loading = window.more = window.gap = true
  window.clear()
  expect(window.following).toBe(true)
  expect(window.serverCursor).toBe('')
  expect(window.loading || window.more || window.gap).toBe(false)
  expect(window.range).toBeNull()
})

it.each([
  { confirmed: false, windowCovered: true },
  { confirmed: true, windowCovered: false },
])('retains the whole window when its snapshot lacks coverage: %o', async (proof) => {
  const window = new MessageHistoryWindow()
  window.records = [message('9')]
  window.range = { lower: '1', upper: '20' }
  window.cursor = '1'
  window.serverCursor = 'retained'
  const repository = {
    historyPage: vi.fn().mockResolvedValue({ ...page(), ...proof }),
    historyWindow: vi.fn().mockResolvedValue({ ...page(), ...proof }),
  }
  const sync = { reconcileWindow: vi.fn().mockResolvedValue(true) }
  expect(await window.load(repository, sync, query(window))).toBeUndefined()
  expect(window.records.map((row) => row.msg_seq)).toEqual(['9'])
  expect(window.serverCursor).toBe('retained')
  expect(repository.historyPage).toHaveBeenCalledWith('90', undefined, 50, window.range)
  expect(await window.refresh(repository, sync, query(window))).toBe(false)
  expect(window.records.map((row) => row.msg_seq)).toEqual(['9'])
  expect(repository.historyWindow).toHaveBeenCalledWith('90', window.range)
})

it('accepts a confirmed empty page and clears the obsolete pagination cursor', async () => {
  const window = new MessageHistoryWindow()
  window.records = [message('1')]
  window.serverCursor = 'obsolete'
  const empty = { ...page([]), range: null }
  const repository = { historyPage: vi.fn().mockResolvedValue(empty) }
  expect(await window.load(repository, null, query(window))).toEqual(empty)
  expect(window.records).toEqual([])
  expect(window.range).toBeNull()
  expect(window.serverCursor).toBe('')
})

it.each(['1', '2'])(
  'commits a remote continuation only when its boundary matches local nextSeq (%s)',
  async (nextSeq) => {
    const window = new MessageHistoryWindow()
    const repository = { historyPage: vi.fn().mockResolvedValue(page()) }
    await window.load(repository, null, {
      ...query(window),
      continuation: { nextSeq, cursor: 'remote-page' },
    })
    expect(window.records).toEqual(page().items)
    expect(window.range).toEqual(page().range)
    expect(window.cursor).toBe('1')
    expect(window.serverCursor).toBe(nextSeq === '1' ? 'remote-page' : '')
  },
)

it('does not read a superseded window after pending range confirmation finishes', async () => {
  const window = new MessageHistoryWindow()
  window.range = { lower: '1', upper: '2' }
  let confirm!: (value: boolean) => void
  const sync = {
    reconcileWindow: () =>
      new Promise<boolean>((resolve) => {
        confirm = resolve
      }),
  }
  const repository = { historyPage: vi.fn().mockResolvedValue(page()) }
  const loading = window.load(repository, sync, query(window))
  window.clear()
  confirm(true)
  expect(await loading).toBeUndefined()
  expect(repository.historyPage).not.toHaveBeenCalled()
})

it('does not publish a delayed local read after reopening latest', async () => {
  const window = new MessageHistoryWindow()
  let finish!: (value: LocalHistoryPage) => void
  const repository = {
    historyPage: () =>
      new Promise<LocalHistoryPage>((resolve) => {
        finish = resolve
      }),
  }
  const loading = window.load(repository, null, query(window))
  window.openLatest()
  finish(page())
  expect(await loading).toBeUndefined()
  expect(window.records).toEqual([])
})

it('can publish a separate latest fragment without reconfirming an older disconnected window', async () => {
  const window = new MessageHistoryWindow()
  window.range = { lower: '1', upper: '2' }
  const latest = { ...page([message('100')]), range: { lower: '90', upper: '100' } }
  const repository = { historyPage: vi.fn().mockResolvedValue(latest) }
  const sync = { reconcileWindow: vi.fn().mockResolvedValue(false) }
  expect(await window.load(repository, sync, { ...query(window), preserveCurrent: false })).toEqual(
    latest,
  )
  expect(sync.reconcileWindow).not.toHaveBeenCalled()
  expect(window.range).toEqual(latest.range)
})

it('fills browsing positions within the physical navigation bounds', async () => {
  const window = new MessageHistoryWindow()
  window.records = [message('1'), message('3')]
  window.range = { lower: '1', upper: '3' }
  window.cursor = '1'
  window.serverCursor = 'old-navigation'
  const changed = { ...message('3'), body: 'edited' }
  const repository = {
    historyPage: vi.fn(),
    historyWindow: vi.fn().mockResolvedValue(page([message('2'), changed])),
  }
  expect(await window.refresh(repository, null, query(window))).toBe(true)
  expect(window.records).toEqual([message('2'), changed])
  expect(repository.historyWindow).toHaveBeenCalledWith('90', window.range)
  expect(repository.historyPage).not.toHaveBeenCalled()
  expect(window.range).toEqual({ lower: '1', upper: '3' })
  expect(window.cursor).toBe('1')
  expect(window.serverCursor).toBe('old-navigation')
})

it.each(['load', 'refresh'] as const)(
  'rejects an old %s snapshot after a competing window publication',
  async (operation) => {
    const window = new MessageHistoryWindow()
    window.records = [message('1'), message('2')]
    window.range = { lower: '1', upper: '2' }
    window.cursor = '1'
    let finish!: (value: LocalHistoryPage) => void
    const pending = new Promise<LocalHistoryPage>((resolve) => {
      finish = resolve
    })
    const repository = {
      historyPage: vi.fn().mockResolvedValue(page()),
      historyWindow: vi.fn().mockResolvedValue(page()),
    }
    const reader = operation === 'load' ? repository.historyPage : repository.historyWindow
    reader.mockReturnValueOnce(pending)
    const stale = window[operation](repository, null, query(window))
    const changed = { ...message('2'), body: 'newer edit' }
    const current =
      operation === 'load'
        ? page([message('1'), changed])
        : { ...page([message('1'), changed, message('3')]), range: { lower: '1', upper: '3' } }
    if (operation === 'load') {
      repository.historyWindow.mockResolvedValueOnce(current)
      expect(await window.refresh(repository, null, query(window))).toBe(true)
    } else {
      repository.historyPage.mockResolvedValueOnce(current)
      expect(await window.load(repository, null, query(window))).toEqual(current)
    }
    finish(page())
    expect(await stale).toBe(operation === 'load' ? undefined : false)
    expect(window.records).toEqual(current.items)
    expect(window.range).toEqual(current.range)
  },
)

it('discards old range confirmation after another page publishes without changing navigation generations', async () => {
  const window = new MessageHistoryWindow()
  window.records = [message('2')]
  window.range = { lower: '2', upper: '2' }
  const scope = query(window)
  let confirm!: (value: boolean) => void
  const sync = {
    reconcileWindow: () =>
      new Promise<boolean>((resolve) => {
        confirm = resolve
      }),
  }
  const repository = {
    historyPage: vi.fn().mockResolvedValue(page()),
    historyWindow: vi.fn().mockResolvedValue(page([message('2')])),
  }
  const stale = window.refresh(repository, sync, scope)
  await window.load(repository, null, scope)
  expect(window.isCurrent(scope.generation, scope.view)).toBe(true)
  confirm(true)
  expect(await stale).toBe(false)
  expect(repository.historyWindow).not.toHaveBeenCalled()
  expect(window.records).toEqual(page().items)
})
