import 'fake-indexeddb/auto'
import { fixtureMessageEpoch } from './helpers/integration-message-epoch'
import { createHash, randomUUID } from 'node:crypto'
import { expect, it, vi } from 'vitest'
import { api, decode, encode, type Session } from '../src/api/client'
import { ChatConnection } from '../src/api/connection'
import { chat } from '../src/stores/chat'

// Only disposable accounts on a local development gateway; never signs in as an existing user.
it.skipIf(process.env.CHATLY_MESSAGE_INTEGRATION !== '1')(
  'sends and receives through real HTTP, WebSocket notifications and authoritative history sync',
  async () => {
    const url = new URL(process.env.CHATLY_TEST_BASE || 'http://127.0.0.1:5173')
    const base = url.origin
    const code = process.env.CHATLY_TEST_CODE
    if (!code || !['127.0.0.1', 'localhost'].includes(url.hostname))
      throw new Error('Set CHATLY_TEST_CODE for the local development gateway')
    const password = createHash('md5').update(randomUUID()).digest('hex')
    const users: Session[] = []
    const values = new Map<string, string>()
    vi.stubGlobal('sessionStorage', {
      getItem: (key: string) => values.get(key) || null,
      setItem: (key: string, value: string) => values.set(key, value),
      removeItem: (key: string) => values.delete(key),
    })
    vi.stubGlobal('location', { origin: base, href: `${base}/` })
    vi.stubGlobal('document', { visibilityState: 'visible' })
    const connection = new ChatConnection(
      (message) => chat.receive(message),
      () => {},
      () => {},
    )
    async function call(user: Session | null, path: string, body: Record<string, unknown>) {
      if (user && path.startsWith('api/msg/'))
        body = { ...body, expected_server_epoch: await fixtureMessageEpoch(base, user) }
      const response = await fetch(`${base}/${path}`, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          ...(user ? { Authorization: `Bearer ${user.access_token}` } : {}),
        },
        body: encode(body),
        signal: AbortSignal.timeout(15000),
      })
      const result = decode(await response.text()) as { code: number; msg: string; data: any }
      if (result.code) throw new Error(`${path}: ${result.msg}`)
      return result.data
    }
    async function waitFor(condition: () => boolean) {
      for (let i = 0; i < 100; i++) {
        if (condition()) return
        await new Promise((resolve) => setTimeout(resolve, 100))
      }
      throw new Error(`Timed out; chat error: ${chat.error}`)
    }
    try {
      for (let index = 0; index < 2; index++) {
        const phone = '199' + String(Date.now()).slice(-7) + index
        await call(null, 'open/user/send_code', { country_code: '+86', phone, purpose: 'sign_up' })
        const user = await call(null, 'open/user/sign_up', {
          country_code: '+86',
          phone,
          code,
          password,
          device_id: randomUUID(),
          platform: 5,
          nickname: `Message flow test ${index}`,
        })
        users.push(user)
      }
      const [a, b] = users as [Session, Session]
      const request = await call(a, 'api/friend/send_request', {
        target_uid: b.uid,
        source: 1,
        request_msg: 'Message flow test',
      })
      await call(b, 'api/friend/accept_request', { request_id: request.request_id })
      const opened = await call(a, 'api/friend/open_conversation', { target_uid: b.uid })
      api.sessions.write(a)
      await chat.start()
      expect(chat.error).toBe('')
      await chat.select(
        chat.conversations.find((item) => item.conversation.conv_id === opened.conv_id)!,
      )
      // Warm only this peer's display profile before measuring message requests.
      await chat.loadProfiles([b.uid])
      connection.start()
      await waitFor(() => connection.state.status === 'online')
      const calls = vi.spyOn(api, 'call')
      await chat.send('real outbound message')
      await waitFor(
        () =>
          chat.pending.length === 0 &&
          chat.selected?.last?.body === '{"content":"real outbound message"}',
      )
      await new Promise((resolve) => setTimeout(resolve, 200))
      expect(calls.mock.calls.filter(([path]) => path === 'api/msg/send')).toHaveLength(1)
      expect(calls.mock.calls.some(([path]) => path === 'api/history/result')).toBe(true)
      expect(calls.mock.calls.some(([path]) => path === 'api/history/sync')).toBe(true)
      calls.mockClear()
      await call(b, 'api/msg/send', {
        conv_id: opened.conv_id,
        conv_type: 1,
        cli_msg_id: randomUUID(),
        msg_type: 1,
        body: '{"content":"real inbound message"}',
        sent_ts: Date.now(),
      })
      await waitFor(
        () =>
          chat.messages.some((item) => item.body === '{"content":"real inbound message"}') &&
          chat.selected?.last?.body === '{"content":"real inbound message"}' &&
          chat.selected?.unread_count === 0,
      )
      await new Promise((resolve) => setTimeout(resolve, 200))
      expect(calls.mock.calls.some(([path]) => path === 'api/history/sync')).toBe(true)
      expect(
        calls.mock.calls.filter(([path]) =>
          ['api/friend/list', 'api/group/list', 'api/conversation/sync'].includes(path),
        ),
      ).toHaveLength(0)

      // 会话留在侧边栏，模拟另一个会话窗口只读完第一条消息。
      chat.selected = null
      chat.clearMessages()
      const current = () =>
        chat.conversations.find((item) => item.conversation.conv_id === opened.conv_id)
      const sendIncoming = async (content: string) => {
        await call(b, 'api/msg/send', {
          conv_id: opened.conv_id,
          conv_type: 1,
          cli_msg_id: randomUUID(),
          msg_type: 1,
          body: JSON.stringify({ content }),
          sent_ts: Date.now(),
        })
      }
      await sendIncoming('first unread')
      await waitFor(() => current()?.unread_count === 1)
      const first = current()!.last!.msg_seq
      await sendIncoming('second unread')
      await waitFor(() => current()?.unread_count === 2)
      calls.mockClear()
      await call(a, 'api/msg/mark_read', {
        conv_id: opened.conv_id,
        conv_type: 1,
        request_uuid: randomUUID(),
        read_seq: first,
      })
      await waitFor(() => current()?.unread_count === 1 && chat.unread === '1')
      expect(calls.mock.calls.map(([path]) => path)).toEqual(['api/conversation/details'])
      expect(calls).toHaveBeenCalledWith('api/conversation/details', { conv_ids: [opened.conv_id] })
    } finally {
      connection.stop()
      chat.reset()
      api.sessions.clear()
      vi.restoreAllMocks()
      const failures: string[] = []
      for (const user of users)
        await call(user, 'api/user/delete', { password }).catch((error) =>
          failures.push(error.message),
        )
      vi.unstubAllGlobals()
      if (failures.length) throw new Error(`Fixture cleanup failed: ${failures.join('; ')}`)
    }
  },
  40000,
)
