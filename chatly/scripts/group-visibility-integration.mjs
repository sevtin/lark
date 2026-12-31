/** Real four-role WebSocket visibility; disposable loopback fixtures only. */
import assert from 'node:assert/strict'
import { randomUUID, createHash } from 'node:crypto'
import { writeFile, readFile, mkdir } from 'node:fs/promises'
const base = process.env.CHATLY_TEST_BASE || 'http://127.0.0.1:5173',
  code = process.env.CHATLY_TEST_CODE
if (
  process.env.CHATLY_GROUP_INTEGRATION !== '1' ||
  !code ||
  !['localhost', '127.0.0.1'].includes(new URL(base).hostname)
)
  throw Error('Explicit local opt-in required')
const users = [],
  sockets = [],
  results = [],
  cleanupErrors = [],
  password = createHash('md5').update(randomUUID()).digest('hex')
const resultsDir = process.env.CHATLY_TEST_RESULTS_DIR || '../.tmp/qa-two-hour'
let connectionError = null
const delay = (ms) => new Promise((r) => setTimeout(r, ms))
async function call(u, p, b = {}, method = 'POST', expectedCode = 0) {
  if(p.startsWith('api/msg/')) {
    u.messageEpoch ||= (await call(u,'api/conversation/sync',{},'GET')).server_epoch
    b={...b,expected_server_epoch:u.messageEpoch}
  }
  const url = new URL(p, base + '/')
  if (method === 'GET') for (const [k, v] of Object.entries(b)) url.searchParams.set(k, v)
  const multipart = b instanceof FormData
  const r = await fetch(url, {
    method,
    headers: {
      ...(multipart ? {} : { 'Content-Type': 'application/json' }),
      ...(u ? { Authorization: 'Bearer ' + u.access_token } : {}),
    },
    body:
      method === 'GET'
        ? undefined
        : multipart
          ? b
          : JSON.stringify(b, (k, v) =>
              ['member_uids', 'visible_uids', 'conv_ids'].includes(k)
                ? v.map((id) => JSON.rawJSON(id))
                : v,
            ),
    signal: AbortSignal.timeout(15000),
  })
  const v = await r.json()
  assert.equal(v.code, expectedCode, p + ': ' + v.msg)
  return v.data
}
const get = (u, p, b) => call(u, p, b, 'GET')
async function until(fn, label) {
  for (let n = 0; n < 100; n++) {
    if (connectionError) throw connectionError
    const v = await fn()
    if (connectionError) throw connectionError
    if (v) return v
    await delay(100)
  }
  throw Error('Timeout: ' + label)
}
async function connect(u) {
  const grant = await call(u, 'api/user/issue_ws_token')
  const url = new URL('/ws', base)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.searchParams.set('token', grant.token)
  const socket = new WebSocket(url),
    frames = []
  sockets.push(socket)
  socket.onmessage = (e) => {
    try {
      if (e.data === 'PING') socket.send('PONG')
      else if (!['PONG', 'CLOSE'].includes(e.data)) {
        const frame = JSON.parse(e.data)
        if (frame?.method === 'KICK') throw new Error('Unexpected KICK')
        frames.push(frame)
      }
    } catch (error) {
      connectionError ||= error instanceof Error ? error : new Error(String(error))
      socket.close()
    }
  }
  await new Promise((resolve, reject) => {
    const timeout = setTimeout(() => reject(Error('WS open timeout')), 10000)
    timeout.unref()
    socket.onopen = () => {
      clearTimeout(timeout)
      resolve()
    }
    socket.onerror = () => {
      clearTimeout(timeout)
      reject(new Error('WS handshake failed'))
    }
  })
  return { socket, frames }
}
let group,
  outcome = 'failed',
  failure = ''
