import { pb_history, pb_msg } from '../src/api/contracts'
// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { setupMessages, message, conversation } from './helpers/message-fixture'
import { claimChatCache, readChatCache } from '../src/models/chat-cache'
import { MessageRepository } from '../src/models/message-repository'
import { OutgoingState, MessageSyncResultCode } from '../src/models/message-policy'
import { api, ApiError } from '../src/api/client'
import { OutgoingCommandService } from '../src/models/outgoing-commands'
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})

it('looks up one outgoing command by account and UUID without scanning the whole queue', async () => {
  const { repository, outgoing } = await setupMessages()
  expect(await repository.findOutgoing('missing')).toBeUndefined()
  const scan = vi.spyOn(repository, 'outgoing')
  const id = crypto.randomUUID()
  await outgoing.submit('api/msg/send', {
    conv_id: '90',
    conv_type: 2,
    cli_msg_id: id,
    msg_type: 1,
    body: '{"content":"one command"}',
  })
  expect(scan).not.toHaveBeenCalled()
  expect(await repository.findOutgoing(id)).toMatchObject({
    key: [repository.uid, id],
    state: OutgoingState.Accepted,
  })
  const saved = (await repository.findOutgoing(id))!
  const otherUID = '43'
  const other = new MessageRepository(otherUID, await claimChatCache(otherUID))
  await other.saveOutgoing(
    { ...saved, key: [otherUID, id], uid: otherUID, state: OutgoingState.Queued },
    2,
  )
  expect((await other.findOutgoing(id))?.state).toBe(OutgoingState.Queued)
  expect((await repository.findOutgoing(id))?.state).toBe(OutgoingState.Accepted)
})

it('removes friendship-loss rejections after the friend relation returns', async () => {
  const { repository, server, request, uid } = await setupMessages()
  const rejectedID = crypto.randomUUID()
  const unrelatedID = crypto.randomUUID()
  const unsettledID = crypto.randomUUID()
  const lostFriendReason = '你与对方已不是好友，请重新添加好友后再发送'
  for (const [id, state, error] of [
    [rejectedID, OutgoingState.Failed, lostFriendReason],
    [unrelatedID, OutgoingState.Failed, '消息正文无效'],
    [unsettledID, OutgoingState.NeedsConfirmation, lostFriendReason],
  ] as const) {
    const pending = {
      id,
      conv_id: '90',
      conv_type: 1,
      text: id,
      body: JSON.stringify({ content: id }),
      msg_type: 1,
      sent_ts: Date.now(),
      state,
      error,
    }
    await repository.saveOutgoing(
      {
        key: [uid, id],
        uid,
        convID: '90',
        operation: 'send',
        epoch: 'test',
        request: { conv_id: '90', conv_type: 1, cli_msg_id: id },
        nextRetry: 0,
        attempts: 1,
        state,
        pending,
      },
      1,
    )
    chat.pending.push(pending)
  }
  let restored = false
  request.mockImplementation(async (endpoint, params) => {
    if (endpoint === 'api/friend/list')
      return {
        items: [
          {
            friend_uid: '7',
            conv_id: '90',
            deleted_ts: restored ? 0 : 1,
            ver: restored ? '2' : '1',
          },
        ],
        state_id: 'friends',
        ver: restored ? '2' : '1',
        has_more: false,
      } as never
    if (endpoint === 'api/group/list')
      return { items: [], groups: [], state_id: 'groups', ver: '1', has_more: false } as never
    return server.call(endpoint, params)
  })

  await chat.loadSocial()
  expect(chat.pending).toHaveLength(3)
  expect(await repository.findOutgoing(rejectedID)).toBeDefined()
  chat.pending = []
  await (chat as any).restorePending()
  expect(chat.pending).toHaveLength(3)

  restored = true
  vi.spyOn(chat as any, 'refreshAfterPush').mockImplementation(() => {})
  vi.spyOn(chat as any, 'resumeMessageServices').mockResolvedValue(undefined)
  chat.receive({
    ...message('10'),
    conv_type: 1,
    msg_type: pb_msg.MsgType.MSG_TYPE_OPERATION_TIP,
    body: JSON.stringify({
      operation: pb_msg.MsgOperation.MSG_OPERATION_FRIEND_ESTABLISHED,
      relation_tip: { actor: { uid: '7' }, members: [{ uid }] },
    }),
  })
  await vi.waitFor(() =>
    expect(new Set(chat.pending.map((item) => item.id))).toEqual(new Set([unrelatedID, unsettledID])),
  )
  expect(await repository.findOutgoing(rejectedID)).toBeUndefined()
  expect(await repository.findOutgoing(unrelatedID)).toBeDefined()
  expect(await repository.findOutgoing(unsettledID)).toBeDefined()
})

