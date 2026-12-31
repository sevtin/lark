// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import MessageAuditDialog from '../src/components/MessageAuditDialog.vue'
import { MessageAuditService } from '../src/models/message-audit'
import { chat } from '../src/stores/chat'
import { setupMessages } from './helpers/message-fixture'
const cleanups: (() => void)[] = []
afterEach(() => {
  cleanups.splice(0).forEach((fn) => fn())
  chat.reset()
  vi.restoreAllMocks()
})
async function mount() {
  await setupMessages()
  const host = document.createElement('div')
  document.body.append(host)
  const close = vi.fn(),
    app = createApp({ render: () => h(MessageAuditDialog, { onClose: close }) })
  app.mount(host)
  await nextTick()
  cleanups.push(() => {
    app.unmount()
    host.remove()
  })
  return { close, app }
}
const button = (text: string) =>
  [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (b) => b.textContent.trim() === text,
  )!
it('runs only when requested and presents independently computed results', async () => {
  const run = vi
    .spyOn(MessageAuditService.prototype, 'run')
    .mockResolvedValue({
      serverCount: 2,
      localCount: 2,
      updatedCount: 1,
      holes: 0,
      issues: [],
      localEventSeq: '1',
      serverEventSeq: '1',
    })
  await mount()
  expect(run).not.toHaveBeenCalled()
  button('同步并检查').click()
  await vi.waitFor(() => expect(document.body.textContent).toContain('同步后本地消息与服务端一致'))
  expect(run.mock.calls[0]!.slice(0, 2)).toEqual(['90', 2])
})
it('ignores late results after stopping and leaves the ordinary message service running', async () => {
  let finish!: (value: any) => void
  const run = vi.spyOn(MessageAuditService.prototype, 'run').mockImplementation(
    () =>
      new Promise((resolve) => {
        finish = resolve
      }),
  )
  await mount()
  const sync = chat.messageServices!.sync,
    stop = vi.spyOn(sync, 'stop')
  button('同步并检查').click()
  await nextTick()
  button('停止检查').click()
  await nextTick()
  expect(() => run.mock.calls[0]![2]()).toThrow()
  finish({ serverCount: 2, localCount: 2, updatedCount: 0, holes: 0, issues: [] })
  await nextTick()
  await nextTick()
  expect(document.body.textContent).not.toContain('同步后本地消息与服务端一致')
  expect(stop).not.toHaveBeenCalled()
  await expect(sync.request('90', 2)).resolves.toBeUndefined()
})
it('shows failed checks without presenting a false success', async () => {
  vi.spyOn(MessageAuditService.prototype, 'run').mockRejectedValue(new Error('权限发生变化'))
  await mount()
  button('同步并检查').click()
  await vi.waitFor(() => expect(document.body.textContent).toContain('检查未完成：权限发生变化'))
  expect(document.body.textContent).not.toContain('同步后本地消息与服务端一致')
})
