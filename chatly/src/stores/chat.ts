import { fundingChanged } from '../models/funding'
import { messageLimits, MessageSyncResultCode, OutgoingState } from '../models/message-policy'
import type { DraftMention } from '../models/mentions'
import { isRelationTip, relationViewer } from '../models/relation-tip'
import { GroupMemberStatus } from '../models/group-permissions'
import { notifications } from './notifications'
import type { EventNotice } from '../api/events'
import { reactive, markRaw } from 'vue'
import { MessageRepository } from '../models/message-repository'
import { MessageHistoryWindow } from '../models/message-history'
import { MessageSyncService } from '../models/message-sync'
import { OutgoingCommandService, type MessageEndpoint } from '../models/outgoing-commands'
import { pb_msg, type Endpoints } from '../api/contracts'
import { api, ApiError } from '../api/client'
import {
  readChatCache,
  claimChatCache,
  markChatCacheRead,
  ChatCacheSupersededError,
  writeChatCachePage,
  type ConversationSyncProgress,
  deleteChatCache,
  type ListCursor,
} from '../models/chat-cache'
import { ConversationAlerts } from '../models/conversation-alerts'
import { mergeConversations, compareConversations } from '../models/conversation-list'
import type { dto_friend, dto_group, dto_user, pb_conversation, pb_history } from '../api/contracts'
import {
  displayMessages,
  compareSeq,
  bodyOf,
  type Conversation,
  type Message,
  type PendingMessage,
  type Profile,
} from '../models/chat'

const receivedEventLimit = 2048
const conversationReconcileIntervalMs = 5 * 60 * 1000
const conversationActivityPollIntervalMs = 5 * 60 * 1000
const maxAutomaticConversationListFailures = 3
const initialListPageSize = 50
const subsequentListPageSize = 500
const maxSocialListPages = 1000
const maxSocialCursorResets = 2
const conversationRefreshCoalesceMs = 20
const conversationDetailsBatchSize = 500
const readReceiptCoalesceMs = 100
const friendshipLostSendRejection = '你与对方已不是好友，请重新添加好友后再发送'

/** Owns chat state; transport and presentation stay separate. */
const batchForwardRefreshDelayMs = 1000

class ChatStore {
  authenticated = !!api.sessions.read()
  profile: dto_user.UserProfile | null = null
  profiles: Record<string, Profile> = {}
  conversations: Conversation[] = []
  friends: dto_friend.Friend[] = []
  groups: dto_group.Conversation[] = []
  selected: Conversation | null = null
  removedGroups: Record<string, string> = {}
  peerReadWatermarks: Record<string, string> = {}
  private applyPeerRead(id: string, seq?: string) {
    if (seq !== undefined && compareSeq(seq, this.peerReadWatermarks[id] || '0') > 0)
      this.peerReadWatermarks[id] = seq
  }
  messageReadStatus(message: Message): '已读' | '未读' | undefined {
    if (
      message.conv_type !== 1 ||
      message.sender_uid !== this.uid ||
      message.receiver_uid === this.uid ||
      message.msg_type === 11 ||
      message.status !== 0
    )
      return undefined
    const seq = this.peerReadWatermarks[message.conv_id]
    if (seq === undefined) return undefined
    return compareSeq(message.msg_seq, seq) <= 0 ? '已读' : '未读'
  }
  canWrite(id = this.selected?.conversation.conv_id, row?: Conversation): boolean {
    if (!id || this.removedGroups[id]) return false
    const item =
      row ||
      (this.selected?.conversation.conv_id === id
        ? this.selected
        : this.conversations.find((entry) => entry.conversation.conv_id === id))
    return (
      item?.conversation.conv_status !== 1 &&
      (!item?.settings?.member_status || item.settings.member_status === GroupMemberStatus.Active)
    )
  }
  readonly history = new MessageHistoryWindow()
  get messageServices() {
    if (!this.messageRepository || !this.messageSync) return null
    return { repository: this.messageRepository, sync: this.messageSync } as const
  }
  get messages(): Message[] {
    const settings = this.selected?.settings
    const clear = [settings?.clear_seq, this.selected?.conversation.clear_seq].reduce(
      (max, value) => (BigInt(value || 0) > max ? BigInt(value || 0) : max),
      0n,
    )
    const minimum = BigInt(settings?.min_visible_seq || 0)
    return displayMessages(this.history.records).filter(
      (message) =>
        !this.hiddenMessages[`${message.conv_id}:${message.msg_seq}`] &&
        BigInt(message.msg_seq) > clear &&
        BigInt(message.msg_seq) >= minimum,
    )
  }
  async invalidateHistory(convID: string) {
    await this.messageRepository?.reset(convID)
    if (this.selected?.conversation.conv_id === convID) this.clearMessages()
  }
  clearMessages() {
    this.deferredRead = false
    this.history.clear()
  }
  pending: PendingMessage[] = []
  drafts: Record<string, string> = {}
  draftMentions: Record<string, DraftMention[]> = {}
  unread = '0'
  private alerts = new ConversationAlerts()
  get notificationUnread() {
    return this.alerts.count
  }
  isMuted(item: Conversation) {
    return this.alerts.isMuted(item)
  }
  loading = false
  error = ''
  socialLoaded = false
  syncing = false
  lastSynced = ''
  lastSyncAt = 0
  lastHistoryLoadAt = 0
  lastActivityPollAt = 0
  lastConversationSyncAt = Date.now()
  readWatermarks: Record<string, string> = {}
  private confirmedReadWatermarks: Record<string, string> = {}
  hiddenMessages: Record<string, boolean> = {}
  private friendCursor?: ListCursor
  private groupCursor?: ListCursor
  private cacheOwner: string | undefined
  private cacheReady: Promise<void> | null = null
  private syncToken = ''
  private activityCursor = ''
  private conversationListFailures = 0
  private activityPolling: Promise<void> | null = null
  private conversationProgress: ConversationSyncProgress | null = null
  private conversationSeen = new Set<string>()
  private conversationRows = new Map<string, Conversation>()
  private friendsByConversation = new Map<string, dto_friend.Friend>()
  private groupRefreshing = new Map<string, Promise<dto_group.Conversation | null>>()
  private socialLoading: Promise<void> | null = null
  private socialReloadRequested = false
  private conversationLoading: Promise<void> | null = null
  private cacheClearing: Promise<void> | null = null
  private historyVisible = true
  private deferredRead = false
  private readTargets = new Map<string, { conv_id: string; conv_type: number; read_seq: string }>()
  private readReporting: Promise<void> | null = null
  private receivedEvents = new Set<string>()
  private refreshIDs = new Set<string>()
  private readsCoveringLocalPreview = new Set<string>()
  private conversationRefreshing: Promise<void> | null = null
  private generation = 0
  private batchForwardRefresh: ReturnType<typeof setTimeout> | null = null
  private messageNotifications = markRaw(
    new Map<string, { again: boolean; promise: Promise<void> }>(),
  )
  private historyRefreshes = markRaw(
    new Map<string, { again: boolean; recheck: boolean; promise: Promise<boolean> }>(),
  )
  private messageEpoch = ''
  private serverEpochCandidate = ''
  private messageRepository: MessageRepository | null = null
  private messageSync: MessageSyncService | null = null
  private outgoingCommands: OutgoingCommandService | null = null
  async setDraft(value: string, mentions: DraftMention[] = []) {
    const id = this.selected?.conversation.conv_id
    if (!id) return
    this.drafts[id] = value
    this.draftMentions[id] = mentions
    try {
      await this.messageRepository?.saveDraft(id, value, mentions)
    } catch (error) {
      this.error = (error as Error).message
    }
  }
  private async installMessageServices(epoch: string) {
    if (!epoch) throw new Error('会话同步未返回服务端数据代次')
    if (!this.messageRepository || !this.cacheOwner) throw new Error('消息本地存储尚未取得所有权')
    const generation = this.generation,
      repository = this.messageRepository
    if (this.messageEpoch && this.messageEpoch !== epoch) {
      this.messageSync?.stop()
      this.outgoingCommands?.stop()
      this.messageEpoch = ''
      throw new Error('服务端数据代次已变化，请手动处理旧缓存')
    }
    await repository.verifyEpoch(epoch)
    if (generation !== this.generation || repository !== this.messageRepository) return
    this.messageEpoch = epoch
    if (this.messageSync) return
    this.messageSync = markRaw(
      new MessageSyncService(
        api,
        this.messageRepository,
        epoch,
        () => {},
        () => this.pauseMessagesForEpochChange(),
      ),
    )
    this.outgoingCommands = markRaw(
      new OutgoingCommandService(
        api,
        this.messageRepository,
        this.messageSync,
        epoch,
        () => {
          void this.restorePending().catch((error) => {
            this.error = error.message
          })
        },
        Date.now,
        () => this.pauseMessagesForEpochChange(),
        (command) => {
          if (generation !== this.generation || repository !== this.messageRepository) return
          if (
            command.operation === 'mark_read' &&
            command.resultSeq &&
            BigInt(command.resultSeq) > BigInt(this.confirmedReadWatermarks[command.convID] || '0')
          )
            this.applyReadReceipt(command.convID, command.resultSeq)
        },
      ),
    )
  }
  private pauseMessagesForEpochChange() {
    this.messageSync?.stop()
    this.outgoingCommands?.stop()
    this.messageEpoch = ''
    this.error = '服务端数据代次已变化，请手动处理旧缓存'
  }
  private async resumeMessageServices(
    synchronize: () => Promise<void> = async () => {
      await this.messageSync?.resume()
    },
  ) {
    const generation = this.generation
    let failure: unknown
    try {
      await synchronize()
    } catch (error) {
      failure = error
    }
    if (generation !== this.generation) return
    // A conversation's ordinary read failure must not prevent independent
    // receipt recovery. Epoch changes stop both services through their owner.
    try {
      await this.outgoingCommands?.resume()
    } catch (error) {
      failure ??= error
    }
    if (failure) throw failure
  }
  private async restorePending() {
    const repository = this.messageRepository,
      generation = this.generation
    if (!repository) return
    const commands = await repository.outgoing()
    if (generation !== this.generation) return
    this.pending = commands
      .filter((command) => command.pending && command.state !== 'committed')
      .map((command) => command.pending!)
      .sort((left, right) => left.sent_ts - right.sent_ts || left.id.localeCompare(right.id))
  }
  async command<K extends MessageEndpoint>(endpoint: K, request: Endpoints[K]['req']) {
    if (!this.outgoingCommands) throw new Error('消息发送尚未完成服务端代次核对')
    return this.outgoingCommands.submit(endpoint, request)
  }