it('stops before dispatch after preparation and preserves the original command for recovery', async () => {
  const { repository, sync, server, request } = await setupMessages()
  const update = repository.updateOutgoing.bind(repository)
  let sendingPersisted = false
  vi.spyOn(repository, 'updateOutgoing').mockImplementation(async (command) => {
    await update(command)
    sendingPersisted = command.state === OutgoingState.Sending
  })
  const service = new OutgoingCommandService(api, repository, sync, 'test', () => {
    if (sendingPersisted) {
      // Stop in the continuation between preparing the command and dispatching it.
      queueMicrotask(() => queueMicrotask(() => service.stop()))
    }
  })
  const id = crypto.randomUUID()
  await expect(
    service.submit('api/msg/send', {
      conv_id: '90',
      conv_type: 2,
      cli_msg_id: id,
      msg_type: 1,
      body: '{"content":"cancelled before dispatch"}',
    }),
  ).rejects.toThrow('发送任务已停止')
  expect(request.mock.calls.some(([endpoint]) => endpoint === 'api/msg/send')).toBe(false)
  expect(server.sent).toEqual([])
  const [saved] = await repository.outgoing()
  expect(saved?.key[1]).toBe(id)
  expect(saved?.state).toBe(OutgoingState.Sending)
  expect(saved?.attempts).toBe(1)
  expect(saved?.deadline).toBeDefined()

  const recovered = new OutgoingCommandService(
    api,
    repository,
    sync,
    'test',
    () => {},
    () => saved!.nextRetry + 1,
  )
  await recovered.retry(id)
  expect(server.sent).toEqual([id])
  const [retried] = await repository.outgoing()
  expect(retried?.state).toBe(OutgoingState.Accepted)
  expect(retried?.key[1]).toBe(id)
  expect(retried?.deadline).toBe(saved!.deadline)
})

it('keeps an in-flight response from updating storage after the sender stops', async () => {
  const { repository, sync, request, server } = await setupMessages()
  let finish!: () => void
  const gate = new Promise<void>((resolve) => {
    finish = resolve
  })
  request.mockImplementation(async (endpoint, req) => {
    const response = await server.call(endpoint, req)
    if (endpoint === 'api/msg/send') await gate
    return response
  })
  const service = new OutgoingCommandService(api, repository, sync, 'test', () => {})
  const id = crypto.randomUUID()
  const submitting = service.submit('api/msg/send', {
    conv_id: '90',
    conv_type: 2,
    cli_msg_id: id,
    msg_type: 1,
    body: '{"content":"already dispatched"}',
  })
  try {
    await vi.waitFor(() => expect(server.sent).toEqual([id]))
    service.stop()
  } finally {
    finish()
  }
  await expect(submitting).resolves.toMatchObject({ accepted: true, request_uuid: id })
  const [saved] = await repository.outgoing()
  expect(saved?.state).toBe(OutgoingState.Sending)
  expect(saved?.attempts).toBe(1)
  expect(server.sent).toEqual([id])
})

it('rejects new commands for a forbidden conversation and retains its older queued command', async () => {
  const { repository, outgoing, request, server } = await setupMessages()
  const id = crypto.randomUUID()
  const command = {
    conv_id: '90',
    conv_type: 2,
    cli_msg_id: id,
    msg_type: 1,
    body: '{"content":"queued before permission loss"}',
  }
  request.mockRejectedValueOnce(new TypeError('offline'))
  await expect(outgoing.submit('api/msg/send', command)).rejects.toThrow('offline')
  await repository.reset('90', true)
  request.mockClear()
  await expect(
    outgoing.submit('api/msg/send', { ...command, cli_msg_id: crypto.randomUUID() }),
  ).rejects.toThrow('无权')
  expect((await repository.outgoing()).map((row) => row.key[1])).toEqual([id])
  await expect(outgoing.submit('api/msg/send', command)).resolves.toMatchObject({ accepted: false })
  expect(request).not.toHaveBeenCalled()
  expect((await repository.outgoing())[0]?.state).toBe(OutgoingState.Queued)
  await repository.reset('90')
  await outgoing.retry(id)
  expect(server.sent).toEqual([id])
})

