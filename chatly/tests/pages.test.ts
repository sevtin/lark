import { afterEach, expect, expectTypeOf, it, vi } from 'vitest'
import { api } from '../src/api/client'
import { loadPage, type PageItem, type PageQuery } from '../src/api/pages'
import type { dto_group, pb_history } from '../src/api/contracts'

afterEach(() => vi.restoreAllMocks())

it('keeps member and reader records tied to their endpoint types', () => {
  expectTypeOf<PageItem<'api/group/member_list'>>().toEqualTypeOf<dto_group.ConversationMember>()
  expectTypeOf<PageItem<'api/history/reader_list'>>().toEqualTypeOf<pb_history.Reader>()
  expectTypeOf<keyof PageQuery<'api/history/reader_list'>>().toEqualTypeOf<
    'conv_id' | 'conv_type' | 'msg_seq'
  >()
})

it('loads descending pin IDs without losing large cursor precision', async () => {
  const request = vi.spyOn(api, 'call').mockResolvedValue({
    items: [],
    has_more: true,
    next_id: '9007199254740995',
  } as never)
  const page = await loadPage(
    'api/history/pinned_list',
    { conv_id: '90', conv_type: 2 },
    '9007199254740997',
  )
  expect(request).toHaveBeenCalledWith('api/history/pinned_list', {
    conv_id: '90',
    conv_type: 2,
    limit: 50,
    before_id: '9007199254740997',
  })
  expect(page).toEqual({ items: [], hasMore: true, next: '9007199254740995' })
})

it('uses UID pagination for readers and propagates transport failures', async () => {
  const request = vi
    .spyOn(api, 'call')
    .mockResolvedValue({ items: [], has_more: true, next_uid: '43' } as never)
  expect(await loadPage('api/history/reader_list', { conv_id: '90', msg_seq: '5' }, '42')).toEqual({
    items: [],
    hasMore: true,
    next: '43',
  })
  expect(request).toHaveBeenCalledWith('api/history/reader_list', {
    conv_id: '90',
    msg_seq: '5',
    limit: 50,
    after_uid: '42',
  })
  request.mockRejectedValueOnce(new Error('offline'))
  await expect(loadPage('api/group/member_list', { conv_id: '90' }, '0')).rejects.toThrow('offline')
})

it('normalizes Go nil slices into empty pages', async () => {
  vi.spyOn(api, 'call').mockResolvedValue({ items: null, has_more: false, next_id: '0' } as never)
  expect(await loadPage('api/friend/request_list', undefined, '0')).toEqual({
    items: [],
    hasMore: false,
    next: '0',
  })
})