  async batchForward(request: Endpoints['api/msg/batch_forward']['req']) {
    if (!this.outgoingCommands || !this.messageEpoch)
      throw new Error('消息发送尚未完成服务端代次核对')
    const generation = this.generation
    try {
      return await api.call('api/msg/batch_forward', {
        ...request,
        expected_server_epoch: this.messageEpoch,
      })
    } catch (error) {
      if (
        generation === this.generation &&
        error instanceof ApiError &&
        error.code === MessageSyncResultCode.EpochChanged
      )
        this.pauseMessagesForEpochChange()
      throw error
    }
  }

  private profileQueue = new Set<string>()
  private profileLoading: Promise<void> | null = null
  get uid() {
    return api.sessions.read()?.uid || ''
  }
  get automaticConversationListRetriesExhausted() {
    return this.conversationListFailures >= maxAutomaticConversationListFailures
  }
  get activityPollDue() {
    return Date.now() - this.lastActivityPollAt >= conversationActivityPollIntervalMs
  }
  async start() {
    this.messageSync?.stop()
    this.outgoingCommands?.stop()
    this.messageSync = null
    this.historyRefreshes.clear()
    this.messageNotifications.clear()
    this.outgoingCommands = null
    this.messageRepository = null
    this.messageEpoch = ''
    notifications.reset()
    this.authenticated = true
    this.lastConversationSyncAt = 0
    this.conversationListFailures = 0
    const generation = ++this.generation
    this.loading = true
    const uid = this.uid
    relationViewer.value = uid
    let restored!: () => void
    this.cacheReady = new Promise<void>((resolve) => {
      restored = resolve
    })
    this.cacheOwner = undefined
    try {
      try {
        const owner = await claimChatCache(uid)
        if (generation !== this.generation) return
        this.cacheOwner = owner
        this.messageRepository = markRaw(new MessageRepository(uid, owner))
        this.drafts = await this.messageRepository.drafts()
        this.draftMentions = await this.messageRepository.draftMentions()
        await this.restorePending()
        const cached = await readChatCache(uid, owner)
        if (generation !== this.generation) return
        if (cached) {
          this.friends = cached.friends
          this.groups = cached.groups
          this.friendCursor = cached.friendCursor
          this.groupCursor = cached.groupCursor
          this.conversations = cached.conversations
          for (const item of this.conversations)
            if (item.settings.member_status === GroupMemberStatus.Removed)
              this.removedGroups[item.conversation.conv_id] = String(
                item.conversation.member_ver || 0,
              )
          this.syncToken = cached.syncToken
          this.activityCursor = cached.activityCursor || ''
          this.conversationProgress = cached.conversationProgress || null
          this.conversationSeen = new Set(cached.conversationSeen || [])
          this.unread = cached.unread
          this.confirmedReadWatermarks = cached.conversationReads || {}
          this.decorate()
        }
      } catch (error) {
        if (error instanceof ChatCacheSupersededError) throw error
        // A failed ownership claim cannot safely fall back to unowned cache writes.
        if (!this.cacheOwner) throw error
      } finally {
        if (generation === this.generation) this.cacheReady = null
        restored()
      }
      if (generation !== this.generation) return
      const profile = await api.call('api/user/detail')
      if (generation !== this.generation) return
      this.profile = profile
      this.profiles[profile.uid] = profile
      // Contacts and conversations are independent; contact pagination must not block the first page.
      await Promise.all([this.loadSocial(), this.loadConversations(), notifications.refreshAll()])
      if (generation !== this.generation) return
      await this.installMessageServices(this.serverEpochCandidate)
      if (generation !== this.generation) return
      await this.resumeMessageServices()
      this.error = ''
    } catch (error) {
      if (generation === this.generation) this.error = String((error as Error).message)
    } finally {
      if (generation === this.generation) this.loading = false
    }
  }
  reset() {
    if (this.batchForwardRefresh) clearTimeout(this.batchForwardRefresh)
    this.batchForwardRefresh = null
    this.messageSync?.stop()
    this.outgoingCommands?.stop()
    this.messageSync = null
    this.historyRefreshes.clear()
    this.messageNotifications.clear()
    this.outgoingCommands = null
    this.messageRepository = null
    this.messageEpoch = ''
    this.serverEpochCandidate = ''
    notifications.reset()
    this.removedGroups = {}
    this.peerReadWatermarks = {}
    relationViewer.value = ''
    ++this.generation
    this.clearMessages()
    this.authenticated = false
    this.cacheOwner = undefined
    this.cacheReady = null
    this.syncing = false
    this.loading = false
    this.profile = null
    this.profiles = {}
    this.profileQueue.clear()
    this.profileLoading = null
    this.conversations = []
    this.friends = []
    this.socialLoaded = false
    this.friendCursor = undefined
    this.groupCursor = undefined
    this.syncToken = ''
    this.activityCursor = ''
    this.conversationListFailures = 0
    this.activityPolling = null
    this.conversationProgress = null
    this.conversationSeen.clear()
    this.conversationRows.clear()
    this.friendsByConversation.clear()
    this.socialLoading = null
    this.socialReloadRequested = false
    this.groupRefreshing.clear()
    this.conversationLoading = null
    this.cacheClearing = null
    this.refreshIDs.clear()
    this.readsCoveringLocalPreview.clear()
    this.conversationRefreshing = null
    this.groups = []
    this.selected = null
    this.pending = []
    this.drafts = {}
    this.draftMentions = {}
    this.error = ''
    this.unread = '0'
    this.alerts.clear()
    this.readWatermarks = {}
    this.confirmedReadWatermarks = {}
    this.historyVisible = true
    this.readTargets.clear()
    this.readReporting = null
    this.receivedEvents.clear()
    this.lastSyncAt = 0
    this.lastHistoryLoadAt = 0
    this.lastActivityPollAt = 0
    this.lastConversationSyncAt = Date.now()
    this.hiddenMessages = {}
  }
  clearListCache(): Promise<void> {
    if (this.cacheClearing) return this.cacheClearing
    const generation = this.generation
    const uid = this.uid
    this.cacheClearing = this.removeListCache(uid, generation).finally(() => {
      if (generation === this.generation) this.cacheClearing = null
    })
    return this.cacheClearing
  }
  private async removeListCache(uid: string, generation: number) {
    // 等待已开始的整轮写入结束；期间新同步复用清理任务，避免旧数据重新落盘。
    await Promise.allSettled([
      this.cacheReady,
      this.socialLoading,
      ...this.groupRefreshing.values(),
      this.conversationLoading,
      this.conversationRefreshing,
      this.activityPolling,
    ])
    if (generation !== this.generation) return
    await deleteChatCache(uid, this.cacheOwner)
    if (generation !== this.generation) return
    this.friends = []
    this.groups = []
    this.conversations = []
    this.friendCursor = undefined
    this.groupCursor = undefined
    this.syncToken = ''
    this.activityCursor = ''
    this.conversationListFailures = 0
    this.activityPolling = null
    this.lastActivityPollAt = 0
    this.lastConversationSyncAt = 0
    this.conversationProgress = null
    this.conversationSeen.clear()
    this.conversationRows.clear()
    this.friendsByConversation.clear()
    this.socialLoaded = false
    this.unread = '0'
    this.alerts.clear()
  }
  private async persistConversations(items: Conversation[], removed: string[] = []) {
    this.normalizeConversationMembership(items)
    await writeChatCachePage(this.uid, {
      owner: this.cacheOwner,
      kind: 'conversations',
      items,
      removed,
    })
  }
  refreshGroup(
    id: string,
    options: { fresh?: boolean } = {},
  ): Promise<dto_group.Conversation | null> {
    const generation = this.generation
    const barrier = this.cacheReady || this.cacheClearing
    if (barrier)
      return barrier.then(() =>
        generation === this.generation ? this.refreshGroup(id, options) : null,
      )
    const existing = this.groupRefreshing.get(id)
    if (existing) {
      if (!options.fresh) return existing
      // 操作完成后的读取不能复用操作前的快照；先结束旧任务，避免旧值迟到覆盖新值。
      const reload = () => (generation === this.generation ? this.refreshGroup(id) : null)
      return existing.then(reload, reload)
    }
    const pending = this.loadGroup(id, this.uid, generation).finally(() => {
      if (generation === this.generation) this.groupRefreshing.delete(id)
    })
    this.groupRefreshing.set(id, pending)
    return pending
  }
  private async loadGroup(
    id: string,
    uid: string,
    generation: number,
  ): Promise<dto_group.Conversation | null> {
    await this.socialLoading
    if (generation !== this.generation) return null
    const group = await api.call('api/group/detail', { conv_id: id })
    if (generation !== this.generation) return null
    // Shared group details have no personal-list delta; persist the explicit detail refresh.
    await writeChatCachePage(uid, {
      owner: this.cacheOwner,
      kind: 'groups',
      items: [group],
    })
    if (generation !== this.generation) return null
    const index = this.groups.findIndex((item) => item.conv_id === id)
    if (index < 0) this.groups.push(group)
    else this.groups[index] = group
    // Cache clearing already waits for this task and will rebuild conversations afterwards.
    if (!this.cacheClearing) await this.refreshConversations([id])
    return generation === this.generation ? group : null
  }
  loadSocial(): Promise<void> {
    if (this.cacheReady) {
      const generation = this.generation
      return this.cacheReady.then(() =>
        generation === this.generation ? this.loadSocial() : undefined,
      )
    }
    if (this.cacheClearing) return this.cacheClearing
    this.socialReloadRequested = true
    if (this.socialLoading) return this.socialLoading
    const generation = this.generation
    this.socialLoading = (async () => {
      while (this.socialReloadRequested) {
        this.socialReloadRequested = false
        await this.loadSocialList('friend', generation)
        if (generation !== this.generation) return
        await this.removeRejectedFriendMessages(generation)
        if (generation !== this.generation) return
        await this.loadSocialList('group', generation)
        if (generation !== this.generation) return
        this.socialLoaded = true
        this.decorate()
      }
    })().finally(() => {
      if (generation !== this.generation) return
      this.socialLoading = null
      // 完成微任务期间新收到的刷新也必须在本次等待结束前处理。
      if (this.socialReloadRequested && !this.cacheClearing) return this.loadSocial()
    })
    return this.socialLoading
  }
  private async removeRejectedFriendMessages(generation: number) {
    const repository = this.messageRepository
    if (!repository) return
    const failed = this.pending.filter(
      (item) =>
        item.conv_type === 1 &&
        item.state === OutgoingState.Failed &&
        item.error === friendshipLostSendRejection,
    )
    if (!failed.length) return
    const activeConversations = new Set(this.friends.map((friend) => friend.conv_id))
    const ids = failed
      .filter((item) => activeConversations.has(item.conv_id))
      .map((item) => item.id)
    if (!ids.length) return
    const removed = await repository.removeFailedOutgoing(ids)
    if (generation !== this.generation) return
    const removedIDs = new Set(removed)
    this.pending = this.pending.filter((item) => !removedIDs.has(item.id))
  }
  private async loadSocialList(kind: 'friend' | 'group', generation: number) {
    const saved = kind === 'friend' ? this.friendCursor : this.groupCursor
    let full = !saved,
      stateId = saved?.stateId || '0',
      afterVer = saved?.ver || '0',
      afterId = saved ? '18446744073709551615' : '0'
    let expectedVer: string | undefined
    let friends = new Map(this.friends.map((item) => [item.friend_uid, item]))
    let groups = new Map(this.groups.map((item) => [item.conv_id, item]))
    let resets = 0
    let round = crypto.randomUUID()
    for (let page = 0; page < maxSocialListPages; page++) {
      let data
      try {
        data = await api.call(`api/${kind}/list`, {
          full,
          state_id: stateId,
          after_ver: afterVer,
          after_id: afterId,
          expected_ver: expectedVer,
          limit: expectedVer === undefined ? initialListPageSize : subsequentListPageSize,
        })
      } catch (error) {
        if (
          error instanceof ApiError &&
          [3410, 4410].includes(error.code) &&
          resets++ < maxSocialCursorResets
        ) {
          full = true
          stateId = afterVer = afterId = '0'
          expectedVer = undefined
          round = crypto.randomUUID()
          continue
        }
        throw error
      }
      if (generation !== this.generation) return
      if (full && expectedVer === undefined) {
        friends = new Map()
        groups = new Map()
      }
      if (kind === 'friend') {
        for (const item of (data.items || []) as dto_friend.Friend[]) {
          if (Number(item.deleted_ts) || item.blocked) friends.delete(item.friend_uid)
          else friends.set(item.friend_uid, item)
        }
      } else {
        for (const item of data.items || []) {
          if ('conv_id' in item && 'removed_ts' in item && Number(item.removed_ts))
            groups.delete(item.conv_id)
        }
        if ('groups' in data) for (const item of data.groups || []) groups.set(item.conv_id, item)
      }
      const changed =
        kind === 'friend'
          ? ((data.items || []) as dto_friend.Friend[]).filter(
              (item) => !Number(item.deleted_ts) && !item.blocked,
            )
          : 'groups' in data
            ? data.groups || []
            : []
      const removed =
        kind === 'friend'
          ? ((data.items || []) as dto_friend.Friend[])
              .filter((item) => Number(item.deleted_ts) || item.blocked)
              .map((item) => item.friend_uid)
          : (data.items || [])
              .filter((item) => 'removed_ts' in item && Number(item.removed_ts))
              .map((item) => (item as { conv_id: string }).conv_id)
      const cursor = { stateId: data.state_id, ver: data.ver }
      await writeChatCachePage(this.uid, {
        owner: this.cacheOwner,
        kind: kind === 'friend' ? 'friends' : 'groups',
        items: changed,
        removed,
        metadata: data.has_more
          ? {}
          : kind === 'friend'
            ? { friendCursor: cursor }
            : { groupCursor: cursor },
        generation: full ? round : undefined,
        completeFull: full && !data.has_more,
      })
      if (generation !== this.generation) return
      if (!data.has_more) {
        if (kind === 'friend') {
          this.friends = [...friends.values()]
          this.friendCursor = cursor
        } else {
          this.groups = [...groups.values()]
          this.groupCursor = cursor
        }
        return
      }
      if (afterVer === data.next_ver && afterId === data.next_id) throw new Error('列表游标未推进')
      stateId = data.state_id
      expectedVer = data.ver
      afterVer = data.next_ver
      afterId = data.next_id
    }
    throw new Error('列表同步未完成，请重试')
  }
  /** Coalesce concurrent history/push lookups, with at most four profile requests at a time. */
  loadProfiles(uids: string[]): Promise<void> {
    const friendUIDs = new Set(this.friends.map((friend) => friend.friend_uid))
    for (const value of uids) {
      const uid = String(value || '')
      if (friendUIDs.has(uid) && !this.profiles[uid] && uid !== this.profile?.uid)
        this.profileQueue.add(uid)
    }
    if (this.profileLoading) return this.profileLoading
    if (!this.profileQueue.size) return Promise.resolve()
    const generation = this.generation
    this.profileLoading = (async () => {
      while (generation === this.generation && this.profileQueue.size) {
        const batch = [...this.profileQueue].slice(0, 4)
        await Promise.all(
          batch.map(async (uid) => {
            try {
              const detail = await api.call('api/friend/detail', { target_uid: uid })
              const profile = detail.profile
              if (generation === this.generation) this.profiles[uid] = profile
            } catch {
              /* Keep the sender snapshot if a public profile is unavailable. */
            } finally {
              if (generation === this.generation) this.profileQueue.delete(uid)
            }
          }),
        )
      }
    })().finally(() => {
      if (generation === this.generation) this.profileLoading = null
    })
    return this.profileLoading
  }
  private loadMessageProfiles(messages: Message[]): Promise<void> {
    return this.loadProfiles(
      messages.flatMap((message) => [
        message.sender_uid,
        message.msg_type === 11 ? String(bodyOf(message).operator_uid || '') : '',
      ]),
    )
  }
  private decorateRows(items: Conversation[]) {
    for (const item of items) {
      const friend = this.friendsByConversation.get(item.conversation.conv_id)
      const profile = friend ? this.profiles[friend.friend_uid] : undefined
      item.title =
        (friend ? friend.remark : item.settings?.remark) ||
        profile?.nickname ||
        friend?.nickname ||
        item.conversation.conv_name ||
        friend?.friend_uid ||
        (item.conversation.conv_type === 1 ? '私聊' : '群聊')
      item.avatar = profile?.avatar_small || friend?.avatar_small || item.conversation.avatar
    }
  }
  private indexConversations() {
    this.alerts.clear()
    this.conversationRows.clear()
    for (const item of this.conversations) {
      const id = item.conversation.conv_id
      this.conversationRows.set(id, item)
      this.alerts.update(item)
    }
  }
  decorate() {
    this.friendsByConversation = new Map(this.friends.map((friend) => [friend.conv_id, friend]))
    this.decorateRows(this.conversations)
    this.conversations.sort(compareConversations)
    this.indexConversations()
  }
  private requestConversationPage(params: pb_conversation.ListReq) {
    // 首屏、同步分页和按 ID 刷新串行取详情，只跟踪本次请求开始后到达的回执。
    this.readsCoveringLocalPreview.clear()
    return api.call('api/conversation/list', params)
  }