it('restores pending messages by send time instead of IndexedDB UUID order', async () => {
  const { repository, uid } = await setupMessages()
  const oldest = 'ffffffff-ffff-4fff-8fff-ffffffffffff'
  const newest = '00000000-0000-4000-8000-000000000000'
  const sameTime = '11111111-1111-4111-8111-111111111111'
  for (const [id, sent_ts] of [
    [oldest, 1000],
    [newest, 2000],
    [sameTime, 2000],
  ] as const)
    await repository.saveOutgoing(
      {
        key: [uid, id],
        uid,
        convID: '90',
        operation: 'send',
        epoch: 'test',
        request: { conv_id: '90', conv_type: 2, cli_msg_id: id },
        state: OutgoingState.Failed,
        attempts: 1,
        nextRetry: 0,
        pending: {
          id,
          conv_id: '90',
          conv_type: 2,
          msg_type: 1,
          text: id,
          body: JSON.stringify({ content: id }),
          sent_ts,
          state: OutgoingState.Failed,
        },
      },
      2,
    )
  for (let restart = 0; restart < 2; restart++) {
    await chat.start()
    expect(chat.pending.map((pending) => pending.id)).toEqual([oldest, newest, sameTime])
    chat.reset()
  }
})

it('recovers a command result when a different conversation cannot synchronize', async () => {
  const { repository, server, request, outgoing } = await setupMessages()
  const id = crypto.randomUUID()
  await outgoing.submit('api/msg/send', {
    conv_id: '90',
    conv_type: 2,
    cli_msg_id: id,
    msg_type: 1,
    body: '{"content":"hello"}',
  })
  server.commands.set(id, {
    state: pb_history.CommandResultState.COMMAND_RESULT_COMMITTED,
    msg_seq: '9',
    srv_msg_id: '9',
    result_code: 0,
    result_msg: '',
  })
  await repository.request('91', 2)
  request.mockImplementation(async (endpoint, req: any) => {
    if (endpoint.startsWith('api/history/') && req?.conv_id === '91')
      throw new Error('conversation 91 read failed')
    return server.call(endpoint, req)
  })
  chat.selected = null
  await chat.sync(false)
  expect((await repository.outgoing()).find((c) => c.key[1] === id)?.state).toBe('committed')
  expect(chat.error).toBe('conversation 91 read failed')
})

it('recovers a command result despite a failed current-window refresh', async () => {
  const { repository, server, request, outgoing } = await setupMessages()
  const id = crypto.randomUUID()
  await outgoing.submit('api/msg/send', {
    conv_id: '90',
    conv_type: 2,
    cli_msg_id: id,
    msg_type: 1,
    body: '{"content":"hello"}',
  })
  server.commands.set(id, {
    state: pb_history.CommandResultState.COMMAND_RESULT_COMMITTED,
    msg_seq: '9',
    srv_msg_id: '9',
    result_code: 0,
    result_msg: '',
  })
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/sync') throw new Error('window read failed')
    return server.call(endpoint, req)
  })
  await chat.sync(false)
  expect((await repository.outgoing()).find((c) => c.key[1] === id)?.state).toBe('committed')
  expect(chat.error).toBe('window read failed')
})

