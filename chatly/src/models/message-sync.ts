import { MessageSyncStatus, MessageSyncResultCode, messageLimits } from './message-policy'
import type { MessageRemote } from './message-remote'
import { ApiError } from '../api/client'
import { pb_history } from '../api/contracts'
import type { MessageStore, MessageSyncState } from './message-store'
import { rangesIntersect, type SequenceRange } from './message-ranges'

export interface MessageHistoryQuery {
  seq?: string
  direction?: string
  cursor?: string
  limit?: number
  include_peer_read?: boolean
}

interface MessageSyncRequest {
  again: boolean
  recheck: boolean
  failureHandled: boolean
  promise: Promise<void>
}

/** Serializes each conversation, commits remote pages, and recovers persisted work. */
export class MessageSyncService {
  private queues = new Map<string, Promise<unknown>>()
  private requests = new Map<string, MessageSyncRequest>()
  private stopped = false
  private active = 0
  private waiting: Array<() => void> = []
  constructor(
    readonly api: MessageRemote,
    readonly repository: MessageStore,
    readonly epoch: string,
    readonly changed: (convID: string) => void,
    readonly epochChanged: () => void = () => {},
  ) {}
  stop() {
    this.stopped = true
  }
  private serial<T>(id: string, operation: () => Promise<T>): Promise<T> {
    const previous = this.queues.get(id) || Promise.resolve()
    const task = previous
      .catch(() => {})
      .then(() => {
        if (this.stopped) throw new Error('账号消息任务已停止')
        return this.limited(operation)
      })
    this.queues.set(id, task)
    void task
      .finally(() => {
        if (this.queues.get(id) === task) this.queues.delete(id)
      })
      .catch(() => {})
    return task
  }
  private async limited<T>(operation: () => Promise<T>): Promise<T> {
    if (this.active >= messageLimits.syncConcurrency)
      await new Promise<void>((resolve) => this.waiting.push(resolve))
    else this.active++
    try {
      if (this.stopped) throw new Error('账号消息任务已停止')
      return await operation()
    } finally {
      const next = this.waiting.shift()
      if (next) next()
      else this.active--
    }
  }
  private check(position: pb_history.ReadPosition) {
    if (this.stopped) throw new Error('账号消息任务已停止')
    if (position.server_epoch !== this.epoch)
      throw new ApiError(
        MessageSyncResultCode.EpochChanged,
        '服务端数据代次已变化，请手动处理旧缓存',
      )
  }
  private async ensure(convID: string, convType: number) {
    if (!(await this.repository.state(convID))) await this.repository.request(convID, convType)
  }
  private context(state: MessageSyncState) {
    return { conv_id: state.convID, conv_type: state.convType }
  }
  private async initialize(
    state: MessageSyncState,
    query: { limit?: number; include_peer_read?: boolean } = {},
  ): Promise<pb_history.ListData> {
    const page = await this.api.call('api/history/list', {
      ...this.context(state),
      limit: query.limit ?? messageLimits.historyPageSize,
      include_peer_read: query.include_peer_read ?? state.convType === 1,
    })
    await this.commitHistoryPage(state, page, true)
    return page
  }
  private async commitHistoryPage(
    state: MessageSyncState,
    page: pb_history.ListData,
    initialize = false,
  ) {
    this.check(page.position)
    if (initialize && !page.sync_token) throw new Error('消息初始化未返回同步基线')
    await this.repository.apply(
      state.convID,
      state.requestGeneration,
      page.position,
      (page.items || []).map((message) => ({
        msg_seq: message.msg_seq,
        availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
        message,
      })),
      initialize
        ? { initialize: true, coverage: page.covered_range, token: page.sync_token, cursor: '' }
        : { coverage: page.covered_range },
    )
    this.changed(state.convID)
  }
  async history(
    convID: string,
    convType: number,
    query: MessageHistoryQuery = {},
  ): Promise<pb_history.ListData> {
    await this.ensure(convID, convType)
    return this.serial(convID, async () => {
      try {
        return await this.readHistory(convID, convType, query)
      } catch (error) {
        await this.handleFailure(convID, error)
        throw error
      }
    })
  }
  /** Pull one visible fragment, allowing filtered pages to advance the scan. */
  async *visibleHistoryPages(
    convID: string,
    convType: number,
    query: MessageHistoryQuery = {},
  ): AsyncGenerator<pb_history.ListData> {
    let next = query
    const cursors = new Set(query.cursor ? [query.cursor] : [])
    for (let index = 0; index < messageLimits.backwardPageBudget; index++) {
      const page = await this.history(convID, convType, next)
      if (page.has_more) {
        if (!page.next_cursor || cursors.has(page.next_cursor)) throw new Error('历史续页未推进')
        cursors.add(page.next_cursor)
      }
      yield page
      if (page.items?.length || !page.has_more) return
      next = {
        ...query,
        seq: page.next_seq,
        cursor: page.next_cursor,
        include_peer_read: false,
      }
    }
  }
  private async readHistory(
    convID: string,
    convType: number,
    query: MessageHistoryQuery,
  ): Promise<pb_history.ListData> {
    let state = (await this.repository.state(convID))!
    if (state.status === MessageSyncStatus.Forbidden) {
      await this.repository.reset(convID)
      state = (await this.repository.state(convID))!
    }
    let cursor = query.cursor
    if (!state.token || state.status === MessageSyncStatus.Resetting) {
      if (!query.cursor && (!query.seq || query.seq === '0') && query.direction !== 'forward')
        return this.initialize(state, query)
      await this.initialize(state)
      state = (await this.repository.state(convID))!
      // Initialization establishes a baseline; it is not the requested page.
      // The old cursor belongs to the previous read scope. Keep the explicit
      // anchor and direction when starting a new history scan.
      cursor = undefined
    }
    const page = await this.api.call('api/history/list', {
      ...this.context(state),
      ...query,
      cursor,
      access_fingerprint: state.fingerprint,
      include_peer_read: query.include_peer_read ?? (convType === 1 && !query.cursor && !query.seq),
    })
    await this.commitHistoryPage(state, page)
    return page
  }
  request(convID: string, convType: number, recheckAccess = false): Promise<void> {
    const running = this.requests.get(convID)
    if (running) {
      running.again = true
      running.recheck ||= recheckAccess
      return running.promise
    }
    const work: MessageSyncRequest = {
      again: true,
      recheck: recheckAccess,
      failureHandled: false,
      promise: Promise.resolve(),
    }
    // Install before yielding so a burst is one durable demand, not N queue entries.
    work.promise = Promise.resolve().then(async () => {
      try {
        do {
          work.again = false
          const recheck = work.recheck
          work.recheck = false
          if (this.stopped) throw new Error('账号消息任务已停止')
          await this.repository.request(convID, convType)
          await this.serial(convID, async () => {
            try {
              if (
                recheck &&
                (await this.repository.state(convID))?.status === MessageSyncStatus.Forbidden
              )
                await this.repository.reset(convID)
              await this.synchronize(convID)
            } catch (error) {
              work.failureHandled = await this.handleFailure(convID, error)
              throw error
            }
          })
        } while (work.again && !this.stopped)
      } finally {
        this.requests.delete(convID)
      }
    })
    this.requests.set(convID, work)
    return work.promise
  }
  // A persisted recovery/forbidden transition is an expected background outcome.
  // Explicit reads still reject; transport, storage and epoch faults stay visible.
  private async handleFailure(convID: string, error: unknown): Promise<boolean> {
    if (!(error instanceof ApiError) || this.stopped) return false
    if (
      error.code === MessageSyncResultCode.InvalidCheckpoint ||
      error.code === MessageSyncResultCode.AccessChanged
    ) {
      await this.repository.reset(convID)
      return true
    }
    if (
      error.code === MessageSyncResultCode.PermissionDenied ||
      error.code === MessageSyncResultCode.NotFound
    ) {
      await this.repository.reset(convID, true)
      return true
    }
    if (error.code === MessageSyncResultCode.EpochChanged) {
      this.stopped = true
      this.epochChanged()
    }
    return false
  }
  private async synchronize(convID: string): Promise<void> {
    for (let pageIndex = 0; pageIndex < messageLimits.syncPageBudget; pageIndex++) {
      const state = (await this.repository.state(convID))!
      if (this.stopped) return
      if (state.needsAccessCheck) {
        await this.repository.reset(convID)
        continue
      }
      if (state.status === MessageSyncStatus.Forbidden) return
      if (!state.token || state.status === MessageSyncStatus.Resetting) {
        await this.initialize(state)
        continue
      }
      if (state.syncRequested <= state.syncCompleted && !state.cursor) {
        await this.reconcile(state)
        return
      }
      const requestedRound = state.syncRequested
      const continuingPage = !!state.cursor
      const page = await this.api.call('api/history/sync', {
        ...this.context(state),
        sync_token: state.token,
        cursor: state.cursor,
        limit: messageLimits.historyPageSize,
      })
      this.check(page.position)
      if (page.has_more && !page.next_cursor) throw new Error('消息增量续页未推进')
      await this.repository.apply(
        convID,
        state.requestGeneration,
        page.position,
        page.items || [],
        {
          invalidated: page.invalidated_range,
          cursor: page.next_cursor || '',
          token: page.has_more ? undefined : page.sync_token,
          completed: page.has_more || continuingPage ? undefined : requestedRound,
        },
      )
      this.changed(convID)
      await this.reconcile((await this.repository.state(convID))!)
    }
  }
  private async reconcile(state: MessageSyncState) {
    if (state.status !== MessageSyncStatus.Reconciling) return
    const seqs = await this.repository.reconcileBatch(
      state.convID,
      messageLimits.reconcileBatchSize,
    )
    if (!seqs.length) {
      await this.repository.finishReconcile(state.convID, state.requestGeneration)
      return
    }
    const page = await this.api.call('api/history/batch_get', {
      ...this.context(state),
      seqs,
      access_fingerprint: state.fingerprint,
    })
    this.check(page.position)
    if (seqs.length && page.items.length !== seqs.length)
      throw new Error('消息校准结果未完整覆盖输入位置')
    await this.repository.apply(state.convID, state.requestGeneration, page.position, page.items, {
      reconcileAfter: seqs.at(-1),
    })
    this.changed(state.convID)
  }
  async resume(): Promise<void> {
    const states = (await this.repository.states()).filter(
      (s) =>
        (s.status !== MessageSyncStatus.Forbidden || s.needsAccessCheck) &&
        (s.syncRequested > s.syncCompleted || s.status !== MessageSyncStatus.Ready || s.cursor),
    )
    let index = 0
    let failure: unknown
    await Promise.all(
      Array.from({ length: Math.min(messageLimits.syncConcurrency, states.length) }, async () => {
        for (;;) {
          const state = states[index++]
          if (!state || this.stopped) return
          const running = this.requests.get(state.convID)
          if (running) {
            // The request owns its failure transition inside the conversation
            // queue. A waiter must not reset a newer read a second time.
            await running.promise.catch((error) => {
              if (!running.failureHandled) failure ??= error
            })
          } else {
            await this.serial(state.convID, async () => {
              try {
                await this.synchronize(state.convID)
              } catch (error) {
                if (!(await this.handleFailure(state.convID, error))) failure ??= error
              }
            })
          }
        }
      }),
    )
    if (failure) throw failure
  }
  async reconcileWindow(convID: string, convType: number, lower: string, upper: string) {
    if ((await this.repository.state(convID))?.status === MessageSyncStatus.Forbidden) return false
    const window = { lower, upper }
    const intersectsWindow = (range: SequenceRange) => rangesIntersect(range, window)
    // Work from persisted holes, so another bounded pass continues where the
    // last one stopped, even after point calibration has reached ready.
    for (let pageIndex = 0; pageIndex < messageLimits.backwardPageBudget; pageIndex++) {
      const hole = [...(await this.repository.holes(convID))].reverse().find(intersectsWindow)
      if (!hole) return true
      const ceiling = BigInt(hole.upper) < BigInt(upper) ? hole.upper : upper
      await this.history(convID, convType, {
        seq: String(BigInt(ceiling) + 1n),
        direction: 'backward',
        limit: messageLimits.historyPageSize,
        include_peer_read: false,
      })
    }
    return !(await this.repository.holes(convID)).some(intersectsWindow)
  }
  async tail(
    convID: string,
    convType: number,
    after: string,
    windowStart = after,
  ): Promise<boolean> {
    const state = await this.repository.state(convID)
    if (!state) return true
    const target = BigInt(state.head)
    const floor =
      BigInt(windowStart) > BigInt(state.lower) ? BigInt(windowStart) : BigInt(state.lower) + 1n
    const window = { lower: String(floor), upper: String(target) }
    const pending = (await this.repository.holes(convID)).find((hole) =>
      rangesIntersect(hole, window),
    )
    if (!pending) return true
    // Reopened holes inside the displayed window need scanning even when its
    // newest cached message already equals the server head.
    let seq = String((BigInt(pending.lower) > floor ? BigInt(pending.lower) : floor) - 1n)
    let cursor = ''
    for (let index = 0; index < messageLimits.tailPageBudget; index++) {
      const holes = await this.repository.holes(convID)
      if (!holes.some((hole) => rangesIntersect(hole, window))) return true
      const page = await this.history(convID, convType, {
        direction: 'forward',
        seq,
        cursor,
        limit: messageLimits.historyPageSize,
      })
      if (!page.has_more) return true
      seq = page.next_seq
      cursor = page.next_cursor
      if (BigInt(seq) >= target) return true
    }
    // A separate latest fragment retains the middle hole and never replaces the baseline.
    for await (const _page of this.visibleHistoryPages(convID, convType, {
      limit: messageLimits.historyPageSize,
    })) {
      // Each page is already committed with its coverage by history().
    }
    return false
  }
}