  private requestConversationDetails(params: pb_conversation.DetailsReq) {
    this.readsCoveringLocalPreview.clear()
    return api.call('api/conversation/details', params)
  }
  private normalizeConversationReads(items: Conversation[]) {
    for (const item of items) {
      const id = item.conversation.conv_id
      const confirmed = this.confirmedReadWatermarks[id]
      if (!confirmed || !item.last) continue
      if (BigInt(item.last.msg_seq) <= BigInt(confirmed)) {
        item.unread_count = 0
      } else if (this.readsCoveringLocalPreview.has(id) && item.unread_count) {
        // 回执覆盖旧预览，却未覆盖返回的新预览。保留已清零的角标，合并补查剩余未读。
        item.unread_count = 0
        this.refreshAfterPush(id)
      }
    }
  }
  private normalizeConversationMembership(items: Conversation[]) {
    for (const item of items) {
      const id = item.conversation.conv_id
      const removalVersion = this.removedGroups[id]
      if (removalVersion === undefined) continue
      // A response started before removal cannot restore membership, including in IndexedDB.
      if (BigInt(item.conversation.member_ver || 0) <= BigInt(removalVersion)) {
        item.settings.member_status = GroupMemberStatus.Removed
        item.conversation.member_ver = removalVersion
      }
    }
  }
  private applyConversationPage(items: Conversation[], removed: string[]) {
    this.normalizeConversationMembership(items)
    this.normalizeConversationReads(items)
    if (this.conversationRows.size !== this.conversations.length) this.indexConversations()
    let unread = BigInt(this.unread || '0')
    for (const id of removed) {
      const previous = this.conversationRows.get(id)
      this.alerts.remove(id)
      unread -= BigInt(previous?.unread_count || 0)
      this.conversationRows.delete(id)
    }
    this.decorateRows(items)
    for (const item of items) {
      const id = item.conversation.conv_id
      if (
        this.removedGroups[id] &&
        item.settings.member_status === GroupMemberStatus.Active &&
        BigInt(item.conversation.member_ver || 0) > BigInt(this.removedGroups[id])
      )
        delete this.removedGroups[id]
      const previous = this.conversationRows.get(id)
      this.alerts.update(item)
      unread += BigInt(item.unread_count || 0) - BigInt(previous?.unread_count || 0)
      this.conversationRows.set(id, item)
    }
    this.conversations = mergeConversations(this.conversations, items, removed)
    this.unread = String(unread < 0n ? 0n : unread)
    if (this.selected) {
      const id = this.selected.conversation.conv_id
      const updated = items.find((item) => item.conversation.conv_id === id)
      if (updated) this.selected = updated
      else if (removed.includes(id) && !this.removedGroups[id]) {
        this.selected = null
        this.clearMessages()
      }
    }
  }
  loadConversations(): Promise<void> {
    const generation = this.generation
    if (this.cacheReady) {
      return this.cacheReady.then(() =>
        generation === this.generation ? this.loadConversations() : undefined,
      )
    }
    if (this.cacheClearing) return this.cacheClearing
    if (this.conversationLoading) return this.conversationLoading
    if (this.activityPolling)
      return this.activityPolling
        .catch(() => {})
        .then(() => (generation === this.generation ? this.loadConversations() : undefined))
    if (this.conversationRefreshing)
      return this.conversationRefreshing.then(() =>
        generation === this.generation ? this.loadConversations() : undefined,
      )
    this.conversationLoading = this.syncConversations(generation).finally(() => {
      if (generation === this.generation) this.conversationLoading = null
    })
    return this.conversationLoading
  }
  private async syncConversations(generation: number) {
    if (!this.conversationProgress && !this.activityCursor) {
      try {
        await this.loadRecentConversations(generation)
      } catch (error) {
        if (generation !== this.generation) return
        throw error
      }
    }
    for (let attempt = 0; attempt < 3; attempt++) {
      try {
        for (;;) {
          const progress = this.conversationProgress
          const plan = await api.call('api/conversation/sync', {
            sync_token: this.syncToken,
            cursor: progress?.cursor || '',
            limit: progress ? subsequentListPageSize : initialListPageSize,
          })
          if (generation !== this.generation) return
          this.serverEpochCandidate = plan.server_epoch
          if (this.messageRepository && !this.messageSync)
            await this.installMessageServices(plan.server_epoch)
          if (generation !== this.generation) return
          if (progress && (plan.sync_token !== progress.token || plan.full !== progress.full))
            throw new Error('会话同步水位与恢复位置不匹配')
          const ids = plan.changed_ids || []
          if (new Set(ids).size !== ids.length || ids.length > subsequentListPageSize)
            throw new Error('同步返回了无效的会话 ID 批次')
          const page = ids.length
            ? await this.requestConversationDetails({ conv_ids: ids })
            : { items: [], removed_ids: [] }
          if (generation !== this.generation) return
          const items = page.items || []
          this.normalizeConversationMembership(items)
          this.normalizeConversationReads(items)
          const covered = [
            ...items.map((item) => item.conversation.conv_id),
            ...(page.removed_ids || []),
          ]
          if (
            covered.length !== ids.length ||
            new Set(covered).size !== ids.length ||
            covered.some((id) => !ids.includes(id))
          )
            throw new Error('会话详情未完整覆盖同步批次')
          const round = progress?.generation || crypto.randomUUID()
          const seen = new Set(this.conversationSeen)
          if (!progress) seen.clear()
          for (const item of items) seen.add(item.conversation.conv_id)
          const removed = [...(plan.removed_ids || []), ...(page.removed_ids || [])]
          if (plan.full && !plan.has_more)
            for (const item of this.conversations)
              if (!seen.has(item.conversation.conv_id)) removed.push(item.conversation.conv_id)
          if (plan.has_more && (!plan.next_cursor || plan.next_cursor === progress?.cursor))
            throw new Error('会话同步游标未推进')
          const next = plan.has_more
            ? {
                cursor: plan.next_cursor,
                token: plan.sync_token,
                full: plan.full,
                generation: round,
              }
            : null
          // Store only this batch and its next position in one IndexedDB transaction.
          await writeChatCachePage(this.uid, {
            owner: this.cacheOwner,
            kind: 'conversations',
            items,
            removed,
            generation: plan.full ? round : undefined,
            completeFull: plan.full && !plan.has_more,
            metadata: {
              syncToken: next ? this.syncToken : plan.sync_token || this.syncToken,
              conversationProgress: next,
            },
          })
          if (generation !== this.generation) return
          this.applyConversationPage(items, removed)
          this.conversationProgress = next
          this.conversationSeen = seen
          if (!next) {
            this.syncToken = plan.sync_token || this.syncToken
            this.conversationSeen.clear()
            this.lastConversationSyncAt = Date.now()
            if (this.activityCursor && this.lastActivityPollAt)
              this.lastActivityPollAt = this.lastConversationSyncAt
            // A resumed sync can finish without an activity cursor. Establish one once;
            // regular activity polling runs independently of change discovery.
            if (!this.activityCursor) await this.loadRecentConversations(generation)
            return
          }
        }
      } catch (error) {
        if (generation !== this.generation) return
        if (!(error instanceof ApiError) || error.code !== 3409 || attempt === 2) throw error
        await writeChatCachePage(this.uid, {
          owner: this.cacheOwner,
          kind: 'conversations',
          items: [],
          metadata: { conversationProgress: null },
        })
        if (generation !== this.generation) return
        this.conversationProgress = null
        this.conversationSeen.clear()
      }
    }
  }

