import { pb_history } from '../../src/api/contracts'
import { vi } from 'vitest'
import { indexedDB, IDBKeyRange } from 'fake-indexeddb'
import { markRaw } from 'vue'
import { api } from '../../src/api/client'
import { chat } from '../../src/stores/chat'
import { claimChatCache, openChatDatabase } from '../../src/models/chat-cache'
import { MessageRepository } from '../../src/models/message-repository'
import { MessageSyncService } from '../../src/models/message-sync'
import { OutgoingCommandService } from '../../src/models/outgoing-commands'
import type { Message, Conversation } from '../../src/models/chat'

vi.stubGlobal('indexedDB', indexedDB)
vi.stubGlobal('IDBKeyRange', IDBKeyRange)
let account = 100
export const message = (seq: string, body = 'hello') =>
  ({
    conv_id: '90',
    conv_type: 2,
    msg_seq: seq,
    change_seq: seq,
    srv_msg_id: seq,
    cli_msg_id: null,
    sender_uid: '42',
    receiver_uid: '7',
    sender_name: 'test',
    msg_type: 1,
    status: 0,
    body: JSON.stringify({ content: body }),
    srv_ts: 1700000000000,
    sent_ts: 1700000000000,
    ref_seq: '0',
  }) as Message
export const conversation = (id = '90', type = 2) =>
  ({
    conversation: { conv_id: id, conv_type: type, clear_seq: '0' },
    settings: { clear_seq: '0', min_visible_seq: '0' },
    unread_count: 0,
  }) as Conversation
export class MessageServer {
  rows: Message[] = [message('7'), message('9')]
  event = 1
  peer = '0'
  commands = new Map<
    string,
    {
      state: pb_history.CommandResultState
      msg_seq: string
      srv_msg_id: string
      result_code: number
      result_msg: string
    }
  >()
  sent: string[] = []
  get position() {
    return {
      server_epoch: 'test',
      access_fingerprint: 'access',
      observed_event_seq: String(this.event),
      history_lower_seq: '0',
      current_msg_seq: this.rows.reduce(
        (max, row) => (BigInt(row.msg_seq) > BigInt(max) ? row.msg_seq : max),
        '0',
      ),
    }
  }
  async call(endpoint: string, request: any = {}): Promise<any> {
    if (endpoint === 'api/history/list') {
      const forward = request.direction === 'forward'
      const anchor = String(
        request.cursor?.startsWith('page:')
          ? request.cursor.slice('page:'.length)
          : request.seq || '0',
      )
      const upper =
        !forward && anchor !== '0' ? String(BigInt(anchor) - 1n) : this.position.current_msg_seq
      const candidates = this.rows
        .filter(
          (row) =>
            row.conv_id === request.conv_id &&
            (anchor === '0' ||
              (forward
                ? BigInt(row.msg_seq) > BigInt(anchor)
                : BigInt(row.msg_seq) < BigInt(anchor))),
        )
        .sort((a, b) => (BigInt(a.msg_seq) < BigInt(b.msg_seq) ? -1 : 1) * (forward ? 1 : -1))
      const items = candidates.slice(0, request.limit || 100),
        has_more = candidates.length > items.length
      const next_seq = items.at(-1)?.msg_seq || '0'
      return {
        items,
        next_seq,
        has_more,
        next_cursor: has_more ? `page:${next_seq}` : '',
        sync_token: anchor === '0' && !forward ? `b${this.event}` : '',
        position: this.position,
        covered_range: has_more
          ? {
              lower_seq: forward ? String(BigInt(anchor) + 1n) : next_seq,
              upper_seq: forward ? next_seq : upper,
            }
          : {
              lower_seq: forward ? String(BigInt(anchor) + 1n) : '1',
              upper_seq: upper,
            },
        peer_read_seq: request.include_peer_read ? this.peer : undefined,
      }
    }
    if (endpoint === 'api/history/sync')
      return {
        position: this.position,
        items: this.rows.map((row) => ({
          msg_seq: row.msg_seq,
          availability: pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE,
          message: row,
        })),
        has_more: false,
        next_cursor: '',
        sync_token: `b${this.event}`,
      }
    if (endpoint === 'api/history/batch_get')
      return {
        position: this.position,
        items: request.seqs.map((seq: string) => ({
          msg_seq: seq,
          availability: this.rows.some((row) => row.msg_seq === seq)
            ? pb_history.MessageAvailability.MESSAGE_AVAILABILITY_VISIBLE
            : pb_history.MessageAvailability.MESSAGE_AVAILABILITY_UNAVAILABLE,
          message: this.rows.find((row) => row.msg_seq === seq),
        })),
      }
    if (endpoint === 'api/history/result')
      return {
        server_epoch: 'test',
        ...(this.commands.get(request.request_uuid) || {
          state: pb_history.CommandResultState.COMMAND_RESULT_UNKNOWN,
          msg_seq: '0',
          srv_msg_id: '0',
          result_code: 0,
          result_msg: '',
        }),
      }
    if (endpoint.startsWith('api/msg/')) {
      this.sent.push(request.cli_msg_id || request.request_uuid)
      return { accepted: true, request_uuid: this.sent.at(-1) }
    }
    if (endpoint === 'api/conversation/list') {
      return { items: [], next_cursor: '0:0', latest_cursor: '0:0', has_more: false }
    }
    if (endpoint === 'api/conversation/details') {
      return { items: request.conv_ids.map((id: string) => conversation(id)), removed_ids: [] }
    }
    if (endpoint === 'api/user/detail') return { uid: request.target_uid || '42', nickname: 'test' }
    return {
      items: [],
      has_more: false,
      changed_ids: [],
      removed_ids: [],
      sync_token: 'lists',
      server_epoch: 'test',
    }
  }
}
export async function setupMessages(server = new MessageServer()) {
  const uid = '42'
  const db = await openChatDatabase()
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(
      [
        'accounts',
        'friends',
        'groups',
        'conversations',
        'messageStates',
        'messages',
        'messageHoles',
        'outgoing',
        'drafts',
      ],
      'readwrite',
    )
    for (const name of [
      'accounts',
      'friends',
      'groups',
      'conversations',
      'messageStates',
      'messages',
      'messageHoles',
      'outgoing',
      'drafts',
    ])
      tx.objectStore(name).clear()
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error)
  })
  account++
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid, session_id: '1' } as never)
  const owner = await claimChatCache(uid)
  const repository = markRaw(new MessageRepository(uid, owner))
  await repository.verifyEpoch('test')
  const request = vi
    .spyOn(api, 'call')
    .mockImplementation(((endpoint: string, req: any) =>
      server.call(endpoint, req)) as typeof api.call)
  const sync = markRaw(new MessageSyncService(api, repository, 'test', () => {}))
  const outgoing = markRaw(new OutgoingCommandService(api, repository, sync, 'test', () => {}))
  Object.assign(chat, {
    cacheOwner: owner,
    messageRepository: repository,
    messageSync: sync,
    outgoingCommands: outgoing,
  })
  chat.authenticated = true
  chat.profile = { uid } as never
  chat.profiles['42'] = { uid: '42' } as never
  chat.selected = conversation()
  return { repository, sync, outgoing, server, request, uid }
}
