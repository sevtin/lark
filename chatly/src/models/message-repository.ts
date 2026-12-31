import { MessageSyncStatus, OutgoingState, messageLimits } from './message-policy'
import { pb_history, pb_msg } from '../api/contracts'
import type { Message } from './chat'
import type { DraftMention } from './mentions'
import type {
  LocalHistoryPage,
  LocalMessageRecord,
  MessageAuditSnapshot,
  MessageApplyOptions,
  MessageStore,
  MessageSyncState,
  OutgoingCommand,
} from './message-store'
import { openChatDatabase, ChatCacheSupersededError, type ChatCacheMetadata } from './chat-cache'
import {
  confirmedHistoryRanges,
  historyReadRange,
  mergeRanges,
  rangesIntersect,
  subtractRange,
  type SequenceRange,
} from './message-ranges'

interface StoredMessage extends LocalMessageRecord {
  key: string[]
  uid: string
  convID: string
}
type HoleRow = { key: string[]; uid: string; convID: string; ranges: SequenceRange[] }
enum HistoryReadMode {
  Page,
  Window,
  Cache,
}
type HistoryReadQuery =
  | { mode: HistoryReadMode.Page; before?: string; limit: number; window?: SequenceRange }
  | { mode: HistoryReadMode.Window; window: SequenceRange }
  | { mode: HistoryReadMode.Cache; limit: number }
enum MessageRangeAction {
  Invalidate,
  Cover,
  Clear,
}
type MessageRangeUpdate =
  | { action: MessageRangeAction.Cover; returned: ReadonlySet<string> }
  | { action: MessageRangeAction.Invalidate | MessageRangeAction.Clear }
const stores = ['accounts', 'messageStates', 'messages', 'messageHoles', 'outgoing', 'drafts']
const sequenceKey = (seq: string) =>
  BigInt(seq).toString().padStart(messageLimits.sequenceKeyWidth, '0')
const clone = <T>(value: T): T => JSON.parse(JSON.stringify(value)) as T
const get = <T>(request: IDBRequest<T>) =>
  new Promise<T>((resolve, reject) => {
    request.onsuccess = () => resolve(request.result)
    request.onerror = () => reject(request.error)
  })