  private async loadRecentConversations(generation: number) {
    try {
      const page = await this.requestConversationPage({
        recent_first: true,
        limit: initialListPageSize,
      })
      if (generation !== this.generation) return
      if (!page.latest_cursor) throw new Error('会话最新活动游标缺失')
      const items = page.items || []
      this.normalizeConversationMembership(items)
      this.normalizeConversationReads(items)
      await writeChatCachePage(this.uid, {
        owner: this.cacheOwner,
        kind: 'conversations',
        items,
        metadata: { activityCursor: page.latest_cursor },
      })
      if (generation !== this.generation) return
      this.applyConversationPage(items, [])
      this.activityCursor = page.latest_cursor
      this.lastActivityPollAt = Date.now()
      this.conversationListFailures = 0
    } catch (error) {
      if (generation === this.generation) this.conversationListFailures++
      throw error
    }
  }

  private async pollConversationActivity(generation: number) {
    try {
      let cursor = this.activityCursor
      for (;;) {
        const page = await this.requestConversationPage({
          cursor,
          limit: cursor ? subsequentListPageSize : initialListPageSize,
        })
        if (generation !== this.generation) return
        if (!page.next_cursor || (page.has_more && page.next_cursor === cursor))
          throw new Error('会话活动时间游标未推进')
        const items = page.items || []
        if (!items.length && !page.has_more && page.next_cursor === cursor) {
          this.lastActivityPollAt = Date.now()
          this.conversationListFailures = 0
          return
        }
        const removed: string[] = []
        this.normalizeConversationMembership(items)
        this.normalizeConversationReads(items)
        await writeChatCachePage(this.uid, {
          owner: this.cacheOwner,
          kind: 'conversations',
          items,
          removed,
          metadata: { activityCursor: page.next_cursor },
        })
        if (generation !== this.generation) return
        this.applyConversationPage(items, removed)
        this.activityCursor = page.next_cursor
        this.lastActivityPollAt = Date.now()
        cursor = page.next_cursor
        if (!page.has_more) {
          this.conversationListFailures = 0
          return
        }
      }
    } catch (error) {
      if (generation === this.generation) this.conversationListFailures++
      throw error
    }
  }

