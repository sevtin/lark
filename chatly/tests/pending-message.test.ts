// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import PendingMessageRow from '../src/components/PendingMessageRow.vue'
import type { PendingMessage } from '../src/models/chat'
let dispose: (() => void) | undefined
afterEach(() => {
  dispose?.()
  document.body.innerHTML = ''
})
it('shows terminal rejection reasons and queries only unknown outcomes with the original UUID', async () => {
  const reason = '你与对方已不是好友，请重新添加好友后再发送'
  const pending = reactive({
    id: 'same-request',
    text: 'hello',
    sent_ts: Date.now(),
    state: 'failed',
    error: reason,
  }) as PendingMessage
  const retry = vi.fn()
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(PendingMessageRow, { pending, profile: null, onRetry: retry }),
  })
  app.mount(host)
  dispose = () => app.unmount()
  expect(host.querySelector('[role="alert"]')?.textContent).toContain(reason)
  expect(host.querySelector('button[aria-label="查询消息发送结果"]')).toBeNull()
  pending.state = 'needs_confirmation'
  await nextTick()
  host.querySelector<HTMLButtonElement>('button[aria-label="查询消息发送结果"]')!.click()
  expect(retry).toHaveBeenCalledWith('same-request')
  pending.state = 'sending'
  pending.error = 'locked'
  await nextTick()
  expect(host.querySelector('[role="alert"]')).toBeNull()
  expect(host.querySelector('[aria-label="查询消息发送结果"]')).toBeNull()
  expect(host.textContent).toContain('发送中')
  pending.state = 'failed'
  pending.error = '网络连接失败，请稍后重试'
  await nextTick()
  expect(host.querySelector('[role="alert"]')?.textContent).toContain('网络连接失败，请稍后重试')
  expect(host.textContent).not.toContain(reason)
})
