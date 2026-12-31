import { onScopeDispose, ref, shallowRef } from 'vue'

import type { CursorPage } from '../models/list'
export type { CursorPage } from '../models/list'

/** Owns page loading and stale-response protection; rendering is independent. */
export function useCursorPagination<T>(
  fetchPage: (cursor: string) => Promise<CursorPage<T>>,
  itemKey: (item: T) => string,
) {
  const items = shallowRef<T[]>([])
  const busy = ref(false),
    error = ref(''),
    more = ref(false),
    loaded = ref(false)
  let cursor = '0',
    generation = 0
  let active = true
  const visited = new Set<string>()
  function reset() {
    if (!active) return
    generation++
    visited.clear()
    items.value = []
    cursor = '0'
    busy.value = more.value = loaded.value = false
    error.value = ''
  }
  async function load() {
    if (!active || busy.value || (loaded.value && !more.value)) return
    const current = generation
    busy.value = true
    error.value = ''
    try {
      const page = await fetchPage(cursor)
      if (current !== generation) return
      if (page.hasMore && (!page.next || page.next === cursor || visited.has(page.next)))
        throw new Error('分页游标未推进，请重新加载')
      const merged = new Map(items.value.map((item) => [itemKey(item), item]))
      for (const item of page.items) merged.set(itemKey(item), item)
      items.value = [...merged.values()]
      visited.add(cursor)
      cursor = page.next
      more.value = page.hasMore
      loaded.value = true
    } catch (cause) {
      if (current === generation) error.value = (cause as Error).message
    } finally {
      if (current === generation) busy.value = false
    }
  }
  onScopeDispose(() => {
    active = false
    generation++
    busy.value = false
  })
  return {
    items,
    busy,
    error,
    more,
    loaded,
    load,
    reset,
    reload: async () => {
      reset()
      await load()
    },
  }
}