  // Push notifications already identify the changed ID; coalesce bursts instead of rediscovering it.
  refreshConversations(ids: string[]): Promise<void> {
    const generation = this.generation
    if (this.cacheReady) {
      return this.cacheReady.then(() =>
        generation === this.generation ? this.refreshConversations(ids) : undefined,
      )
    }
    if (this.cacheClearing)
      return this.cacheClearing.then(() =>
        generation === this.generation ? this.refreshConversations(ids) : undefined,
      )
    for (const id of ids) this.refreshIDs.add(id)
    if (this.conversationRefreshing) return this.conversationRefreshing
    this.conversationRefreshing = this.flushConversationRefresh(generation).finally(() => {
      if (generation === this.generation) this.conversationRefreshing = null
    })
    return this.conversationRefreshing
  }
  private async flushConversationRefresh(generation: number) {
    await new Promise((resolve) => setTimeout(resolve, conversationRefreshCoalesceMs))
    await this.conversationLoading
    await this.activityPolling?.catch(() => {})
    while (generation === this.generation && this.refreshIDs.size) {
      const ids = [...this.refreshIDs].slice(0, conversationDetailsBatchSize)
      for (const id of ids) this.refreshIDs.delete(id)
      try {
        const page = await this.requestConversationDetails({ conv_ids: ids })
        if (generation !== this.generation) return
        const items = page.items || []
        const removed = page.removed_ids || []
        this.normalizeConversationReads(items)
        await this.persistConversations(items, removed)
        if (generation !== this.generation) return
        this.applyConversationPage(items, removed)
      } catch (error) {
        if (generation === this.generation) for (const id of ids) this.refreshIDs.add(id)
        throw error
      }
    }
  }

