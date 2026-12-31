// @vitest-environment happy-dom
// @vitest-environment-options {"url":"http://127.0.0.1:5173"}
import 'fake-indexeddb/auto'
import { createHash, randomUUID } from 'node:crypto'
import { readFile, writeFile, mkdir } from 'node:fs/promises'
import { expect, it } from 'vitest'
import { api, decode, encode, type Session } from '../src/api/client'
import { chat } from '../src/stores/chat'
import type { MessageRepository } from '../src/models/message-repository'

it.skipIf(process.env.CHATLY_PERSISTENCE_INTEGRATION !== '1')(
  'restores persisted message state and a browsing window after real deletion and checkpoint expiry',
  async () => {
    const base = 'http://127.0.0.1:5173'
    const fixture = process.env.CHATLY_PERSISTENCE_FIXTURE
    if (!fixture) throw new Error('Explicit local QA account fixture required')
    const saved = JSON.parse(await readFile(fixture, 'utf8')) as {
      users: Array<{ phone: string }>
      password: string
    }
    if (!saved.password) throw new Error('The private QA fixture must provide its test password')
    const password = createHash('md5').update(saved.password).digest('hex')
    const delay = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms))
    async function raw(
      user: Session | null,
      path: string,
      body: Record<string, unknown> = {},
      method = 'POST',
    ): Promise<any> {
      const url = new URL(path, base)
      if (method === 'GET')
        for (const [key, value] of Object.entries(body)) url.searchParams.set(key, String(value))
      const response = await fetch(url, {
        method,
        headers: {
          'Content-Type': 'application/json',
          ...(user ? { Authorization: 'Bearer ' + user.access_token } : {}),
        },
        body: method === 'GET' ? undefined : encode(body),
        signal: AbortSignal.timeout(15000),
      })
      const value = decode(await response.text()) as { code: number; msg: string; data: any }
      if (value.code) throw new Error(path + ': ' + value.msg)
      return value.data
    }
    async function until<T>(read: () => Promise<T | undefined>): Promise<T> {
      for (let n = 0; n < 150; n++) {
        const value = await read()
        if (value !== undefined) return value
        await delay(100)
      }
      throw new Error('Real persistence convergence timeout: ' + chat.error)
    }
    const sessions: Session[] = []
    for (const user of [saved.users[0]!, saved.users[2]!])
      sessions.push(
        await raw(null, '/open/user/sign_in', {
          country_code: '+86',
          phone: user.phone,
          password,
          device_id: randomUUID(),
          platform: 5,
        }),
      )
    const [a, c] = sessions as [Session, Session]
    const conv = (await raw(a, '/api/friend/open_conversation', { target_uid: c.uid })).conv_id
    const epoch = (await raw(a, '/api/conversation/sync', {}, 'GET')).server_epoch
    const ids = Array.from({ length: 350 }, () => randomUUID())
    let next = 0
    await Promise.all(
      Array.from({ length: 8 }, async () => {
        for (;;) {
          const index = next++
          if (index >= ids.length) return
          await raw(c, '/api/msg/send', {
            conv_id: conv,
            conv_type: 1,
            cli_msg_id: ids[index],
            msg_type: 1,
            body: JSON.stringify({ content: 'Persistence regression ' + index }),
            expected_server_epoch: epoch,
          })
        }
      }),
    )
    // ACKs do not establish a stable history snapshot. Await every command's
    // durable result before starting assertions about the completed fixture.
    for (const id of ids)
      await until(async () => {
        const terminal = await raw(
          c,
          '/api/history/result',
          {
            conv_id: conv,
            operation: 'send',
            request_uuid: id,
            expected_server_epoch: epoch,
          },
          'GET',
        )
        if (terminal.state === 0) return undefined
        expect(terminal.state).toBe(1)
        return terminal
      })
    try {
      api.sessions.write(a)
      await chat.start()
      expect(chat.error).toBe('')
      await chat.openConversation(conv, 1, 'Persistence QA')
      await chat.older()
      chat.history.setFollowing(false)
      const newest = chat.messages.at(-1)!.msg_seq
      const victim = chat.messages
        .filter((row) => row.msg_type === 1 && row.sender_uid === c.uid)
        .at(-10)!
      expect(victim).toBeDefined()
      await chat.setDraft('Persistence draft ' + randomUUID())
      const draft = chat.drafts[conv]
      const requestID = randomUUID()
      await chat.command('api/msg/delete', {
        conv_id: conv,
        conv_type: 1,
        msg_seq: victim.msg_seq,
        request_uuid: requestID,
      })
      await until(async () => {
        const result = await raw(
          a,
          '/api/history/result',
          {
            conv_id: conv,
            operation: 'delete',
            request_uuid: requestID,
            expected_server_epoch: epoch,
          },
          'GET',
        )
        return result.state === 1 ? result : undefined
      })
      await chat.sync(false)
      expect(chat.messages.some((row) => row.msg_seq === newest)).toBe(true)
      expect(chat.messages.some((row) => row.msg_seq === victim.msg_seq)).toBe(false)
      expect(chat.history.following).toBe(false)
      chat.reset()
      api.sessions.write(a)
      await chat.start()
      expect(chat.error).toBe('')
      await chat.openConversation(conv, 1, 'Persistence QA restored')
      expect(chat.drafts[conv]).toBe(draft)
      expect(chat.messages.some((row) => row.msg_seq === newest)).toBe(true)
      expect(chat.messages.some((row) => row.msg_seq === victim.msg_seq)).toBe(false)
      const repository = (chat as unknown as { messageRepository: MessageRepository })
        .messageRepository
      const state = (await repository.state(conv))!
      await repository.apply(
        conv,
        state.requestGeneration,
        {
          server_epoch: state.epoch,
          access_fingerprint: state.fingerprint,
          observed_event_seq: state.eventSeq,
          current_msg_seq: state.head,
          history_lower_seq: state.lower,
        },
        [],
        { token: 'expired-qa-checkpoint' },
      )
      await chat.sync(false)
      await chat.sync(false)
      expect(chat.error).toBe('')
      expect((await repository.state(conv))?.token).not.toBe('expired-qa-checkpoint')
      expect(chat.messages.some((row) => row.msg_seq === newest)).toBe(true)
      expect(chat.messages.some((row) => row.msg_seq === victim.msg_seq)).toBe(false)
      const resultDir = process.env.CHATLY_TEST_RESULTS_DIR
      if (resultDir) {
        await mkdir(resultDir, { recursive: true })
        await writeFile(
          resultDir + '/message-persistence.json',
          JSON.stringify(
            {
              status: 'passed',
              conv,
              messageCount: ids.length,
              newest,
              deleted: victim.msg_seq,
              draftRestored: true,
              finished: new Date().toISOString(),
            },
            null,
            2,
          ),
        )
      }
    } finally {
      chat.reset()
      api.sessions.clear()
    }
  },
  120000,
)
