import type { dto_friend, dto_group } from '../api/contracts'
import type { Conversation } from './chat'

export interface ListCursor {
  stateId: string
  ver: string
}
export interface ConversationSyncProgress {
  cursor: string
  token: string
  full: boolean
  generation: string
}
export interface ChatCacheMetadata {
  hasMessageStates?: boolean
  messageEpoch?: string
  cacheOwner?: string
  friendCursor?: ListCursor
  groupCursor?: ListCursor
  syncToken: string
  activityCursor?: string
  unread: string
  conversationProgress?: ConversationSyncProgress | null
}
export interface ChatCache extends ChatCacheMetadata {
  conversationSeen?: string[]
  conversationReads?: Record<string, string>
  friends: dto_friend.Friend[]
  groups: dto_group.Conversation[]
  conversations: Conversation[]
}
type ListKind = 'friends' | 'groups' | 'conversations'
type ListItem = dto_friend.Friend | dto_group.Conversation | Conversation
export interface ChatCachePage {
  owner?: string
  kind: ListKind
  items: ListItem[]
  removed?: string[]
  metadata?: Partial<Omit<ChatCacheMetadata, 'cacheOwner'>>
  generation?: string
  completeFull?: boolean
}
interface StoredRow {
  uid: string
  id: string
  item?: ListItem
  readSeq?: string
  generation?: string
}
const kinds: ListKind[] = ['friends', 'groups', 'conversations']
let database: Promise<IDBDatabase> | undefined
const plain = <T>(value: T): T => JSON.parse(JSON.stringify(value)) as T
function rowID(kind: ListKind, item: ListItem): string {
  if (kind === 'friends') return (item as dto_friend.Friend).friend_uid
  if (kind === 'groups') return (item as dto_group.Conversation).conv_id
  return (item as Conversation).conversation.conv_id
}
export function openChatDatabase(): Promise<IDBDatabase> {
  return (database ||= new Promise((resolve, reject) => {
    const request = indexedDB.open('chatly.lists.v1', 3)
    request.onupgradeneeded = () => {
      const db = request.result
      if (!db.objectStoreNames.contains('accounts')) db.createObjectStore('accounts')
      for (const kind of kinds) {
        if (db.objectStoreNames.contains(kind)) continue
        const store = db.createObjectStore(kind, { keyPath: ['uid', 'id'] })
        store.createIndex('uid', 'uid')
      }
      for (const name of ['messageStates', 'messages', 'messageHoles', 'outgoing', 'drafts']) {
        if (db.objectStoreNames.contains(name)) continue
        const store = db.createObjectStore(name, { keyPath: 'key' })
        store.createIndex('account', 'uid')
        store.createIndex('conversation', ['uid', 'convID'])
      }
    }
    request.onsuccess = () => {
      request.result.onversionchange = () => {
        request.result.close()
        database = undefined
      }
      resolve(request.result)
    }
    request.onerror = () => {
      database = undefined
      reject(request.error)
    }
  }))
}
export class ChatCacheSupersededError extends Error {
  constructor() {
    super('列表已由其他窗口接管，请刷新当前页面')
  }
}

// A new window takes ownership atomically. Every subsequent mutation checks this
// token in its own transaction; an in-flight older window cannot commit late pages.
export async function claimChatCache(uid: string): Promise<string> {
  const owner = crypto.randomUUID()
  await mutateCache(
    uid,
    [],
    undefined,
    (tx, metadata) => {
      tx.objectStore('accounts').put({ ...metadata, cacheOwner: owner }, uid)
    },
    true,
  )
  return owner
}

async function mutateCache(
  uid: string,
  kinds: string[],
  owner: string | undefined,
  update: (tx: IDBTransaction, metadata: ChatCacheMetadata) => void,
  claim = false,
): Promise<void> {
  if (!uid || typeof indexedDB === 'undefined') return
  const db = await openChatDatabase()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(['accounts', ...kinds], 'readwrite')
    let failure: unknown
    tx.oncomplete = () => resolve()
    tx.onerror = tx.onabort = () => reject(failure || tx.error)
    const request = tx.objectStore('accounts').get(uid)
    request.onsuccess = () => {
      const metadata: ChatCacheMetadata = { syncToken: '', unread: '0', ...request.result }
      // Unowned writes are only allowed before an account has ever been claimed.
      if (!claim && owner !== metadata.cacheOwner) {
        failure = new ChatCacheSupersededError()
        tx.abort()
        return
      }
      try {
        update(tx, metadata)
      } catch (error) {
        failure = error
        tx.abort()
      }
    }
  })
}