  async select(item: Conversation) {
    this.clearMessages()
    const generation = this.history.generation
    this.selected = item
    this.error = ''
    this.history.loading = true
    try {
      await this.loadHistory(true, generation)
    } catch (error) {
      if (generation === this.history.generation) this.error = (error as Error).message
    } finally {
      if (generation === this.history.generation) this.history.loading = false
    }
  }
  async openConversation(conv_id: string, conv_type: number, title: string, avatar = '') {
    const item =
      this.conversations.find((c) => c.conversation.conv_id === conv_id) ||
      ({
        conversation: { conv_id, conv_type, conv_name: title, avatar },
        settings: { conv_id, conv_type },
        unread_count: 0,
        title,
        avatar,
      } as unknown as Conversation)
    await this.select(item)
  }
  async loadHistory(
    initial = false,
    generation = this.history.generation,
    calibratePeerRead = initial,
  ) {
    const selected = this.selected
    if (!selected || generation !== this.history.generation) return
    const repository = this.messageRepository,
      sync = this.messageSync
    if (!repository) throw new Error('消息本地存储尚未初始化')
    if (initial) this.history.openLatest()
    const view = this.history.view
    const scope = {
      convID: selected.conversation.conv_id,
      convType: selected.conversation.conv_type,
      generation,
      view,
    }
    const before =
      initial || !this.history.range ? undefined : String(BigInt(this.history.range.upper) + 1n)
    const limit = initial
      ? messageLimits.openingPageSize
      : this.history.records.length + messageLimits.openingPageSize

    // Local display and remote initialization are separate: an unknown cache
    // fragment must never prevent the request that establishes its coverage.
    if (initial) {
      await this.history.restore(repository, {
        ...scope,
        limit,
      })
      if (!this.history.isCurrent(generation, view)) return
    } else {
      const saved = await repository.historyPage(
        scope.convID,
        this.history.cursor,
        messageLimits.openingPageSize,
      )
      if (!this.history.isCurrent(generation, view)) return
      if (saved.items.length || !saved.hasMore) {
        if (!(await this.history.load(repository, sync, { ...scope, before, limit }))) return
        await this.loadMessageProfiles(this.history.records)
        return
      }
    }
    if (!sync) {
      this.error = initial
        ? '服务端尚未完成核验，当前仅展示本地已保存记录'
        : '当前历史区间尚未下载，请联网后重试'
      return
    }

    let lastPage: pb_history.ListData | undefined
    for await (const page of sync.visibleHistoryPages(scope.convID, scope.convType, {
      seq: initial ? '0' : this.history.cursor,
      direction: 'backward',
      cursor: initial ? '' : this.history.serverCursor,
      limit: messageLimits.openingPageSize,
      include_peer_read: scope.convType === 1 && calibratePeerRead,
    })) {
      if (!this.history.isCurrent(generation, view)) return
      lastPage = page
      if (calibratePeerRead && page.peer_read_seq != null) {
        this.peerReadWatermarks[scope.convID] ??= '0'
        this.applyPeerRead(scope.convID, page.peer_read_seq)
      }
    }
    if (!lastPage) return
    // Pages commit independently, but the requested fragment publishes once.
    // A filtered intermediate page must not erase the retained visible window.
    const saved = await this.history.load(repository, sync, {
      ...scope,
      before,
      limit,
      continuation: { nextSeq: lastPage.next_seq, cursor: lastPage.next_cursor },
    })
    if (!saved) return
    this.lastHistoryLoadAt = Date.now()
    await this.loadMessageProfiles(this.history.records)
    if (this.history.isCurrent(generation, view)) await this.markRead()
  }
  async older() {
    this.history.setFollowing(false)
    if (this.history.loading) return
    const generation = this.history.generation
    this.history.loading = true
    try {
      await this.loadHistory(false, generation)
    } finally {
      if (generation === this.history.generation) this.history.loading = false
    }
  }
  context() {
    return {
      conv_id: this.selected!.conversation.conv_id,
      conv_type: this.selected!.conversation.conv_type,
    }
  }
  setHistoryVisible(visible: boolean) {
    this.historyVisible = visible
    if (!visible || !this.deferredRead) return
    this.deferredRead = false
    const generation = this.generation
    void this.markRead().catch((error) => {
      if (generation === this.generation) this.error = (error as Error).message
    })
  }
  markRead(): Promise<void> {
    // 隐藏期间照常同步，恢复展示后再按当前窗口计算水位。
    if (!this.historyVisible) {
      this.deferredRead = true
      return Promise.resolve()
    }
    if (document.visibilityState !== 'visible' || !this.selected || !this.history.records.length)
      return Promise.resolve()
    let last: Message | undefined
    for (let index = this.history.records.length - 1; index >= 0; index--) {
      const message = this.history.records[index]!
      if (message.sender_uid === this.uid || message.msg_type === 11 || message.status !== 0)
        continue
      last = message
      break
    }
    if (!last) return Promise.resolve()
    const read_seq = last.msg_seq
    const context = this.context()
    if (BigInt(this.readWatermarks[context.conv_id] || 0) >= BigInt(read_seq))
      return Promise.resolve()
    const queued = this.readTargets.get(context.conv_id)
    if (!queued || BigInt(queued.read_seq) < BigInt(read_seq))
      this.readTargets.set(context.conv_id, { ...context, read_seq })
    if (this.readReporting) return this.readReporting
    const generation = this.generation
    this.readReporting = this.flushReadReceipts(generation).finally(() => {
      if (generation === this.generation) this.readReporting = null
    })
    return this.readReporting
  }
  private async flushReadReceipts(generation: number) {
    // Coalesce a burst into the highest viewed SEQ per conversation; serialize in-flight reports.
    await new Promise((resolve) => setTimeout(resolve, readReceiptCoalesceMs))
    while (generation === this.generation && this.readTargets.size) {
      const [id, target] = this.readTargets.entries().next().value!
      this.readTargets.delete(id)
      if (document.visibilityState !== 'visible') continue
      if (BigInt(this.readWatermarks[id] || 0) >= BigInt(target.read_seq)) continue
      await this.command('api/msg/mark_read', { ...target, request_uuid: crypto.randomUUID() })
      if (generation !== this.generation) return
      if (BigInt(this.readWatermarks[id] || 0) < BigInt(target.read_seq))
        this.readWatermarks[id] = target.read_seq
    }
  }
  private applyReadReceipt(id: string, seq: string) {
    const generation = this.generation
    // Persist the watermark independently of whether the row is already visible.
    void markChatCacheRead(this.uid, id, seq, this.cacheOwner).catch((error) => {
      if (generation === this.generation) this.error = (error as Error).message
    })
    const advanced = BigInt(this.confirmedReadWatermarks[id] || 0) < BigInt(seq)
    if (advanced) this.confirmedReadWatermarks[id] = seq
    if (BigInt(this.readWatermarks[id] || 0) < BigInt(seq)) this.readWatermarks[id] = seq
    const item = this.conversations.find((item) => item.conversation.conv_id === id)
    if (!item?.last || BigInt(item.last.msg_seq) > BigInt(seq)) {
      // 部分已读无法用 SEQ 差值推算剩余条数。详情在途时也要在其完成后取最新值。
      if (advanced && (item?.last || this.conversationLoading || this.conversationRefreshing))
        this.refreshAfterPush(id)
      return
    }
    if (advanced && (this.conversationLoading || this.conversationRefreshing))
      this.readsCoveringLocalPreview.add(id)
    const unread = BigInt(this.unread || 0) - BigInt(item.unread_count || 0)
    item.unread_count = 0
    this.alerts.update(item)
    this.unread = String(unread > 0n ? unread : 0n)
  }
  private refreshAfterPush(id: string) {
    const generation = this.generation
    void this.refreshConversations([id]).catch((error) => {
      if (generation === this.generation) this.error = error.message
    })
  }
  private duplicateEvent(message: Message, requestID = ''): boolean {
    const key = `${message.conv_id}:${message.msg_seq}:${message.change_seq}:${message.msg_type}:${requestID}`
    if (this.receivedEvents.has(key)) return true
    this.receivedEvents.add(key)
    if (this.receivedEvents.size > receivedEventLimit)
      this.receivedEvents.delete(this.receivedEvents.values().next().value!)
    return false
  }
  receiveEvent(event: EventNotice) {
    const generation = this.generation
    if (this.cacheReady) {
      void this.cacheReady.then(() => {
        if (generation === this.generation) this.receiveEvent(event)
      })
      return
    }
    const key = `event:${event.id}`
    if (this.receivedEvents.has(key)) return
    this.receivedEvents.add(key)
    if (this.receivedEvents.size > receivedEventLimit)
      this.receivedEvents.delete(this.receivedEvents.values().next().value!)
    if (event.kind === 'wallet_changed') {
      if (event.uid === this.uid) fundingChanged.value++
    } else if (event.kind === 'direct_read') {
      if (event.uid !== this.uid) this.applyPeerRead(event.conv_id, event.read_seq)
    } else if (event.kind === 'batch_forward_completed') {
      if (this.batchForwardRefresh) clearTimeout(this.batchForwardRefresh)
      this.batchForwardRefresh = setTimeout(() => {
        this.batchForwardRefresh = null
        if (generation !== this.generation) return
        void this.loadConversations().catch((error) => {
          if (generation === this.generation) this.error = (error as Error).message
        })
      }, batchForwardRefreshDelayMs)
    } else if (event.kind === 'friend_request') {
      if (event.receiver_uid === this.uid) void notifications.changed('friend')
    } else if (event.kind === 'group_request') void notifications.changed('group')
    else if (event.member_uid === this.uid) {
      const item =
        this.selected?.conversation.conv_id === event.conv_id
          ? this.selected
          : this.conversations.find((row) => row.conversation.conv_id === event.conv_id)
      if (
        item?.settings?.member_status === GroupMemberStatus.Active &&
        BigInt(item.conversation.member_ver || 0) > BigInt(event.member_ver)
      )
        return
      if (BigInt(this.removedGroups[event.conv_id] || 0) >= BigInt(event.member_ver)) return
      this.removedGroups[event.conv_id] = event.member_ver
      void this.messageRepository?.reset(event.conv_id, true).catch((error) => {
        if (generation === this.generation) this.error = error.message
      })
      if (item) {
        item.settings.member_status = GroupMemberStatus.Removed
        item.conversation.member_ver = event.member_ver
        void this.persistConversations([item]).catch((error) => {
          if (generation === this.generation) this.error = error.message
        })
      }
      if (this.selected?.conversation.conv_id === event.conv_id) {
        ++this.history.generation
        this.readTargets.delete(event.conv_id)
        this.history.loading = this.history.more = false
        this.error = '你已被移出该群，无法编辑或发送消息'
      }
      for (const pending of this.pending)
        if (pending.conv_id === event.conv_id && pending.state !== 'accepted') {
          pending.state = 'failed'
          pending.error = '你已被移出该群，无法发送消息'
        }
      void api
        .call('api/group/self_detail', { conv_id: event.conv_id })
        .then((member) => {
          if (
            generation !== this.generation ||
            member.member_status !== GroupMemberStatus.Active ||
            BigInt(member.member_ver || 0) <=
              BigInt(this.removedGroups[event.conv_id] || event.member_ver)
          )
            return
          delete this.removedGroups[event.conv_id]
          if (item) item.settings.member_status = GroupMemberStatus.Active
          this.refreshAfterPush(event.conv_id)
        })
        .catch(() => {
          /* Removed users cannot read current membership. */
        })
      void this.loadSocial().catch((error) => {
        if (generation === this.generation) this.error = error.message
      })
    }
  }
  receive(message: Message) {
    const generation = this.generation
    if (this.cacheReady) {
      void this.cacheReady.then(() => {
        if (generation === this.generation) this.receive(message)
      })
      return
    }
    let requestID = ''
    if (message.msg_type === 11 && !isRelationTip(message)) {
      const tip = bodyOf(message)
      requestID = String(tip.request_uuid || '')
      if (tip.operation === 1 && !tip.code) {
        this.applyReadReceipt(message.conv_id, String(tip.read_seq || tip.ref_seq || '0'))
        return
      }
    }
    if (this.duplicateEvent(message, requestID)) return
    if (
      isRelationTip(message) &&
      bodyOf(message).operation === pb_msg.MsgOperation.MSG_OPERATION_FRIEND_ESTABLISHED
    )
      void this.loadSocial().catch((error) => {
        if (generation === this.generation) this.error = error.message
      })
    this.refreshAfterPush(message.conv_id)
    this.refreshMessageConversation(message.conv_id, message.conv_type)
  }
  private refreshMessageConversation(convID: string, convType: number) {
    const running = this.messageNotifications.get(convID)
    if (running) {
      running.again = true
      return
    }
    const generation = this.generation
    const work = { again: true, promise: Promise.resolve() }
    work.promise = Promise.resolve().then(async () => {
      try {
        do {
          // Fixed windows bound notification frequency without waiting for quiet.
          await new Promise<void>((resolve) =>
            setTimeout(resolve, messageLimits.notificationBatchMs),
          )
          if (generation !== this.generation) return
          work.again = false
          await this.resumeMessageServices(async () => {
            const state = await this.messageRepository?.state(convID)
            if (generation !== this.generation || !state || !this.messageSync) return
            if (this.selected?.conversation.conv_id === convID)
              await this.refreshHistory(this.history.generation)
            else await this.messageSync.request(convID, convType)
          })
        } while (work.again && generation === this.generation)
      } finally {
        if (this.messageNotifications.get(convID) === work) this.messageNotifications.delete(convID)
      }
    })
    this.messageNotifications.set(convID, work)
    void work.promise.catch((error) => {
      if (generation === this.generation) this.error = error.message
    })
  }

