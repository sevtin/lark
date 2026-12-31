// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { chat } from '../src/stores/chat'
import { setupMessages, message, conversation } from './helpers/message-fixture'
const own = (seq: string) => ({ ...message(seq), conv_id: '9', conv_type: 1, receiver_uid: '7' })
async function setup() {
  const fixture = await setupMessages()
  chat.selected = conversation('9', 1)
  fixture.server.rows = [own('7'), own('8')]
  return fixture
}
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})
it('keeps peer watermarks monotonic and separate from own read receipts', async () => {
  await setup()
  expect(chat.messageReadStatus(own('7'))).toBeUndefined()
  chat.receiveEvent({
    id: '1',
    kind: 'direct_read',
    conv_id: '9',
    uid: '7',
    read_seq: '9007199254740993',
  })
  chat.receiveEvent({ id: '2', kind: 'direct_read', conv_id: '9', uid: '7', read_seq: '8' })
  chat.receiveEvent({
    id: '3',
    kind: 'direct_read',
    conv_id: '9',
    uid: '42',
    read_seq: '18446744073709551615',
  })
  expect(chat.messageReadStatus(own('9007199254740993'))).toBe('已读')
  expect(chat.messageReadStatus(own('9007199254740994'))).toBe('未读')
  expect(chat.messageReadStatus({ ...own('7'), conv_type: 2 })).toBeUndefined()
  expect(chat.messageReadStatus({ ...own('7'), receiver_uid: '42' })).toBeUndefined()
  chat.reset()
  expect(chat.messageReadStatus(own('7'))).toBeUndefined()
})
it('prevents a late history snapshot from rolling back a live receipt', async () => {
  const { server, request } = await setup()
  let finish!: (value: any) => void
  request.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = resolve
      }) as never,
  )
  const loading = chat.loadHistory(true)
  await vi.waitFor(() => expect(finish).toBeTypeOf('function'))
  chat.receiveEvent({ id: '4', kind: 'direct_read', conv_id: '9', uid: '7', read_seq: '8' })
  finish({
    ...(await server.call('api/history/list', { conv_id: '9', include_peer_read: true })),
    peer_read_seq: '3',
  })
  await loading
  expect(chat.messageReadStatus(own('7'))).toBe('已读')
})
it('calibrates peer state with no message changes and retries a failed snapshot', async () => {
  const { server, request } = await setup()
  await chat.loadHistory(true)
  server.peer = '8'
  request.mockImplementation(async (endpoint, req) => {
    if (endpoint === 'api/history/list') throw new Error('snapshot unavailable')
    return server.call(endpoint, req)
  })
  await chat.sync(false)
  expect(chat.messageReadStatus(own('8'))).toBe('未读')
  request.mockImplementation((endpoint, req) => server.call(endpoint, req))
  await chat.sync(false)
  expect(chat.messageReadStatus(own('8'))).toBe('已读')
})
it('requests the peer snapshot on open but not ordinary history continuation', async () => {
  const { request, server } = await setup()
  server.rows = Array.from({ length: 80 }, (_, i) => own(String(i + 1)))
  await chat.loadHistory(true)
  const opening = request.mock.calls.find(([endpoint]) => endpoint === 'api/history/list')!
  expect(opening[1]).toMatchObject({ include_peer_read: true })
  request.mockClear()
  await chat.older()
  expect(
    request.mock.calls.find(([endpoint]) => endpoint === 'api/history/list')?.[1],
  ).toMatchObject({ include_peer_read: false })
})
it('recovers an empty private history snapshot and omits peer lookup for a group', async () => {
  const { server, request } = await setup()
  server.rows = []
  server.peer = '9'
  await chat.loadHistory(true)
  expect(chat.messageReadStatus(own('8'))).toBe('已读')
  chat.selected = conversation('90', 2)
  request.mockClear()
  await chat.loadHistory(true)
  expect(
    request.mock.calls.find(([endpoint]) => endpoint === 'api/history/list')?.[1],
  ).toMatchObject({ include_peer_read: false })
})