try {
  for (let n = 0; n < 4; n++) {
    const phone = '197' + String(Date.now()).slice(-7) + n
    await call(null, 'open/user/send_code', { country_code: '+86', phone, purpose: 'sign_up' })
    users.push(
      await call(null, 'open/user/sign_up', {
        country_code: '+86',
        phone,
        code,
        password,
        device_id: randomUUID(),
        platform: 5,
        nickname: 'WS role ' + n,
      }),
    )
  }
  const [a, b, c, d] = users
  group = (
    await call(a, 'api/group/create', {
      conv_name: 'WS matrix ' + Date.now(),
      member_uids: [b.uid, c.uid],
    })
  ).conversation
  const ctx = { conv_id: group.conv_id, conv_type: 2 }
  await until(
    async () =>
      !(await get(a, 'api/group/member_task_status', { conv_id: ctx.conv_id })).pending_count,
    'members',
  )
  await call(a, 'api/group/add_admin', {
    conv_id: ctx.conv_id,
    target_uid: b.uid,
    admin_rights: 63,
  })
  const peers = []
  for (const u of users) peers.push(await connect(u))
  for (const u of [a, b, c]) await call(u, 'api/conversation/clear', ctx)
  async function send(content, visible_uids, msg_type = 1, body = { content }) {
    const cli_msg_id = randomUUID()
    await call(a, 'api/msg/send', {
      ...ctx,
      cli_msg_id,
      msg_type,
      body: JSON.stringify(body),
      ...(visible_uids ? { visible_uids } : {}),
    })
    return until(
      async () =>
        (await get(a, 'api/history/list', ctx)).items?.find((m) => m.cli_msg_id === cli_msg_id),
      'persistence',
    )
  }
  async function delivered(m, indices) {
    for (const i of indices)
      await until(() => peers[i].frames.some((v) => v.cli_msg_id === m.cli_msg_id), 'delivery ' + i)
    await delay(500)
    for (let i = 0; i < 4; i++)
      if (!indices.includes(i))
        assert(
          !peers[i].frames.some((v) => v.cli_msg_id === m.cli_msg_id),
          'unexpected delivery ' + i,
        )
  }
  async function count(u, n) {
    await until(
      async () =>
        Number(
          (await call(u, 'api/conversation/details', { conv_ids: [ctx.conv_id] })).items?.[0]
            ?.unread_count,
        ) === n,
      'unread ' + n,
    )
  }
  await delivered(await send('public live'), [0, 1, 2])
  results.push('public to owner/admin/member; outsider excluded')
  const secret = await send('private live', [b.uid])
  await delivered(secret, [0, 1])
  await count(b, 2)
  await count(c, 1)
  results.push('private WS and exact unread exclude other member/outsider')
  await call(b, 'api/msg/delete', { ...ctx, msg_seq: secret.msg_seq, request_uuid: randomUUID() })
  await count(b, 1)
  await call(a, 'api/msg/recall', { ...ctx, msg_seq: secret.msg_seq, request_uuid: randomUUID() })
  await until(
    async () =>
      (await get(a, 'api/history/list', ctx)).items?.some((m) => m.ref_seq === secret.msg_seq),
    'recall',
  )
  assert(
    !(await get(b, 'api/history/list', ctx)).items?.some(
      (m) => m.msg_seq === secret.msg_seq || m.ref_seq === secret.msg_seq,
    ),
  )
  await until(
    () => peers[0].frames.some((frame) => frame.ref_seq === secret.msg_seq),
    'recall WS barrier',
  )
  await delay(500)
  for (const index of [2, 3])
    assert(
      !peers[index].frames.some((frame) => frame.ref_seq === secret.msg_seq),
      'private recall leaked to excluded role ' + index,
    )
  await count(b, 1)
  await count(c, 1)
  results.push('delete then recall does not restore message or increase unread')
  peers[2].socket.close()
  await delay(100)
  const offline = await send('offline recovery')
  await until(() => peers[1].frames.some((m) => m.cli_msg_id === offline.cli_msg_id), 'barrier')
  assert(
    (await get(c, 'api/history/list', ctx)).items.some((m) => m.cli_msg_id === offline.cli_msg_id),
  )
  await count(c, 2)
  peers[2] = await connect(c)
  const reconnected = await send('after reconnect')
  await delivered(reconnected, [0, 1, 2])
  await count(c, 3)
  await call(c, 'api/msg/mark_read', {
    ...ctx,
    read_seq: reconnected.msg_seq,
    request_uuid: randomUUID(),
  })
  await count(c, 0)
  results.push('offline recovery/reconnect/read converge')
  await call(a, 'api/group/remove_member', { conv_id: ctx.conv_id, target_uid: c.uid })
  await delivered(await send('after removal'), [0, 1])
  await call(c, 'api/history/list', ctx, 'GET', 2703)
  await call(d, 'api/history/list', ctx, 'GET', 2703)
  results.push('removed member and outsider denied subsequent WS and history')
  if (process.env.CHATLY_MEDIA_DIR) {
    const png = Buffer.from(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNg+M/wHwAEAQH/cetH5QAAAABJRU5ErkJggg==',
      'base64',
    )
    async function upload(bytes, name, mime, image = false) {
      const form = new FormData()
      form.append('file', new Blob([bytes], { type: mime }), name)
      const uploaded = await call(a, image ? 'api/oss/upload_image' : 'api/oss/upload_file', form)
      const resolved = await get(a, 'api/oss/resolve', { resource_id: uploaded.resource_id })
      const downloaded = await fetch(resolved.url)
      assert(downloaded.ok)
      assert.deepEqual(Buffer.from(await downloaded.arrayBuffer()), bytes)
      return {
        resource_id: uploaded.resource_id,
        size_bytes: uploaded.size_bytes,
        mime_type: uploaded.mime_type,
        expires_ts: 0,
      }
    }
    const image = await upload(png, 'pixel.png', 'image/png', true)
    const file = await upload(Buffer.from('QA file'), 'qa.txt', 'text/plain')
    const audio = await upload(
      await readFile(process.env.CHATLY_MEDIA_DIR + '/tone.wav'),
      'tone.wav',
      'audio/wav',
    )
    const video = await upload(
      await readFile(process.env.CHATLY_MEDIA_DIR + '/clip.mp4'),
      'clip.mp4',
      'video/mp4',
    )
    const cases = [
      [2, { source: { object: image, width: 1, height: 1 }, caption: 'QA image' }],
      [3, { source: audio, duration_ms: 1000, waveform: [0, 50, 100] }],
      [4, { source: video, duration_ms: 1000, width: 16, height: 16, caption: 'QA video' }],
      [5, { source: file, file_name: 'qa.txt' }],
      [8, { card_type: 1, target_id: a.uid, display_name: 'QA owner' }],
      [9, { title: 'Synthetic location', address: 'QA', longitude: 0, latitude: 0 }],
      [10, { url: 'https://example.com/qa', title: 'QA link' }],
    ]
    const before = Number(
      (await call(b, 'api/conversation/details', { conv_ids: [ctx.conv_id] })).items[0].unread_count,
    )
    for (const [type, body] of cases) {
      const message = await send('rich ' + type, undefined, type, body)
      assert.equal(message.msg_type, type)
      await delivered(message, [0, 1])
    }
    await count(b, before + cases.length)
    results.push(
      'image/voice/video/file/card/location/link: real upload, download bytes, persistence, WS and unread',
    )
  }
  if (process.env.CHATLY_BURST_INTEGRATION === '1') {
    let expected = Number(
      (await call(b, 'api/conversation/details', { conv_ids: [ctx.conv_id] })).items[0].unread_count,
    )
    for (let round = 0; round < 50; round++) {
      const commands = Array.from({ length: 25 }, () => ({
        ...ctx,
        cli_msg_id: randomUUID(),
        msg_type: 1,
        body: JSON.stringify({ content: 'burst ' + round }),
      }))
      const writes = commands.flatMap((command) => [
        call(a, 'api/msg/send', command),
        call(a, 'api/msg/send', command),
      ])
      const reads = Array.from({ length: 8 }, () =>
        Promise.all([
          get(b, 'api/conversation/unread_count'),
          call(b, 'api/conversation/details', { conv_ids: [ctx.conv_id] }),
        ]),
      )
      const outcomes = await Promise.allSettled([...writes, ...reads])
      const failures = outcomes.filter((result) => result.status === 'rejected')
      assert.deepEqual(failures, [], 'parallel read/write burst ' + round)
      expected += 25
      await count(b, expected)
      assert.equal(Number((await get(b, 'api/conversation/unread_count')).unread_count), expected)
      await until(
        () =>
          commands.every((command) =>
            peers[1].frames.some((frame) => frame.cli_msg_id === command.cli_msg_id),
          ),
        'burst WS delivery',
      )
    }
    results.push(
      '50 concurrent bursts: 1250 unique messages submitted twice, parallel list/unread reads, exact counts and WS',
    )
  }
  if (connectionError) throw connectionError
  outcome = 'passed'
  console.log('PASS', results)
} catch (error) {
  failure = error instanceof Error ? error.message : String(error)
  throw error
} finally {
  if (group && users[0])
    await call(users[0], 'api/group/dissolve', { conv_id: group.conv_id }).catch((e) =>
      cleanupErrors.push(e.message),
    )
  for (const socket of sockets) socket.close()
  for (const u of users)
    await call(u, 'api/user/delete', { password }).catch((e) => cleanupErrors.push(e.message))
  await mkdir(resultsDir, { recursive: true })
  const report = JSON.stringify(
    {
      status: cleanupErrors.length
        ? 'cleanup_failed'
        : failure || connectionError
          ? 'failed'
          : outcome,
      results,
      failure: failure || connectionError?.message || '',
      cleanupErrors,
    },
    null,
    2,
  )
  await writeFile(resultsDir + '/realtime-results.json', report)
  const evidence =
    process.env.CHATLY_BURST_INTEGRATION === '1'
      ? process.env.CHATLY_MEDIA_DIR
        ? 'combined-final-results.json'
        : 'burst-results.json'
      : process.env.CHATLY_MEDIA_DIR
        ? 'media-results.json'
        : 'realtime-basic-results.json'
  await writeFile(resultsDir + '/' + evidence, report)
  assert.deepEqual(cleanupErrors, [])
  if (outcome === 'passed' && connectionError) throw connectionError
}