export class MessageRepository implements MessageStore {
  constructor(
    readonly uid: string,
    readonly owner: string,
    readonly open: () => Promise<IDBDatabase> = openChatDatabase,
  ) {}
  private async transaction<T>(
    write: boolean,
    run: (tx: IDBTransaction, metadata: ChatCacheMetadata) => Promise<T>,
  ): Promise<T> {
    const db = await this.open()
    return new Promise<T>((resolve, reject) => {
      const tx = db.transaction(stores, write ? 'readwrite' : 'readonly')
      let value: T, failure: unknown
      tx.oncomplete = () => resolve(value)
      tx.onabort = tx.onerror = () => reject(failure || tx.error)
      void (async () => {
        const meta = await get(tx.objectStore('accounts').get(this.uid))
        if (meta?.cacheOwner !== this.owner) throw new ChatCacheSupersededError()
        value = await run(tx, meta)
      })().catch((error) => {
        failure = error
        try {
          tx.abort()
        } catch {
          reject(error)
        }
      })
    })
  }
  private createState(convID: string, convType: number): MessageSyncState {
    return {
      key: [this.uid, convID],
      uid: this.uid,
      convID,
      convType,
      epoch: '',
      fingerprint: '',
      token: '',
      cursor: '',
      eventSeq: '0',
      lower: '0',
      head: '0',
      syncRequested: 0,
      syncCompleted: 0,
      requestGeneration: 0,
      status: MessageSyncStatus.Ready,
    }
  }
  async state(convID: string): Promise<MessageSyncState | undefined> {
    return this.transaction(false, (tx) =>
      get(tx.objectStore('messageStates').get([this.uid, convID])),
    )
  }
  async request(convID: string, convType: number): Promise<void> {
    await this.transaction(true, async (tx, metadata) => {
      if (!metadata.hasMessageStates)
        tx.objectStore('accounts').put({ ...metadata, hasMessageStates: true }, this.uid)
      const store = tx.objectStore('messageStates')
      const state: MessageSyncState =
        (await get(store.get([this.uid, convID]))) || this.createState(convID, convType)
      state.syncRequested++
      store.put(state)
    })
  }
  async states(): Promise<MessageSyncState[]> {
    return this.transaction(false, (tx) =>
      get(tx.objectStore('messageStates').index('account').getAll(this.uid)),
    )
  }
  async holes(convID: string): Promise<SequenceRange[]> {
    return this.transaction(
      false,
      async (tx) =>
        (await get<HoleRow | undefined>(tx.objectStore('messageHoles').get([this.uid, convID])))
          ?.ranges || [],
    )
  }
  async messages(
    convID: string,
    before?: string,
    limit: number = messageLimits.historyPageSize,
  ): Promise<Message[]> {
    return (await this.historyPage(convID, before, limit)).items
  }
  async auditSnapshot(convID: string, maxRecords: number): Promise<MessageAuditSnapshot> {
    return this.transaction(false, async (tx) => {
      const state = await get<MessageSyncState | undefined>(
        tx.objectStore('messageStates').get([this.uid, convID]),
      )
      const holes =
        (await get<HoleRow | undefined>(tx.objectStore('messageHoles').get([this.uid, convID])))
          ?.ranges || []
      const records = await get<StoredMessage[]>(
        tx
          .objectStore('messages')
          .index('conversation')
          .getAll([this.uid, convID], maxRecords + 1),
      )
      if (records.length > maxRecords) throw new Error('本地记录超过单次检查上限，未完成对比')
      return {
        state,
        holes,
        records: records.map(({ seq, message, availability, needsReconcile, personalDeleted }) => ({
          seq,
          message,
          availability,
          needsReconcile,
          personalDeleted,
        })),
      }
    })
  }
  async historyPage(
    convID: string,
    before?: string,
    limit: number = messageLimits.historyPageSize,
    window?: SequenceRange,
  ): Promise<LocalHistoryPage> {
    return this.readHistory(convID, { mode: HistoryReadMode.Page, before, limit, window })
  }
  async historyWindow(convID: string, window: SequenceRange): Promise<LocalHistoryPage> {
    return this.readHistory(convID, { mode: HistoryReadMode.Window, window })
  }
  async cachedHistoryPage(
    convID: string,
    limit: number = messageLimits.historyPageSize,
  ): Promise<LocalHistoryPage> {
    return this.readHistory(convID, { mode: HistoryReadMode.Cache, limit })
  }
  private async readHistory(convID: string, query: HistoryReadQuery): Promise<LocalHistoryPage> {
    const window = query.mode === HistoryReadMode.Cache ? undefined : query.window
    const before =
      query.mode === HistoryReadMode.Window
        ? String(BigInt(query.window.upper) + 1n)
        : query.mode === HistoryReadMode.Page
          ? query.before
          : undefined
    const limit = query.mode === HistoryReadMode.Window ? undefined : query.limit
    return this.transaction(false, async (tx) => {
      const state = await get<MessageSyncState | undefined>(
        tx.objectStore('messageStates').get([this.uid, convID]),
      )
      const ranges =
        (await get<HoleRow | undefined>(tx.objectStore('messageHoles').get([this.uid, convID])))
          ?.ranges || []
      const windowCovered = !window || !ranges.some((range) => rangesIntersect(range, window))
      const initial = historyReadRange(state?.lower || '0', state?.head || '0', ranges, before)
      // Browsing refresh reads the entire retained range. A page sized by the
      // previous item count could drop its oldest rows when missing items arrive.
      if (query.mode === HistoryReadMode.Window && initial.range) {
        const window = query.window
        initial.hasMore ||= BigInt(initial.range.lower) < BigInt(window.lower)
        initial.range.lower = String(
          BigInt(initial.range.lower) > BigInt(window.lower)
            ? BigInt(initial.range.lower)
            : BigInt(window.lower),
        )
        initial.nextSeq = initial.range.lower
      }
      if (!initial.range) return { ...initial, items: [], windowCovered }
      let planned = { ...initial, range: initial.range }
      let values = await this.readVisibleMessages(tx, convID, planned.range, limit)
      if (query.mode === HistoryReadMode.Cache && !values.length) {
        // Latest-cache reads select a visible fragment, not merely the newest
        // physical coverage. Anchored pagination never searches across holes.
        const fragments = confirmedHistoryRanges(state?.lower || '0', state?.head || '0', ranges)
        for (const range of fragments.reverse().slice(1)) {
          const items = await this.readVisibleMessages(tx, convID, range, limit)
          if (!items.length) continue
          planned = {
            ...historyReadRange(
              state?.lower || '0',
              state?.head || '0',
              ranges,
              String(BigInt(range.upper) + 1n),
            ),
            range,
            gap: true,
          }
          values = items
          break
        }
      }
      const more = limit !== undefined && values.length > limit
      if (more) values.pop()
      const nextSeq = more ? values.at(-1)!.msg_seq : planned.nextSeq
      const originals = await this.readRecallOrigins(tx, convID, values, state?.lower || '0')
      return {
        items: [...values, ...originals].sort((a, b) =>
          BigInt(a.msg_seq) < BigInt(b.msg_seq) ? -1 : 1,
        ),
        ...planned,
        range: { lower: nextSeq, upper: planned.range.upper },
        windowCovered,
        nextSeq,
        hasMore: more || planned.hasMore,
      }
    })
  }
  private async readVisibleMessages(
    tx: IDBTransaction,
    convID: string,
    range: SequenceRange,
    limit: number | undefined,
  ): Promise<Message[]> {
    const values: Message[] = []
    const lower = [this.uid, convID, sequenceKey(range.lower)]
    const upper = [this.uid, convID, sequenceKey(range.upper)]
    await new Promise<void>((resolve, reject) => {
      const scan = tx.objectStore('messages').openCursor(IDBKeyRange.bound(lower, upper), 'prev')
      scan.onerror = () => reject(scan.error)
      scan.onsuccess = () => {
        const cursor = scan.result
        if (!cursor || (limit !== undefined && values.length > limit)) {
          resolve()
          return
        }
        const row = cursor.value as StoredMessage
        if (
          row.message &&
          !row.needsReconcile &&
          row.availability !== pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE &&
          !row.personalDeleted
        )
          values.push(row.message)
        cursor.continue()
      }
    })
    return values
  }
  private async readRecallOrigins(
    tx: IDBTransaction,
    convID: string,
    values: Message[],
    historyLower: string,
  ): Promise<Message[]> {
    const index = tx.objectStore('messages')
    const originals: Message[] = []
    for (const notice of values) {
      if (
        notice.msg_type !== pb_msg.MsgType.MSG_TYPE_OPERATION_TIP ||
        !notice.ref_seq ||
        notice.ref_seq === '0' ||
        values.some((row) => row.msg_seq === notice.ref_seq)
      )
        continue
      const origin = await get<StoredMessage | undefined>(
        index.get([this.uid, convID, sequenceKey(notice.ref_seq)]),
      )
      if (
        origin?.message &&
        !origin.personalDeleted &&
        BigInt(notice.ref_seq) > BigInt(historyLower)
      )
        originals.push({
          ...origin.message,
          body: '',
          status: pb_msg.MsgStatus.MSG_STATUS_REVOKED,
          change_seq: notice.change_seq,
        })
    }
    return originals
  }
  async reset(convID: string, forbidden = false): Promise<void> {
    await this.transaction(true, async (tx) => {
      const store = tx.objectStore('messageStates')
      const state: MessageSyncState = await get(store.get([this.uid, convID]))
      if (!state) return
      state.requestGeneration++
      state.cursor = ''
      state.status = forbidden ? MessageSyncStatus.Forbidden : MessageSyncStatus.Resetting
      state.needsAccessCheck = false
      state.reconcileAfter = '0'
      state.reconcileUpper = state.head
      store.put(state)
      await this.applyRange(
        tx,
        convID,
        { lower: '1', upper: state.head },
        {
          action: MessageRangeAction.Invalidate,
        },
      )
      // Reset invalidates the old proof of coverage as well as its bodies.
      // Initialization will replace these last-known bounds with the live scope.
      tx.objectStore('messageHoles').put({
        key: [this.uid, convID],
        uid: this.uid,
        convID,
        ranges:
          BigInt(state.head) > BigInt(state.lower)
            ? [{ lower: String(BigInt(state.lower) + 1n), upper: state.head }]
            : [],
      } satisfies HoleRow)
    })
  }
  private async applyRange(
    tx: IDBTransaction,
    convID: string,
    range: SequenceRange,
    update: MessageRangeUpdate,
  ): Promise<void> {
    if (BigInt(range.lower) > BigInt(range.upper)) return
    await new Promise<void>((resolve, reject) => {
      const scan = tx
        .objectStore('messages')
        .openCursor(
          IDBKeyRange.bound(
            [this.uid, convID, sequenceKey(range.lower)],
            [this.uid, convID, sequenceKey(range.upper)],
          ),
        )
      scan.onerror = () => reject(scan.error)
      scan.onsuccess = () => {
        const cursor = scan.result
        if (!cursor) {
          resolve()
          return
        }
        const row = cursor.value as StoredMessage
        switch (update.action) {
          case MessageRangeAction.Invalidate:
            row.needsReconcile = true
            break
          case MessageRangeAction.Cover:
            // List covers physical records but omits revoked originals. It
            // cannot replace an explicit revoked state or finish its calibration.
            if (
              update.returned.has(row.seq) ||
              row.availability === pb_history.MessageAvailability.MESSAGE_AVAILABILITY_REVOKED
            )
              break
            row.message = row.message ? { ...row.message, body: '' } : undefined
            row.availability = pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE
            row.needsReconcile = false
            break
          case MessageRangeAction.Clear:
            // A history boundary removes even auxiliary recall metadata.
            row.message = undefined
            row.availability = pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE
            row.needsReconcile = false
            break
        }
        cursor.update(row)
        cursor.continue()
      }
    })
  }
  async apply(
    convID: string,
    expectedGeneration: number,
    position: pb_history.ReadPosition,
    items: pb_history.MessageState[],
    options: MessageApplyOptions = {},
  ): Promise<void> {
    await this.transaction(true, async (tx) => {
      const states = tx.objectStore('messageStates')
      const state: MessageSyncState = await get(states.get([this.uid, convID]))
      if (state.requestGeneration !== expectedGeneration) throw new Error('消息请求已失效')
      if (state.epoch && state.epoch !== position.server_epoch)
        throw new Error('服务端数据代次已变化，请手动处理旧缓存')
      if (!options.initialize && state.fingerprint !== position.access_fingerprint)
        throw new Error('历史读取权限已变化')
      if (BigInt(position.observed_event_seq) < BigInt(state.eventSeq))
        throw new Error('消息读取水位倒退，请重试')
      let holes =
        (await get<HoleRow | undefined>(tx.objectStore('messageHoles').get([this.uid, convID])))
          ?.ranges || []
      if (options.initialize) {
        holes = []
        state.lower = position.history_lower_seq
        state.head = '0'
        state.fingerprint = position.access_fingerprint
        state.cursor = ''
        state.status = state.reconcileUpper
          ? MessageSyncStatus.Reconciling
          : MessageSyncStatus.Ready
        state.needsAccessCheck = false
      }
      if (BigInt(position.current_msg_seq) > BigInt(state.head))
        holes = mergeRanges([
          ...holes,
          { lower: String(BigInt(state.head) + 1n), upper: position.current_msg_seq },
        ])
      state.epoch = position.server_epoch
      state.eventSeq = position.observed_event_seq
      state.head = position.current_msg_seq
      state.lower = position.history_lower_seq
      holes = holes
        .map((r) => ({
          lower: String(
            BigInt(r.lower) > BigInt(state.lower) ? BigInt(r.lower) : BigInt(state.lower) + 1n,
          ),
          upper: r.upper,
        }))
        .filter((r) => BigInt(r.lower) <= BigInt(r.upper))
      if (options.invalidated) {
        const range = { lower: options.invalidated.lower_seq, upper: options.invalidated.upper_seq }
        holes = mergeRanges([...holes, range])
        await this.applyRange(tx, convID, range, { action: MessageRangeAction.Invalidate })
        state.status = MessageSyncStatus.Reconciling
        state.reconcileAfter = '0'
        state.reconcileUpper = state.head
      }
      for (const item of items) {
        await this.writeMessage(tx, convID, item)
        if (options.reconcileAfter !== undefined)
          holes = subtractRange(holes, { lower: item.msg_seq, upper: item.msg_seq })
      }
      if (options.coverage) {
        const range = { lower: options.coverage.lower_seq, upper: options.coverage.upper_seq }
        await this.applyRange(tx, convID, range, {
          action: MessageRangeAction.Cover,
          returned: new Set(items.map((i) => i.msg_seq)),
        })
        holes = subtractRange(holes, range)
      }
      if (BigInt(state.lower) > 0n)
        await this.applyRange(
          tx,
          convID,
          { lower: '1', upper: state.lower },
          {
            action: MessageRangeAction.Clear,
          },
        )
      if (options.token !== undefined) state.token = options.token
      if (options.cursor !== undefined) state.cursor = options.cursor
      if (options.completed !== undefined) state.syncCompleted = options.completed
      if (options.reconcileAfter !== undefined) state.reconcileAfter = options.reconcileAfter

      states.put(state)
      tx.objectStore('messageHoles').put({
        key: [this.uid, convID],
        uid: this.uid,
        convID,
        ranges: holes,
      } satisfies HoleRow)
    })
  }
  private async writeMessage(
    tx: IDBTransaction,
    convID: string,
    item: pb_history.MessageState,
  ): Promise<void> {
    const messages = tx.objectStore('messages')
    const key = [this.uid, convID, sequenceKey(item.msg_seq)]
    const old = await get<StoredMessage | undefined>(messages.get(key))
    if (
      old?.message &&
      item.message &&
      BigInt(item.message.change_seq) < BigInt(old.message.change_seq)
    )
      throw new Error('消息版本倒退')
    const origin = item.message?.ref_seq
    const originRow =
      origin && origin !== '0'
        ? await get<StoredMessage | undefined>(
            messages.get([this.uid, convID, sequenceKey(origin)]),
          )
        : undefined
    const deleted = old?.personalDeleted || originRow?.personalDeleted
    let message: Message | undefined = item.message
    if (deleted) message = undefined
    else if (item.availability === pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE)
      message = old?.message ? { ...old.message, body: '' } : undefined
    const row: StoredMessage = {
      key,
      uid: this.uid,
      convID,
      seq: item.msg_seq,
      availability: item.availability,
      needsReconcile: false,
      personalDeleted: deleted,
      message,
    }
    messages.put(clone(row))
  }
  async finishReconcile(convID: string, generation: number): Promise<void> {
    await this.transaction(true, async (tx) => {
      const states = tx.objectStore('messageStates')
      const state: MessageSyncState = await get(states.get([this.uid, convID]))
      if (state.requestGeneration !== generation) throw new Error('消息校准请求已失效')
      state.reconcileAfter = undefined
      state.reconcileUpper = undefined
      state.status = MessageSyncStatus.Ready
      states.put(state)
    })
  }
  async reconcileBatch(
    convID: string,
    limit: number = messageLimits.historyPageSize,
  ): Promise<string[]> {
    return this.transaction(false, async (tx) => {
      const state: MessageSyncState = await get(
        tx.objectStore('messageStates').get([this.uid, convID]),
      )
      const seqs: string[] = []
      if (
        !state.reconcileUpper ||
        BigInt(state.reconcileAfter || '0') >= BigInt(state.reconcileUpper)
      )
        return seqs
      await new Promise<void>((resolve, reject) => {
        const scan = tx
          .objectStore('messages')
          .openCursor(
            IDBKeyRange.bound(
              [this.uid, convID, sequenceKey(state.reconcileAfter || '0')],
              [this.uid, convID, sequenceKey(state.reconcileUpper!)],
              true,
              false,
            ),
          )
        scan.onerror = () => reject(scan.error)
        scan.onsuccess = () => {
          const cursor = scan.result
          if (!cursor || seqs.length >= limit) {
            resolve()
            return
          }
          const row = cursor.value as StoredMessage
          if (row.needsReconcile) seqs.push(row.seq)
          cursor.continue()
        }
      })
      return seqs
    })
  }
  async saveOutgoing(command: OutgoingCommand, convType: number): Promise<void> {
    await this.transaction(true, async (tx, metadata) => {
      if (!metadata.hasMessageStates)
        tx.objectStore('accounts').put({ ...metadata, hasMessageStates: true }, this.uid)
      const states = tx.objectStore('messageStates')
      const old = await get<MessageSyncState | undefined>(states.get([this.uid, command.convID]))
      const state = old || this.createState(command.convID, convType)
      const outgoing = tx.objectStore('outgoing')
      const previous = await get<OutgoingCommand | undefined>(outgoing.get(command.key))
      if (!previous && state.status === MessageSyncStatus.Forbidden)
        throw new Error('当前会话无权访问，无法创建新的消息命令')
      state.syncRequested++
      states.put(state)
      if (previous) {
        if (JSON.stringify(previous.request) !== JSON.stringify(command.request))
          throw new Error('请求标识已用于其他命令')
        return
      }
      outgoing.put(clone(command))
    })
  }
  async verifyEpoch(epoch: string): Promise<void> {
    await this.transaction(true, async (tx) => {
      const accounts = tx.objectStore('accounts')
      const meta = await get(accounts.get(this.uid))
      if (meta.messageEpoch && meta.messageEpoch !== epoch)
        throw new Error('服务端数据代次已变化，请手动处理旧缓存')
      accounts.put({ ...meta, messageEpoch: epoch }, this.uid)
    })
  }
  async findOutgoing(id: string): Promise<OutgoingCommand | undefined> {
    return this.transaction(false, (tx) => get(tx.objectStore('outgoing').get([this.uid, id])))
  }
  async outgoing(): Promise<OutgoingCommand[]> {
    return this.transaction(false, (tx) =>
      get(tx.objectStore('outgoing').index('account').getAll(this.uid)),
    )
  }
  async removeFailedOutgoing(ids: string[]): Promise<string[]> {
    return this.transaction(true, async (tx) => {
      const outgoing = tx.objectStore('outgoing')
      const removed: string[] = []
      for (const id of ids) {
        const key = [this.uid, id]
        const command = await get<OutgoingCommand | undefined>(outgoing.get(key))
        if (command?.state !== OutgoingState.Failed) continue
        outgoing.delete(key)
        removed.push(id)
      }
      return removed
    })
  }
  async updateOutgoing(command: OutgoingCommand): Promise<void> {
    await this.transaction(true, async (tx) => {
      tx.objectStore('outgoing').put(clone(command))
      if (command.state !== OutgoingState.Committed || command.operation !== 'delete') return
      const seq = String(command.request.msg_seq)
      const messages = tx.objectStore('messages')
      const key = [this.uid, command.convID, sequenceKey(seq)]
      const old = await get<StoredMessage | undefined>(messages.get(key))
      messages.put({
        ...old,
        key,
        uid: this.uid,
        convID: command.convID,
        seq,
        message: undefined,
        availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE,
        needsReconcile: false,
        personalDeleted: true,
      } satisfies StoredMessage)
      await new Promise<void>((resolve, reject) => {
        const scan = messages
          .index('conversation')
          .openCursor(IDBKeyRange.only([this.uid, command.convID]))
        scan.onerror = () => reject(scan.error)
        scan.onsuccess = () => {
          const cursor = scan.result
          if (!cursor) {
            resolve()
            return
          }
          const row = cursor.value as StoredMessage
          if (row.message?.ref_seq === seq) {
            row.message = undefined
            row.personalDeleted = true
            row.availability = pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE
            cursor.update(row)
          }
          cursor.continue()
        }
      })
    })
  }
  async saveDraft(convID: string, text: string, mentions: DraftMention[] = []): Promise<void> {
    const draftMentions = mentions.map((mention) => ({
      uid: mention.uid,
      display_name: mention.display_name,
    }))
    await this.transaction(true, async (tx) => {
      tx.objectStore('drafts').put({
        key: [this.uid, convID],
        uid: this.uid,
        convID,
        text,
        mentions: draftMentions,
      })
    })
  }
  async drafts(): Promise<Record<string, string>> {
    return this.transaction(false, async (tx) =>
      Object.fromEntries(
        (await get(tx.objectStore('drafts').index('account').getAll(this.uid))).map((row) => [
          row.convID,
          row.text,
        ]),
      ),
    )
  }
  async draftMentions(): Promise<Record<string, DraftMention[]>> {
    return this.transaction(false, async (tx) =>
      Object.fromEntries(
        (await get(tx.objectStore('drafts').index('account').getAll(this.uid))).map((row) => [
          row.convID,
          row.mentions || [],
        ]),
      ),
    )
  }
}
