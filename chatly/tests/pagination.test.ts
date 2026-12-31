import { afterEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { useCursorPagination, type CursorPage } from '../src/composables/useCursorPagination'
const scopes: ReturnType<typeof effectScope>[] = []
afterEach(() => scopes.splice(0).forEach((scope) => scope.stop()))
function setup(fetcher: (cursor: string) => Promise<CursorPage<{ id: string; value?: string }>>) {
  const scope = effectScope()
  scopes.push(scope)
  return scope.run(() => useCursorPagination(fetcher, (item) => item.id))!
}
describe('cursor pagination', () => {
  it('coalesces repeated load clicks and ignores responses from an obsolete query', async () => {
    const pending: ((page: CursorPage<{ id: string }>) => void)[] = []
    const fetcher = vi.fn(
      () => new Promise<CursorPage<{ id: string }>>((resolve) => pending.push(resolve)),
    )
    const pages = setup(fetcher)
    const old = pages.load()
    await pages.load()
    expect(fetcher).toHaveBeenCalledTimes(1)
    pages.reset()
    const current = pages.load()
    pending[1]!({ items: [{ id: 'current' }], hasMore: false, next: '0' })
    await current
    pending[0]!({ items: [{ id: 'obsolete' }], hasMore: true, next: 'old' })
    await old
    expect(pages.items.value.map((item) => item.id)).toEqual(['current'])
    expect(pages.busy.value).toBe(false)
  })
  it('merges duplicate IDs, preserves successful pages on errors and retries the same cursor', async () => {
    const fetcher = vi
      .fn()
      .mockResolvedValueOnce({ items: [{ id: '1', value: 'old' }], hasMore: true, next: '1' })
      .mockRejectedValueOnce(new Error('network'))
      .mockResolvedValueOnce({
        items: [{ id: '1', value: 'new' }, { id: '2' }],
        hasMore: false,
        next: '0',
      })
    const pages = setup(fetcher)
    await pages.load()
    await pages.load()
    expect(pages.items.value).toEqual([{ id: '1', value: 'old' }])
    expect(pages.error.value).toBe('network')
    await pages.load()
    expect(fetcher.mock.calls.map((call) => call[0])).toEqual(['0', '1', '1'])
    expect(pages.items.value).toEqual([{ id: '1', value: 'new' }, { id: '2' }])
  })
  it('stops non-advancing cursors and ignores pending responses after disposal', async () => {
    const pages = setup(async () => ({ items: [{ id: '1' }], hasMore: true, next: '0' }))
    await pages.load()
    expect(pages.error.value).toContain('游标未推进')
    expect(pages.items.value).toEqual([])
    let resolve!: (value: CursorPage<{ id: string }>) => void
    const disposed = setup(
      () =>
        new Promise((done) => {
          resolve = done
        }),
    )
    const loading = disposed.load()
    scopes.at(-1)!.stop()
    resolve({ items: [{ id: 'late' }], hasMore: false, next: '0' })
    await loading
    expect(disposed.items.value).toEqual([])
  })
})

it('rejects a cursor cycle without committing the repeated page', async () => {
  const fetcher = vi
    .fn()
    .mockResolvedValueOnce({ items: [{ id: '1' }], hasMore: true, next: 'a' })
    .mockResolvedValueOnce({ items: [{ id: '2' }], hasMore: true, next: 'b' })
    .mockResolvedValueOnce({ items: [{ id: '3' }], hasMore: true, next: 'a' })
    .mockResolvedValueOnce({ items: [{ id: '3' }], hasMore: false, next: '0' })
  const pages = setup(fetcher)
  await pages.load()
  await pages.load()
  await pages.load()
  expect(pages.items.value.map((item) => item.id)).toEqual(['1', '2'])
  expect(pages.error.value).toContain('游标未推进')
  await pages.load()
  expect(fetcher.mock.calls.map((call) => call[0])).toEqual(['0', 'a', 'b', 'b'])
  expect(pages.items.value.map((item) => item.id)).toEqual(['1', '2', '3'])
})

it('does not restart requests through retained load/reload callbacks after disposal', async () => {
  const fetcher = vi.fn().mockResolvedValue({ items: [], hasMore: false, next: '0' })
  const pages = setup(fetcher)
  scopes.at(-1)!.stop()
  await pages.load()
  await pages.reload()
  expect(fetcher).not.toHaveBeenCalled()
  expect(pages.busy.value).toBe(false)
})
