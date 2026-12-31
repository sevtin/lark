import { api } from './client'
import type { Endpoints } from './contracts'
import type { CursorPage } from '../models/list'

type CursorFields = {
  [K in keyof Endpoints]?: Extract<
    keyof Endpoints[K]['req'],
    'after_id' | 'before_id' | 'after_uid'
  >
}

// Only ordinary cursor lists share this adapter. Versioned sync has a separate protocol.
const cursors = {
  'api/friend/request_list': 'after_id',
  'api/friend/blocked_list': 'after_id',
  'api/group/request_list': 'after_id',
  'api/group/member_list': 'after_id',
  'api/history/pinned_list': 'before_id',
  'api/history/reader_list': 'after_uid',
} as const satisfies CursorFields

export type PageEndpoint = keyof typeof cursors
export type PageItem<K extends PageEndpoint> = Endpoints[K]['resp']['data']['items'][number]
export type PageQuery<K extends PageEndpoint> = Omit<
  Endpoints[K]['req'],
  'uid' | 'limit' | 'after_id' | 'before_id' | 'after_uid'
>

export async function loadPage<K extends PageEndpoint>(
  endpoint: K,
  query: PageQuery<K> | undefined,
  cursor: string,
): Promise<CursorPage<PageItem<K>>> {
  const data = await api.call(endpoint, { ...query, limit: 50, [cursors[endpoint]]: cursor })
  return {
    items: data.items || [],
    hasMore: data.has_more,
    next: 'next_uid' in data ? data.next_uid : data.next_id,
  }
}
