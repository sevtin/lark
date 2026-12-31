/** Test the MD5 password lifecycle using one disposable local development account. */
import assert from 'node:assert/strict'
import { createHash, randomUUID } from 'node:crypto'
const base = process.env.CHATLY_TEST_BASE || 'http://127.0.0.1:8080'
const code = process.env.CHATLY_TEST_CODE
if (
  process.env.CHATLY_INTEGRATION !== '1' ||
  !code ||
  !['localhost', '127.0.0.1'].includes(new URL(base).hostname)
)
  throw new Error('Explicit local development integration settings are required')
const phone = '16' + String(Date.now()).slice(-11),
  device_id = randomUUID()
const md5 = (value) => createHash('md5').update(value, 'utf8').digest('hex')
const original = md5('Chatly-original-' + randomUUID()),
  updated = md5('Chatly-updated-' + randomUUID()),
  reset = md5('Chatly-reset-' + randomUUID())
let session,
  created = false,
  current = original
async function call(path, data = {}, token, expected = 0, method = 'POST') {
  const response = await fetch(new URL(path, base), {
    method,
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { Authorization: 'Bearer ' + token } : {}),
    },
    body: method === 'GET' ? undefined : JSON.stringify(data),
  })
  const result = await response.json()
  assert.equal(result.code, expected, `${path}: ${result.msg}`)
  return result.data
}
const login = (digest) =>
  call('/open/user/sign_in', {
    country_code: '+86',
    phone,
    password: digest,
    device_id,
    platform: 5,
    device_name: 'Chatly password integration',
  })
try {
  await call('/open/user/send_code', { country_code: '+86', phone, purpose: 'sign_up' })
  session = await call('/open/user/sign_up', {
    country_code: '+86',
    phone,
    code,
    password: current,
    device_id,
    platform: 5,
    nickname: 'Password QA',
  })
  created = true
  await call(
    '/open/user/sign_in',
    { country_code: '+86', phone, password: 'raw-password-is-invalid', device_id, platform: 5 },
    undefined,
    1702,
  )
  session = await login(current)
  await call(
    '/api/user/update_password',
    { old_password: current, password: updated },
    session.access_token,
  )
  current = updated
  await call('/api/user/config', {}, session.access_token, 0, 'GET')
  await call('/api/user/update_config', {}, session.access_token, 401)
  await call(
    '/open/user/sign_in',
    { country_code: '+86', phone, password: original, device_id, platform: 5 },
    undefined,
    401,
  )
  session = await login(current)
  await call('/open/user/send_code', { country_code: '+86', phone, purpose: 'reset_password' })
  await call('/open/user/reset_password', { country_code: '+86', phone, code, password: reset })
  current = reset
  await call('/api/user/config', {}, session.access_token, 0, 'GET')
  await call('/api/user/update_config', {}, session.access_token, 401)
  session = await login(current)
  await call('/api/user/delete', { password: original }, session.access_token, 401)
  await call('/api/user/delete', { password: current }, session.access_token)
  created = false
  console.log(
    'PASS: MD5 registration, login, raw-password rejection, password change/reset, session revocation and deletion. Test account disposed.',
  )
} finally {
  if (created) {
    session = await login(current)
    await call('/api/user/delete', { password: current }, session.access_token)
    console.log('Disposed temporary password test account.')
  }
}
