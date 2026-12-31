/** Real-service smoke test: creates two disposable users and cleans up its own data. */
import assert from 'node:assert/strict'
import { randomUUID, createHash } from 'node:crypto'
const base = process.env.CHATLY_TEST_BASE || 'http://127.0.0.1:5173'
const code = process.env.CHATLY_TEST_CODE
if (
  process.env.CHATLY_INTEGRATION !== '1' ||
  !code ||
  !['localhost', '127.0.0.1'].includes(new URL(base).hostname)
) {
  throw new Error(
    'Use CHATLY_INTEGRATION=1 CHATLY_TEST_CODE=<development code> against a local development gateway only.',
  )
}
const users = [],
  sockets = [],
  covered = new Set()
const password = createHash('md5')
  .update('Chatly-test-' + randomUUID())
  .digest('hex')
const json = (value) =>
  JSON.stringify(value, (key, item) =>
    ['member_uids', 'visible_uids', 'conv_ids'].includes(key) && Array.isArray(item)
      ? item.map((id) => JSON.rawJSON(String(id)))
      : item,
  )
async function call(user, path, body = {}, method = 'POST') {
  if (path.startsWith('api/msg/')) {
    user.messageEpoch ||= (await call(user,'api/conversation/sync',{},'GET')).server_epoch
    body={...body,expected_server_epoch:user.messageEpoch}
  }
  const url = new URL(path, base + '/')
  if (method === 'GET')
    Object.entries(body).forEach(([key, value]) => url.searchParams.set(key, String(value)))
  const response = await fetch(url, {
    method,
    headers: {
      ...(user ? { Authorization: `Bearer ${user.access_token}` } : {}),
      ...(!(body instanceof FormData) && method === 'POST'
        ? { 'Content-Type': 'application/json' }
        : {}),
    },
    body: method === 'GET' ? undefined : body instanceof FormData ? body : json(body),
  })
  const result = await response.json()
  assert.equal(result.code, 0, `${path}: ${result.msg}`)
  covered.add(path)
  return result.data
}
const get = (user, path, body) => call(user, path, body, 'GET')
async function waitFor(fn, label) {
  for (let attempt = 0; attempt < 60; attempt++) {
    const result = await fn()
    if (result) return result
    await new Promise((resolve) => setTimeout(resolve, 250))
  }
  throw new Error('Timed out: ' + label)
}
async function register(index) {
  const phone = '19' + String(Date.now()).slice(-10) + index
  await call(null, 'open/user/send_code', { country_code: '+86', phone, purpose: 'sign_up' })
  const session = await call(null, 'open/user/sign_up', {
    country_code: '+86',
    phone,
    code,
    password,
    device_id: randomUUID(),
    platform: 5,
    nickname: `Chatly QA ${index}`,
  })
  const user = { ...session, phone }
  users.push(user)
  return user
}
async function connect(user) {
  const grant = await call(user, 'api/user/issue_ws_token')
  assert.ok(grant.token)
  assert.equal(typeof grant.uid, 'string', 'UID must preserve JSON precision')
  assert.ok(
    grant.expire * 1000 > Date.now() + 3590000 && grant.expire * 1000 <= Date.now() + 3600000,
  )
  const url = new URL('/ws', base)
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
  url.searchParams.set('token', grant.token)
  const socket = new WebSocket(url)
  sockets.push(socket)
  const messages = []
  socket.onmessage = (event) => {
    if (event.data === 'PING') {
      socket.send('PONG')
      return
    }
    if (!['PONG', 'CLOSE'].includes(event.data)) messages.push(JSON.parse(event.data))
  }
  await new Promise((resolve, reject) => {
    socket.onopen = resolve
    socket.onerror = () => reject(new Error('WebSocket handshake failed'))
    setTimeout(() => reject(new Error('WebSocket timeout')), 10000).unref()
  })
  return { socket, messages }
}
let group
await waitFor(async () => {
  try {
    return (await fetch(new URL('/healthz', base))).ok
  } catch {
    return false
  }
}, 'gateway ready')
await waitFor(async () => {
  try {
    const response = await fetch(new URL('/open/user/refresh_token', base), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ refresh_token: 'chatly-readiness-probe' }),
    })
    return (await response.json()).code === 401
  } catch {
    return false
  }
}, 'user service ready')
try {
  const a = await register(1),
    b = await register(2)
  await call(a, 'api/user/update', {
    account_id: 'qa_' + randomUUID().replaceAll('-', '').slice(0, 18),
    bio: 'Chatly integration test',
  })
  const profile = await get(a, 'api/user/detail')
  await get(b, 'api/user/search', { account_id: profile.account_id })
  await get(a, 'api/user/config')
  await call(a, 'api/user/update_config', { allow_phone_search: false, notify_preview: false })
  await get(a, 'api/user/device_list')
  const friendRequest = await call(a, 'api/friend/send_request', {
    target_uid: b.uid,
    request_msg: 'Chatly test',
    source: 1,
  })
  await get(b, 'api/friend/request_list')
  await call(b, 'api/friend/accept_request', { request_id: friendRequest.request_id })
  let friend = await get(a, 'api/friend/detail', { target_uid: b.uid })
  const opened = await Promise.all([
    call(a, 'api/friend/open_conversation', { target_uid: b.uid }),
    call(b, 'api/friend/open_conversation', { target_uid: a.uid }),
  ])
  assert.equal(opened[0].conv_id, opened[1].conv_id, 'concurrent first private opens must converge')
  friend = { ...friend, conv_id: opened[0].conv_id }
  await call(a, 'api/friend/update_remark', { target_uid: b.uid, remark: 'QA friend' })
  await get(a, 'api/friend/relation', { target_uid: b.uid })
  await get(a, 'api/friend/list', { full: true })
  const creation = await call(a, 'api/group/create', {
    conv_name: 'Chatly QA ' + Date.now(),
    member_uids: [b.uid],
  })
  group = creation.conversation
  for (let i = 0; i < 100; i++) {
    const status = await get(a, 'api/group/member_task_status', { conv_id: group.conv_id })
    if (!status.pending_count) {
      assert.equal(status.failed_count, 0)
      break
    }
    assert.ok(i < 99, 'asynchronous initial members did not finish')
    await new Promise((resolve) => setTimeout(resolve, 100))
  }
  await call(a, 'api/group/update', {
    conv_id: group.conv_id,
    about: 'Disposable integration group',
  })
  await call(a, 'api/group/update_config', {
    conv_id: group.conv_id,
    search_enabled: true,
    history_visible: true,
  })
  await get(a, 'api/group/config', { conv_id: group.conv_id })
  await get(a, 'api/group/search', { keyword: group.conv_name })
  await get(a, 'api/group/detail', { conv_id: group.conv_id })
  await get(a, 'api/group/list', { full: true })
  await get(a, 'api/group/member_list', { conv_id: group.conv_id })
  await get(a, 'api/group/member_detail', { conv_id: group.conv_id, target_uid: b.uid })
  await get(a, 'api/group/self_detail', { conv_id: group.conv_id })
  await call(b, 'api/group/update_nickname', { conv_id: group.conv_id, nickname: 'QA member' })
  await call(a, 'api/group/update_notice', {
    conv_id: group.conv_id,
    content: 'Chatly test notice',
    expected_ver: '0',
  })
  await get(a, 'api/group/notice', { conv_id: group.conv_id })
  await get(a, 'api/group/request_list', { conv_id: group.conv_id })
  await call(a, 'api/group/add_admin', {
    conv_id: group.conv_id,
    target_uid: b.uid,
    admin_rights: 63,
  })
  await call(a, 'api/group/remove_admin', { conv_id: group.conv_id, target_uid: b.uid })
  await call(a, 'api/group/mute_member', {
    conv_id: group.conv_id,
    target_uid: b.uid,
    until_ts: Date.now() + 60000,
  })
  await call(a, 'api/group/unmute_member', { conv_id: group.conv_id, target_uid: b.uid })
  await call(a, 'api/group/mute_all', { conv_id: group.conv_id })
  await call(a, 'api/group/unmute_all', { conv_id: group.conv_id })
  const connection = await connect(a)
  const context = { conv_type: 2, conv_id: group.conv_id },
    id = randomUUID()
  const sent = await call(a, 'api/msg/send', {
    ...context,
    cli_msg_id: id,
    msg_type: 1,
    body: json({ content: 'Hello from Chatly integration' }),
    sent_ts: Date.now(),
  })
  assert.equal(sent.accepted, true)
  await waitFor(
    () => connection.messages.find((m) => m.cli_msg_id === id),
    'WebSocket message delivery',
  )
  const message = await waitFor(async () => {
    const data = await get(a, 'api/history/list', context)
    return data.items?.find((m) => m.cli_msg_id === id)
  }, 'history persistence')
  await call(a, 'api/msg/mark_read', {
    ...context,
    read_seq: message.msg_seq,
    request_uuid: randomUUID(),
  })
  await get(a, 'api/history/reader_list', { ...context, msg_seq: message.msg_seq })
  await call(a, 'api/msg/update', {
    ...context,
    msg_seq: message.msg_seq,
    expected_change_seq: message.change_seq,
    request_uuid: randomUUID(),
    body: json({ content: 'Edited integration message' }),
  })
  await waitFor(async () => {
    const data = await get(a, 'api/history/list', context)
    return data.items?.some(
      (m) =>
        m.msg_seq === message.msg_seq &&
        JSON.parse(Buffer.from(m.body || '', 'base64').toString('utf8')).content === 'Edited integration message',
    )
  }, 'message edit')
  await call(a, 'api/msg/pin', { ...context, msg_seq: message.msg_seq, request_uuid: randomUUID() })
  await waitFor(async () => {
    const data = await get(a, 'api/history/pinned_list', context)
    return data.items?.length
  }, 'message pin')
  await call(a, 'api/msg/unpin', {
    ...context,
    msg_seq: message.msg_seq,
    request_uuid: randomUUID(),
  })
  await call(a, 'api/msg/forward', {
    conv_type: 1,
    conv_id: friend.conv_id,
    cli_msg_id: randomUUID(),
    title: 'QA forward',
    items: [{ conv_id: context.conv_id, srv_msg_id: message.srv_msg_id }],
  })
  await call(a, 'api/msg/recall', {
    ...context,
    msg_seq: message.msg_seq,
    request_uuid: randomUUID(),
  })
  await waitFor(async () => {
    const data = await get(a, 'api/history/list', context)
    return (
      !data.items?.some((m) => m.msg_seq === message.msg_seq) &&
      data.items?.some((m) => m.msg_type === 11 && JSON.parse(Buffer.from(m.body || '', 'base64').toString('utf8')).operation === 2)
    )
  }, 'message recall')
  const file = new FormData()
  file.append('file', new Blob(['Chatly QA attachment'], { type: 'text/plain' }), 'chatly-test.txt')
  const upload = await call(a, 'api/oss/upload_file', file)
  await get(a, 'api/oss/resolve', { resource_id: upload.resource_id })
  for (const action of ['pin', 'unpin', 'mute', 'unmute', 'mark_unread', 'clear'])
    await call(a, `api/conversation/${action}`, context)
  const preview = await call(a, 'api/conversation/list', { limit: 50 })
  assert.ok(preview.items.some((item) => item.conversation.conv_id === friend.conv_id))
  let cursor = ''
  let found = false
  for (;;) {
    const plan = await get(a, 'api/conversation/sync', { cursor, limit: 1 })
    if (plan.changed_ids?.length) {
      const page = await call(a, 'api/conversation/details', { conv_ids: plan.changed_ids })
      found ||= page.items.some((item) => item.conversation.conv_id === friend.conv_id)
    }
    if (!plan.has_more) break
    assert.ok(plan.next_cursor && plan.next_cursor !== cursor)
    cursor = plan.next_cursor
  }
  assert.ok(found, 'the private conversation must be discoverable and readable by ID')
  await get(a, 'api/conversation/unread_count')
  await call(a, 'api/friend/block', { target_uid: b.uid })
  await get(a, 'api/friend/blocked_list')
  await call(a, 'api/friend/unblock', { target_uid: b.uid })
  await call(a, 'api/friend/delete', { target_uid: b.uid })
  const rotated = await call(null, 'open/user/refresh_token', { refresh_token: b.refresh_token })
  Object.assign(b, rotated)
  console.log(
    `PASS: ${covered.size} HTTP endpoints; real WebSocket delivery, history, editing, recall, forwarding, group administration, uploads and token rotation.`,
  )
} finally {
  for (const socket of sockets) socket.close()
  const failures = []
  if (group && users[0])
    await call(users[0], 'api/group/dissolve', { conv_id: group.conv_id }).catch((error) =>
      failures.push(error.message),
    )
  for (const user of users)
    await call(user, 'api/user/delete', { password }).catch((error) => failures.push(error.message))
  if (failures.length) {
    console.error('Test cleanup failed:', failures.join('; '))
    process.exitCode = 1
  } else
    console.log(
      users.length
        ? 'Disposed test accounts and group; existing data was not modified.'
        : 'No test objects were created.',
    )
}