it('stops command recovery after the shared owner detects an epoch change', async () => {
  const { repository, request, server } = await setupMessages()
  Object.assign(chat, { messageSync: null, outgoingCommands: null })
  chat.conversations = [conversation()]
  await chat.loadConversations()
  await chat.send('hello')
  chat.selected = null
  request.mockClear()
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/sync')
      throw new ApiError(MessageSyncResultCode.EpochChanged, 'epoch changed')
    return server.call(endpoint, req)
  })
  await chat.sync(false)
  expect(request.mock.calls.some(([endpoint]) => endpoint === 'api/history/result')).toBe(false)
  expect((await repository.outgoing())[0]?.state).toBe('accepted')
})
it('persists a send before submission and confirms it through its original command result', async () => {
  const { repository, server, outgoing } = await setupMessages()
  await chat.send('hello')
  const commands = await repository.outgoing()
  expect(commands).toHaveLength(1)
  const command = commands[0]!,
    id = command.key[1]!
  expect(command.state).toBe('accepted')
  expect(command.deadline).toBeGreaterThan(0)
  expect(server.sent).toEqual([id])
  server.rows.push({ ...message('20'), cli_msg_id: id })
  server.event++
  server.commands.set(id, {
    state: pb_history.CommandResultState.COMMAND_RESULT_COMMITTED,
    msg_seq: '20',
    srv_msg_id: '20',
    result_code: 0,
    result_msg: '',
  })
  await outgoing.resume()
  expect((await repository.outgoing())[0]?.state).toBe('committed')
  expect(server.sent).toEqual([id])
})
it('does not write websocket message bodies into the durable store', async () => {
  const { repository } = await setupMessages()
  await chat.loadHistory(true)
  chat.receive({ ...message('9', 'injected'), change_seq: '999' })
  await vi.waitFor(async () =>
    expect((await repository.messages('90')).at(-1)?.body).toBe(message('9').body),
  )
})
it('keeps pending outcomes attached to the original conversation after switching', async () => {
  const { repository, server, outgoing } = await setupMessages()
  await chat.send('hello')
  const id = (await repository.outgoing())[0]!.key[1]!
  chat.selected = conversation('91')
  server.commands.set(id, {
    state: pb_history.CommandResultState.COMMAND_RESULT_COMMITTED,
    msg_seq: '20',
    srv_msg_id: '20',
    result_code: 0,
    result_msg: '',
  })
  await outgoing.resume()
  expect((await repository.outgoing())[0]?.state).toBe('committed')
  expect(chat.selected?.conversation.conv_id).toBe('91')
})
it('reports repeated read receipts without scheduling message history', async () => {
  const { request } = await setupMessages()
  const receipt = {
    ...message('7'),
    msg_type: 11,
    body: JSON.stringify({ operation: 1, read_seq: '7' }),
  }
  chat.receive(receipt)
  chat.receive(receipt)
  expect(request.mock.calls.filter(([endpoint]) => endpoint === 'api/history/sync')).toHaveLength(0)
})

it.each(['result query', 'persisted outcome'])(
  'recovers an effective read watermark from %s without a websocket receipt',
  async (source) => {
    const { repository, server, uid } = await setupMessages()
    // Install through the production conversation-sync composition path.
    Object.assign(chat, { messageSync: null, outgoingCommands: null })
    chat.conversations = [conversation()]
    await chat.loadConversations()
    const row = { ...message('9'), sender_uid: '7', receiver_uid: uid }
    server.rows = [row]
    const item = { ...conversation(), last: row, unread_count: 1 }
    chat.conversations = [item]
    chat.selected = item
    chat.unread = '1'
    await chat.loadHistory(true)
    const command = (await repository.outgoing()).find((c) => c.operation === 'mark_read')!
    expect(command.state).toBe('accepted')
    server.commands.set(command.key[1]!, {
      state: pb_history.CommandResultState.COMMAND_RESULT_COMMITTED,
      msg_seq: '9',
      srv_msg_id: '0',
      result_code: 0,
      result_msg: '',
    })
    if (source === 'persisted outcome') {
      command.state = OutgoingState.Committed
      command.resultSeq = '9'
      await repository.updateOutgoing(command)
    }
    await chat.sync(false)
    expect(chat.unread).toBe('0')
    expect(chat.conversations[0]?.unread_count).toBe(0)
    await vi.waitFor(async () => {
      expect((await readChatCache(uid, repository.owner))?.conversationReads?.['90']).toBe('9')
    })
    await chat.sync(false)
    expect(chat.unread).toBe('0')
  },
)

it('persists an offline command as queued before the first network submission', async () => {
  const { repository, request } = await setupMessages()
  request.mockRejectedValue(new Error('offline'))
  expect(await chat.send('durable offline command')).toBe(true)
  const command = (await repository.outgoing())[0]!
  expect(command.state).toBe(OutgoingState.Queued)
  expect(command.pending?.state).toBe(OutgoingState.Queued)
  expect(command.attempts).toBe(0)
  expect(command.deadline).toBeUndefined()
})
