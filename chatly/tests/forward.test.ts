import { pb_msg } from '../src/api/contracts'
import { chat } from '../src/stores/chat'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { forwardBatch, encodeForwardTargets, type ForwardTarget } from '../src/api/forward'
import { api, ApiError } from '../src/api/client'
import { MessageSyncResultCode } from '../src/models/message-policy'
import type { Message } from '../src/models/chat'
import { gunzipSync } from 'node:zlib'
const source = { conv_id: '9', conv_type: 1, msg_seq: '1', srv_msg_id: '10' } as Message
const taskID = '550e8400-e29b-41d4-a716-446655440000'
const targets = (count: number): ForwardTarget[] =>
  Array.from({ length: count }, (_, i) => ({
    conv_id: String(i + 1),
    conv_type: i % 2 ? 2 : 1,
    label: `target ${i}`,
  }))
afterEach(() => {
  chat.reset()
  vi.restoreAllMocks()
})
describe('server forwarding batch', () => {
  it('compresses 100000 targets into one server request preserving ID strings', async () => {
    vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
    const request = vi.spyOn(chat, 'batchForward').mockResolvedValue({ accepted: true } as never)
    const batch = targets(100000)
    const accepted = await forwardBatch(
      batch,
      taskID,
      [source],
      'title',
      pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL,
      () => true,
    )
    expect(request).toHaveBeenCalledTimes(1)
    const body = request.mock.calls[0]![0]
    const groups = JSON.parse(gunzipSync(Buffer.from(body.targets_gzip!, 'base64')).toString())
    expect(groups.map((group: { conv_ids: string[] }) => group.conv_ids.length)).toEqual([
      50000, 50000,
    ])
    expect(groups[0].conv_ids[0]).toBe('1')
    expect(body.request_uuid).toBe(taskID)
    expect(accepted).toBe(true)
  })
  it('retries a rejected task using the same UUID and payload', async () => {
    vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42' } as never)
    const request = vi
      .spyOn(chat, 'batchForward')
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue({ accepted: true } as never)
    const batch = targets(2)
    await expect(
      forwardBatch(
        batch,
        taskID,
        [source],
        'title',
        pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL,
        () => true,
      ),
    ).rejects.toThrow('offline')
    await forwardBatch(
      batch,
      taskID,
      [source],
      'title',
      pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL,
      () => true,
    )
    expect(request.mock.calls[0]![0]).toEqual(request.mock.calls[1]![0])
  })
  it('does not submit after cancellation or login session changes during compression', async () => {
    let session_id = 'a'
    vi.spyOn(api.sessions, 'read').mockImplementation(() => ({ uid: '42', session_id }) as never)
    const request = vi.spyOn(chat, 'batchForward')
    const pending = forwardBatch(
      targets(2),
      taskID,
      [source],
      'title',
      pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL,
      () => true,
    )
    session_id = 'b'
    await pending
    await forwardBatch(
      targets(2),
      taskID,
      [source],
      'title',
      pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL,
      () => false,
    )
    expect(request).not.toHaveBeenCalled()
  })
  it('preserves full uint64 target IDs in the gzip JSON', async () => {
    const encoded = await encodeForwardTargets([
      { conv_id: '18446744073709551615', conv_type: 3, label: '' },
    ])
    expect(JSON.parse(gunzipSync(Buffer.from(encoded, 'base64')).toString())).toEqual([
      { conv_type: 3, conv_ids: ['18446744073709551615'] },
    ])
  })
})

describe('batch forwarding follows server epoch authority', () => {
  const requestBody = { request_uuid: taskID, targets_gzip: 'gzip', items: [] }
  function install(epoch = 'current-epoch') {
    const outgoing = { stop: vi.fn() }
    const sync = { stop: vi.fn() }
    Object.assign(chat, { outgoingCommands: outgoing, messageSync: sync, messageEpoch: epoch })
    return { outgoing, sync }
  }
  it('pauses message operations after the server reports an epoch change', async () => {
    const { outgoing, sync } = install()
    const error = new ApiError(MessageSyncResultCode.EpochChanged, 'epoch changed')
    const call = vi.spyOn(api, 'call').mockRejectedValue(error)
    await expect(chat.batchForward(requestBody)).rejects.toBe(error)
    expect(outgoing.stop).toHaveBeenCalledOnce()
    expect(sync.stop).toHaveBeenCalledOnce()
    await expect(chat.batchForward(requestBody)).rejects.toThrow('消息发送尚未完成服务端代次核对')
    expect(call).toHaveBeenCalledOnce()
  })
  it('keeps message services available after a task permission rejection', async () => {
    const { outgoing, sync } = install()
    const error = new ApiError(MessageSyncResultCode.PermissionDenied, 'permission denied')
    const call = vi
      .spyOn(api, 'call')
      .mockRejectedValueOnce(error)
      .mockResolvedValue({ accepted: true })
    await expect(chat.batchForward(requestBody)).rejects.toBe(error)
    await expect(chat.batchForward(requestBody)).resolves.toMatchObject({ accepted: true })
    expect(outgoing.stop).not.toHaveBeenCalled()
    expect(sync.stop).not.toHaveBeenCalled()
    expect(call.mock.calls[1]![1]).toMatchObject({ expected_server_epoch: 'current-epoch' })
  })
  it('ignores an old request epoch rejection after the store has reset', async () => {
    install()
    let reject!: (reason: unknown) => void
    vi.spyOn(api, 'call').mockReturnValue(
      new Promise((_, fail) => {
        reject = fail
      }),
    )
    const pending = chat.batchForward(requestBody)
    const result = expect(pending).rejects.toBeInstanceOf(ApiError)
    chat.reset()
    const current = install('new-epoch')
    reject(new ApiError(MessageSyncResultCode.EpochChanged, 'old epoch changed'))
    await result
    expect(current.outgoing.stop).not.toHaveBeenCalled()
    expect(current.sync.stop).not.toHaveBeenCalled()
  })
})

describe('multiple source forwarding modes', () => {
  it.each([pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL, pb_msg.ForwardMode.FORWARD_MODE_MERGED])(
    'submits source references only for mode %s',
    async (mode) => {
      vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
      const request = vi.spyOn(chat, 'batchForward').mockResolvedValue({ accepted: true } as never)
      const second = {
        ...source,
        msg_seq: '2',
        srv_msg_id: '11',
        body: 'client body must not be submitted',
      }
      await forwardBatch(targets(2), taskID, [source, second], 'title', mode, () => true)
      const body = request.mock.calls[0]![0]
      expect(body.mode).toBe(mode)
      expect(body.items).toEqual([
        { conv_id: '9', srv_msg_id: '10' },
        { conv_id: '9', srv_msg_id: '11' },
      ])
    },
  )
})
