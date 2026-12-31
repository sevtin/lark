import type { VirtualListInst } from 'naive-ui'

export interface ListAnchor {
  key: string
  offset: number
}

/** Shared viewport operations; pagination and business actions belong to callers. */
export interface ListViewport {
  isScrollInputTarget: (target: EventTarget | null) => boolean
  scrollTo: VirtualListInst['scrollTo']
  captureAnchor: () => ListAnchor | null
  restoreAnchor: (anchor: ListAnchor | null) => Promise<void>
  getScrollContainer: () => HTMLElement | null | undefined
}

/** A transport-independent page; cursors remain opaque strings. */
export interface CursorPage<T> {
  items: T[]
  hasMore: boolean
  next: string
}
