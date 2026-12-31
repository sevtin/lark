import type { Message } from './chat'
import type { LocalHistoryPage, MessageStore } from './message-store'
import type { SequenceRange } from './message-ranges'

interface HistoryRangeSync {
  reconcileWindow(convID: string, convType: number, lower: string, upper: string): Promise<boolean>
}
enum HistoryProjectionMode {
  Load,
  Refresh,
}
interface HistoryProjectionScope {
  generation: number
  view: number
  revision: number
  retained: SequenceRange | null
}
export interface HistoryWindowQuery {
  convID: string
  convType: number
  before?: string
  limit: number
  generation: number
  view: number
  preserveCurrent?: boolean
  continuation?: { nextSeq: string; cursor: string }
}

/** Owns the displayed physical fragment and the navigation that produced it. */
export class MessageHistoryWindow {
  records: Message[] = []
  range: SequenceRange | null = null
  cursor = '0'
  serverCursor = ''
  more = false
  gap = false
  loading = false
  following = true
  generation = 0
  view = 0
  private revision = 0

  clear() {
    this.generation++
    this.view++
    this.records = []
    this.range = null
    this.cursor = '0'
    this.serverCursor = ''
    this.loading = this.more = this.gap = false
  }
  setFollowing(value: boolean) {
    if (this.following === value) return
    this.following = value
    this.view++
  }
  openLatest() {
    this.following = true
    // Explicitly reopening latest also invalidates work already following it.
    this.view++
    this.serverCursor = ''
  }
  isCurrent(generation: number, view: number) {
    return generation === this.generation && view === this.view
  }
  private isCurrentProjection(scope: HistoryProjectionScope) {
    return this.isCurrent(scope.generation, scope.view) && scope.revision === this.revision
  }
  private async project(
    mode: HistoryProjectionMode,
    readPage: (retained: SequenceRange | null) => Promise<LocalHistoryPage>,
    sync: HistoryRangeSync | null,
    query: HistoryWindowQuery,
  ): Promise<LocalHistoryPage | undefined> {
    const scope: HistoryProjectionScope = {
      generation: query.generation,
      view: query.view,
      revision: this.revision,
      retained: query.preserveCurrent !== false && this.range ? { ...this.range } : null,
    }
    if (!this.isCurrentProjection(scope)) return
    if (
      scope.retained &&
      sync &&
      !(await sync.reconcileWindow(
        query.convID,
        query.convType,
        scope.retained.lower,
        scope.retained.upper,
      ))
    )
      return
    if (!this.isCurrentProjection(scope)) return
    const page = await readPage(scope.retained)
    // Coverage and rows come from one repository snapshot. Validate ownership
    // and publish synchronously here, without yielding between check and commit.
    if (!page.confirmed || !page.windowCovered || !this.isCurrentProjection(scope)) return
    this.revision++
    this.records = page.items
    if (mode === HistoryProjectionMode.Load) {
      this.range = page.range
      this.cursor = page.nextSeq
      this.serverCursor =
        query.continuation?.nextSeq === page.nextSeq ? query.continuation.cursor : ''
      this.more = page.hasMore
      this.gap = page.gap
    }
    return page
  }
  load(
    repository: Pick<MessageStore, 'historyPage'>,
    sync: HistoryRangeSync | null,
    query: HistoryWindowQuery,
  ): Promise<LocalHistoryPage | undefined> {
    return this.project(
      HistoryProjectionMode.Load,
      (retained) =>
        repository.historyPage(query.convID, query.before, query.limit, retained || undefined),
      sync,
      query,
    )
  }
  restore(
    repository: Pick<MessageStore, 'cachedHistoryPage'>,
    query: Omit<HistoryWindowQuery, 'before' | 'preserveCurrent' | 'continuation'>,
  ): Promise<LocalHistoryPage | undefined> {
    return this.project(
      HistoryProjectionMode.Load,
      () => repository.cachedHistoryPage(query.convID, query.limit),
      null,
      { ...query, preserveCurrent: false },
    )
  }
  async refresh(
    repository: Pick<MessageStore, 'historyPage' | 'historyWindow'>,
    sync: HistoryRangeSync | null,
    query: HistoryWindowQuery,
  ): Promise<boolean> {
    const page = await this.project(
      HistoryProjectionMode.Refresh,
      (retained) =>
        retained
          ? repository.historyWindow(query.convID, retained)
          : repository.historyPage(query.convID, query.before, query.limit),
      sync,
      query,
    )
    return page !== undefined
  }
}