  reconcile(items: Message[]) {
    const confirmed = new Set(items.map((m) => m.cli_msg_id))
    this.pending = this.pending.filter((p) => !confirmed.has(p.id))
  }
  async send(
    text: string,
    msg_type = 1,
    body = JSON.stringify({ content: text }),
    reply_seq?: string,
    visible_uids?: string[],
  ) {
    if (!this.selected || !this.canWrite()) return false
    const generation = this.generation
    const pending: PendingMessage = {
      id: crypto.randomUUID(),
      ...this.context(),
      text,
      body,
      msg_type,
      sent_ts: Date.now(),
      state: OutgoingState.Queued,
      reply_seq,
      visible_uids,
    }
    if (!this.outgoingCommands) throw new Error('发送队列尚未完成初始化')
    try {
      await this.outgoingCommands.submit(
        'api/msg/send',
        {
          conv_id: pending.conv_id,
          conv_type: pending.conv_type,
          cli_msg_id: pending.id,
          msg_type: pending.msg_type,
          body: pending.body,
          sent_ts: pending.sent_ts,
          reply_seq: pending.reply_seq,
          visible_uids: pending.visible_uids,
        },
        pending,
      )
    } catch (error) {
      if (generation !== this.generation) return false
      this.error = (error as Error).message
      return !!(await this.messageRepository?.findOutgoing(pending.id))
    }
    return true
  }
  async transmit(id: string) {
    if (!this.outgoingCommands) return
    try {
      await this.outgoingCommands.retry(id)
    } catch (error) {
      this.error = (error as Error).message
    }
  }
  private refreshHistory(generation: number, recheckAccess = false): Promise<boolean> {
    const view = this.history.view
    const key = `${generation}:${view}`
    const running = this.historyRefreshes.get(key)
    if (running) {
      running.again = true
      running.recheck ||= recheckAccess
      return running.promise
    }
    const work = { again: true, recheck: recheckAccess, promise: Promise.resolve(false) }
    work.promise = Promise.resolve().then(async () => {
      try {
        let published = false
        do {
          work.again = false
          const recheck = work.recheck
          work.recheck = false
          if (!this.history.isCurrent(generation, view)) return false
          published = await this.refreshHistoryWindow(generation, recheck)
        } while (work.again && this.history.isCurrent(generation, view))
        return published
      } finally {
        if (this.historyRefreshes.get(key) === work) this.historyRefreshes.delete(key)
      }
    })
    this.historyRefreshes.set(key, work)
    return work.promise
  }
  private async refreshHistoryWindow(generation: number, recheckAccess = false): Promise<boolean> {
    if (!this.selected || !this.messageSync || !this.messageRepository) return false
    const id = this.selected.conversation.conv_id,
      type = this.selected.conversation.conv_type
    const view = this.history.view,
      following = this.history.following
    await this.messageSync.request(id, type, recheckAccess)
    if (generation !== this.history.generation) return false
    // Read receipts are independent of message changes and must recover even
    // when no new message event was committed.
    if (type === 1) {
      const page = await this.messageSync.history(id, type, { limit: 1, include_peer_read: true })
      if (generation !== this.history.generation) return false
      if (page.peer_read_seq != null) this.applyPeerRead(id, page.peer_read_seq)
    }
    const scope = { convID: id, convType: type, generation, view }
    if (following) {
      const connected = await this.messageSync.tail(
        id,
        type,
        this.history.range?.upper || '0',
        this.history.range?.lower || '0',
      )
      const page = await this.history.load(this.messageRepository, this.messageSync, {
        ...scope,
        limit: messageLimits.historyPageSize,
        preserveCurrent: connected,
      })
      if (!page) return false
    } else {
      const upper = this.history.range?.upper
      if (
        !(await this.history.refresh(this.messageRepository, this.messageSync, {
          ...scope,
          before: upper ? String(BigInt(upper) + 1n) : undefined,
          limit: Math.max(this.history.records.length, messageLimits.historyPageSize),
        }))
      )
        return false
    }
    await this.loadMessageProfiles(this.history.records)
    if (this.history.isCurrent(generation, view)) await this.markRead()
    return true
  }
  async sync(lists = true, retryConversationList = false) {
    if (!this.authenticated || this.syncing || document.visibilityState === 'hidden') return
    this.syncing = true
    const generation = this.history.generation
    const accountGeneration = this.generation
    let syncingHistory = false
    let recoveredLists = false
    let automaticListBlocked = false
    try {
      if (this.loading) return
      await this.resumeMessageServices(async () => {
        if (lists) {
          await this.loadSocial()
          if (accountGeneration !== this.generation) return
          if (!this.automaticConversationListRetriesExhausted || retryConversationList)
            await this.loadConversations()
          await notifications.refreshAll()
          if (accountGeneration !== this.generation) return
        } else {
          recoveredLists =
            !this.activityCursor ||
            !this.syncToken ||
            !!this.conversationProgress ||
            Date.now() - this.lastConversationSyncAt >= conversationReconcileIntervalMs
          automaticListBlocked = this.automaticConversationListRetriesExhausted
          if (recoveredLists && !(automaticListBlocked && !this.activityCursor))
            await this.loadConversations()
          else await this.conversationLoading
          if (accountGeneration !== this.generation) return
        }
        if (
          this.selected &&
          generation === this.history.generation &&
          !this.removedGroups[this.selected.conversation.conv_id] &&
          this.selected.settings?.member_status !== GroupMemberStatus.Removed
        ) {
          syncingHistory = true
          if (!(await this.refreshHistory(generation, lists))) return
        }
        if (accountGeneration !== this.generation || generation !== this.history.generation) return
        await this.messageSync?.resume()
        if (
          !lists &&
          !recoveredLists &&
          !automaticListBlocked &&
          this.activityPollDue &&
          this.activityCursor &&
          accountGeneration === this.generation
        ) {
          for (;;) {
            if (!this.activityCursor || accountGeneration !== this.generation) return
            const pending =
              this.cacheClearing || this.conversationLoading || this.conversationRefreshing
            if (!pending) break
            await pending.catch(() => {})
          }
          const polling = this.pollConversationActivity(accountGeneration)
          this.activityPolling = polling
          try {
            await polling
          } finally {
            if (this.activityPolling === polling) this.activityPolling = null
          }
        }
      })
      if (accountGeneration !== this.generation || generation !== this.history.generation) return
      this.lastSyncAt = Date.now()
      if (!this.activityCursor) this.lastActivityPollAt = this.lastSyncAt
      this.lastSynced = new Date().toLocaleTimeString('zh-CN')
      if (!this.automaticConversationListRetriesExhausted) this.error = ''
    } catch (error) {
      if (accountGeneration !== this.generation) return
      if (syncingHistory && generation !== this.history.generation) return
      if (
        syncingHistory &&
        error instanceof ApiError &&
        [2404, 2703, 3403, 3404, 4403, 4404].includes(error.code)
      ) {
        this.clearMessages()
      }
      this.error = (error as Error).message
    } finally {
      if (accountGeneration === this.generation) this.syncing = false
    }
  }
}
export const chat = reactive(new ChatStore())
api.onExpired = () => chat.reset()
