import 'fake-indexeddb/auto'
import { fixtureMessageEpoch } from './helpers/integration-message-epoch'
import { createHash, randomUUID } from 'node:crypto'
import { mkdir, writeFile } from 'node:fs/promises'
import { expect, it, vi } from 'vitest'
import { api, decode, encode, type Session } from '../src/api/client'
import { ChatConnection } from '../src/api/connection'
import { chat } from '../src/stores/chat'

it.skipIf(process.env.CHATLY_LONG_INTEGRATION !== '1')(
  'keeps real ChatStore delivery across WS renewal and access-token expiry for 65 minutes',
  async () => {
    const base = new URL(process.env.CHATLY_TEST_BASE || 'http://127.0.0.1:5173').origin
    const code = process.env.CHATLY_TEST_CODE
    if (!code || !['localhost', '127.0.0.1'].includes(new URL(base).hostname))
      throw Error('Local explicit opt-in required')
    const password = createHash('md5').update(randomUUID()).digest('hex')
    const users: Session[] = [],
      phones = new Map<string, string>(),
      received = new Set<string>(),
      values = new Map<string, string>()
    vi.stubGlobal('sessionStorage', {
      getItem: (k: string) => values.get(k) || null,
      setItem: (k: string, v: string) => values.set(k, v),
      removeItem: (k: string) => values.delete(k),
    })
    vi.stubGlobal('location', { origin: base, href: base + '/' })
    vi.stubGlobal('document', { visibilityState: 'visible' })
    let connectionError: Error | null = null
    const resultsDir = process.env.CHATLY_TEST_RESULTS_DIR || '../.tmp/qa-two-hour'
    let reconnects = 0,
      ticks = 0
    let pendingMessageID = ''
    const connection = new ChatConnection(
      (message) => {
        if (message.cli_msg_id) received.add(message.cli_msg_id)
        chat.receive(message)
      },
      () => {
        reconnects++
        void chat.sync(false)
      },
      () => {
        connectionError = new Error('Unexpected KICK')
      },
    )
    const calls = vi.spyOn(api, 'call')
    async function call(
      user: Session | null,
      endpoint: string,
      body: Record<string, unknown> = {},
    ): Promise<any> {
      if (user && Number(user.access_expires_ts) < Date.now() + 15000)
        Object.assign(
          user,
          await call(null, 'open/user/refresh_token', { refresh_token: user.refresh_token }),
        )
      if (user && endpoint.startsWith('api/msg/'))
        body = { ...body, expected_server_epoch: await fixtureMessageEpoch(base, user) }
      const response = await fetch(base + '/' + endpoint, {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          ...(user ? { Authorization: 'Bearer ' + user.access_token } : {}),
        },
        body: encode(body),
        signal: AbortSignal.timeout(15000),
      })
      const result = decode(await response.text()) as { code: number; msg: string; data: any }
      if (result.code) throw Error(endpoint + ': ' + result.msg)
      return result.data
    }
    const delay = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))
    async function until(check: () => boolean) {
      for (let n = 0; n < 150; n++) {
        if (connectionError) throw connectionError
        if (check()) return
        await delay(100)
      }
      throw Error('Long connection convergence timeout: ' + chat.error)
    }
    const started = performance.now(),
      cleanupErrors: string[] = []
    async function report(status: string) {
      await mkdir(resultsDir, { recursive: true })
      await writeFile(
        resultsDir + '/long-connection.json',
        JSON.stringify(
          {
            status,
            elapsed_seconds: Math.round((performance.now() - started) / 1000),
            ticks,
            reconnects,
            ws_grants: calls.mock.calls.filter(([p]) => p === 'api/user/issue_ws_token').length,
            refreshes: calls.mock.calls.filter(([p]) => p === 'open/user/refresh_token').length,
            pendingMessageID,
            pendingMessageReceived: received.has(pendingMessageID),
            connectionStatus: connection.state.status,
            conversations: chat.conversations.map((item) => ({
              conv_id: item.conversation.conv_id,
              unread_count: item.unread_count,
              msg_seq: item.last?.msg_seq,
            })),
            chatError: chat.error,
            cleanupErrors,
          },
          null,
          2,
        ),
      )
    }
    let outcome = 'failed'
    try {
      for (let n = 0; n < 2; n++) {
        const phone = '196' + String(Date.now()).slice(-7) + n
        await call(null, 'open/user/send_code', { country_code: '+86', phone, purpose: 'sign_up' })
        const user = await call(null, 'open/user/sign_up', {
          country_code: '+86',
          phone,
          code,
          password,
          device_id: randomUUID(),
          platform: 5,
          nickname: 'Long WS ' + n,
        })
        users.push(user)
        phones.set(user.uid, phone)
      }
      const [a, b] = users as [Session, Session]
      const request = await call(a, 'api/friend/send_request', { target_uid: b.uid })
      await call(b, 'api/friend/accept_request', { request_id: request.request_id })
      const opened = await call(a, 'api/friend/open_conversation', { target_uid: b.uid })
      api.sessions.write(a)
      await chat.start()
      expect(chat.error).toBe('')
      await api.call('api/conversation/clear', { conv_id: opened.conv_id, conv_type: 1 })
      connection.start()
      await until(() => connection.state.status === 'online')
      while (performance.now() - started < 65 * 60 * 1000) {
        if (connectionError) throw connectionError
        const cli_msg_id = randomUUID()
        pendingMessageID = cli_msg_id
        await call(b, 'api/msg/send', {
          conv_id: opened.conv_id,
          conv_type: 1,
          cli_msg_id,
          msg_type: 1,
          body: JSON.stringify({ content: 'Long WS tick ' + ticks }),
        })
        ticks++
        await until(
          () =>
            received.has(cli_msg_id) &&
            Number(
              chat.conversations.find((c) => c.conversation.conv_id === opened.conv_id)
                ?.unread_count,
            ) === ticks,
        )
        await report('running')
        await delay(55000)
      }
      if (connectionError) throw connectionError
      expect(reconnects).toBeGreaterThanOrEqual(2)
      expect(
        calls.mock.calls.filter(([p]) => p === 'api/user/issue_ws_token').length,
      ).toBeGreaterThanOrEqual(2)
      expect(calls.mock.calls.some(([p]) => p === 'open/user/refresh_token')).toBe(true)
      outcome = 'passed'
      await report(outcome)
    } catch (error) {
      outcome = 'failed'
      await report(outcome)
      throw error
    } finally {
      connection.stop()
      for (const user of users) {
        try {
          // Revocation/KICK scenarios may invalidate the session under test.
          const session = await call(null, 'open/user/sign_in', {
            country_code: '+86',
            phone: phones.get(user.uid),
            password,
            device_id: randomUUID(),
            platform: 5,
          })
          await call(session, 'api/user/delete', { password })
        } catch (error) {
          cleanupErrors.push((error as Error).message)
        }
      }
      chat.reset()
      api.sessions.clear()
      await report(cleanupErrors.length ? 'cleanup_failed' : outcome)
      vi.restoreAllMocks()
      vi.unstubAllGlobals()
      expect(cleanupErrors).toEqual([])
    }
  },
  65 * 60 * 1000 + 90000,
)
