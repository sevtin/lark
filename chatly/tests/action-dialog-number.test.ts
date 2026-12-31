// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { NMessageProvider } from 'naive-ui'
import ActionDialog from '../src/components/ActionDialog.vue'
import { actionDialog, closeAction, field, openAction } from '../src/composables/actions'

let unmount: (() => void) | undefined
afterEach(() => {
  unmount?.()
  closeAction()
  document.body.innerHTML = ''
})

it('rejects a typed negative duration instead of silently submitting permanent mute', async () => {
  const submit = vi.fn().mockResolvedValue(undefined)
  openAction({
    title: '禁言成员',
    fields: [field('minutes', '禁言时长', 'number', true)],
    initial: { minutes: 60 },
    submit,
  })
  const app = createApp({
    render: () => h(NMessageProvider, null, { default: () => h(ActionDialog) }),
  })
  app.mount(document.createElement('div'))
  unmount = () => app.unmount()
  await nextTick()
  const input = document.querySelector<HTMLInputElement>('.n-input-number input')!
  input.focus()
  input.value = '-1'
  input.dispatchEvent(new Event('input', { bubbles: true }))
  input.blur()
  await nextTick()
  const save = [...document.querySelectorAll<HTMLButtonElement>('button')].find(
    (button) => button.textContent?.trim() === '保存',
  )!
  save.click()
  await vi.waitFor(() => expect(actionDialog.error).not.toBe(''))
  expect(submit).not.toHaveBeenCalled()
  expect(actionDialog.show).toBe(true)
  expect(input.value).toBe('-1')
})
