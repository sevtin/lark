import type { Session } from '../../src/api/client'
const epochs = new Map<string, string>()
const fixtureRequestTimeoutMs = 15000

// Real-service fixtures use the current write contract. No fake server response
// or automatic command retry is introduced by this test-only adapter.
export async function fixtureMessageEpoch(base: string, user: Session): Promise<string> {
  const key = `${base}:${user.uid}:${user.session_id}`
  const previous = epochs.get(key)
  if (previous) return previous
  const response = await fetch(new URL('/api/conversation/sync', base), {
    headers: { Authorization: `Bearer ${user.access_token}` },
    signal: AbortSignal.timeout(fixtureRequestTimeoutMs),
  })
  const result = (await response.json()) as {
    code: number
    msg: string
    data?: { server_epoch?: string }
  }
  if (result.code !== 0 || !result.data?.server_epoch)
    throw new Error('Cannot verify fixture message epoch: ' + result.msg)
  epochs.set(key, result.data.server_epoch)
  return result.data.server_epoch
}