export async function readChatCache(uid: string, owner?: string): Promise<ChatCache | undefined> {
  if (!uid || typeof indexedDB === 'undefined') return undefined
  const db = await openChatDatabase()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(['accounts', ...kinds])
    const metadata = tx.objectStore('accounts').get(uid)
    const rows = kinds.map((kind) => tx.objectStore(kind).index('uid').getAll(uid))
    tx.oncomplete = () => {
      if (owner && metadata.result?.cacheOwner !== owner) {
        reject(new ChatCacheSupersededError())
        return
      }
      if (!metadata.result) {
        resolve(undefined)
        return
      }
      const conversations = rows[2]!.result as StoredRow[]
      resolve({
        ...metadata.result,
        unread: conversations
          .reduce(
            (total, row) =>
              total + BigInt((row.item as Conversation | undefined)?.unread_count || 0),
            0n,
          )
          .toString(),
        conversationSeen: conversations
          .filter(
            (row) =>
              row.item &&
              row.generation &&
              row.generation === metadata.result.conversationProgress?.generation,
          )
          .map((row) => row.id),
        conversationReads: Object.fromEntries(
          conversations.filter((row) => row.readSeq).map((row) => [row.id, row.readSeq!]),
        ),
        friends: (rows[0]!.result as StoredRow[]).map((row) => row.item).filter(Boolean),
        groups: (rows[1]!.result as StoredRow[]).map((row) => row.item).filter(Boolean),
        conversations: conversations.map((row) => row.item).filter(Boolean),
      } as ChatCache)
    }
    tx.onerror = tx.onabort = () => reject(tx.error)
  })
}

function applyReadSequence(item: ListItem | undefined, seq?: string) {
  if (!item || !('conversation' in item) || !seq) return
  if (item.last && BigInt(item.last.msg_seq) <= BigInt(seq)) item.unread_count = 0
}

// Only this batch is cloned/written. Records and their resume cursor commit atomically.
export async function writeChatCachePage(uid: string, value: ChatCachePage): Promise<void> {
  const page = plain(value)
  await mutateCache(
    uid,
    page.kind === 'conversations' ? [page.kind, 'messageStates'] : [page.kind],
    page.owner,
    (tx, metadata) => {
      tx.objectStore('accounts').put({ ...metadata, ...page.metadata }, uid)
      const store = tx.objectStore(page.kind)
      if (page.kind === 'conversations') {
        const states = tx.objectStore('messageStates')
        for (const id of [
          ...page.items.map((item) => rowID(page.kind, item)),
          ...(page.removed || []),
        ]) {
          const request = states.get([uid, id])
          request.onsuccess = () => {
            const state = request.result
            if (!state) return
            state.syncRequested++
            if (state.status === 'forbidden' && !page.removed?.includes(id))
              state.needsAccessCheck = true
            if (page.removed?.includes(id)) {
              state.requestGeneration++
              state.needsAccessCheck = true
            }
            states.put(state)
          }
        }
      }
      const finish = () => {
        for (const id of page.removed || []) store.delete([uid, id])
        if (page.completeFull) {
          const scan = store.index('uid').openCursor(IDBKeyRange.only(uid))
          scan.onsuccess = () => {
            const cursor = scan.result
            if (!cursor) return
            if ((cursor.value as StoredRow).generation !== page.generation) cursor.delete()
            cursor.continue()
          }
        }
      }
      let remaining = page.items.length
      if (!remaining) finish()
      for (const item of page.items) {
        const id = rowID(page.kind, item)
        const previous = store.get([uid, id])
        previous.onsuccess = () => {
          const old = previous.result as StoredRow | undefined
          if (page.kind === 'conversations') applyReadSequence(item, old?.readSeq)
          store.put({
            uid,
            id,
            item,
            readSeq: old?.readSeq,
            generation: page.generation ?? old?.generation,
          })
          if (--remaining === 0) finish()
        }
      }
    },
  )
}

// Store a confirmed read even if its conversation has not been imported yet.
// Reading the old row and merging the watermark in the same transaction makes
// receipt-first and page-first commit orders equivalent.
export async function markChatCacheRead(
  uid: string,
  id: string,
  seq: string,
  owner?: string,
): Promise<void> {
  await mutateCache(uid, ['conversations'], owner, (tx, metadata) => {
    tx.objectStore('accounts').put(metadata, uid)
    const store = tx.objectStore('conversations')
    const request = store.get([uid, id])
    request.onsuccess = () => {
      const old = request.result as StoredRow | undefined
      const readSeq = String(BigInt(old?.readSeq || 0) > BigInt(seq) ? old!.readSeq : seq)
      const row: StoredRow = { ...old, uid, id, readSeq }
      applyReadSequence(row.item, readSeq)
      store.put(row)
    }
  })
}

export async function deleteChatCache(uid: string, owner?: string): Promise<void> {
  if (!uid) throw new Error('缺少当前账号，无法清除列表缓存')
  await mutateCache(uid, kinds, owner, (tx, metadata) => {
    // Retain ownership so late writes from another window stay rejected after clearing.
    if (owner)
      tx.objectStore('accounts').put(
        {
          cacheOwner: owner,
          messageEpoch: metadata.messageEpoch,
          hasMessageStates: metadata.hasMessageStates,
          syncToken: '',
          activityCursor: '',
          unread: '0',
        },
        uid,
      )
    else tx.objectStore('accounts').delete(uid)
    for (const kind of kinds) {
      const scan = tx.objectStore(kind).index('uid').openCursor(IDBKeyRange.only(uid))
      scan.onsuccess = () => {
        const cursor = scan.result
        if (cursor) {
          cursor.delete()
          cursor.continue()
        }
      }
    }
  })
}
