import { afterEach, expect, it, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { useActionScope } from '../src/composables/useActionScope'
import {
  actionDialog,
  closeAction,
  field,
  openAction,
  submitAction,
} from '../src/composables/actions'

const deferred = () => {
  let resolve!: () => void
  let reject!: (error: Error) => void
  const promise = new Promise<void>((yes, no) => {
    resolve = yes
    reject = no
  })
  return { promise, resolve, reject }
}
afterEach(() => closeAction())

it('keeps a replacement dialog busy when an older submission finishes', async () => {
  const old = deferred(),
    current = deferred()
  openAction({ title: 'old', fields: [], submit: () => old.promise })
  const first = submitAction()
  openAction({ title: 'new', fields: [], submit: () => current.promise })
  const second = submitAction()
  old.resolve()
  expect(await first).toBe(false)
  expect(actionDialog.show).toBe(true)
  expect(actionDialog.busy).toBe(true)
  current.resolve()
  expect(await second).toBe(true)
  expect(actionDialog.show).toBe(false)
  expect(actionDialog.busy).toBe(false)
})

it('ignores old errors after close or replacement', async () => {
  const old = deferred()
  openAction({ title: 'old', fields: [], submit: () => old.promise })
  const running = submitAction()
  closeAction()
  openAction({ title: 'new', fields: [], submit: vi.fn() })
  old.reject(new Error('old failure'))
  expect(await running).toBe(false)
  expect(actionDialog.error).toBe('')
  expect(actionDialog.show).toBe(true)
})

it('validates required values while preserving false, zero and empty optional values', async () => {
  const submit = vi.fn().mockResolvedValue(undefined)
  openAction({
    title: 'values',
    fields: [field('name', '名称', 'text', true)],
    initial: { name: ' ', enabled: false, limit: 0, remark: '' },
    submit,
  })
  expect(await submitAction()).toBe(false)
  expect(submit).not.toHaveBeenCalled()
  actionDialog.values.name = 'name'
  expect(await submitAction()).toBe(true)
  expect(submit).toHaveBeenCalledWith({ name: 'name', enabled: false, limit: 0, remark: '' })
})

it('scope disposal preserves an unrelated dialog and rejects reopening from disposed callers', () => {
  const scope = effectScope()
  const id = ref('90')
  const actions = scope.run(() => useActionScope(() => id.value))!
  actions.openAction({ title: 'owned', fields: [], submit: vi.fn() })
  openAction({ title: 'unrelated', fields: [], submit: vi.fn() })
  scope.stop()
  expect(actionDialog.action?.title).toBe('unrelated')
  actions.openAction({ title: 'late', fields: [], submit: vi.fn() })
  expect(actionDialog.action?.title).toBe('unrelated')
})

it.each([-1, 0.5, Number.NaN, Number.POSITIVE_INFINITY, Number.MAX_SAFE_INTEGER + 1])(
  'rejects invalid nonnegative integer input %s before submission',
  async (value) => {
    const submit = vi.fn().mockResolvedValue(undefined)
    openAction({
      title: '数字',
      fields: [field('value', '数值', 'number', true)],
      initial: { value },
      submit,
    })
    expect(await submitAction()).toBe(false)
    expect(submit).not.toHaveBeenCalled()
    expect(actionDialog.error).not.toBe('')
  },
)

it('rejects a numeric maximum overflow without clamping and preserves explicit zero', async () => {
  const submit = vi.fn().mockResolvedValue(undefined)
  openAction({
    title: '数字边界',
    fields: [{ ...field('value', '数值', 'number', true), max: 10 }],
    initial: { value: 11 },
    submit,
  })
  expect(await submitAction()).toBe(false)
  expect(submit).not.toHaveBeenCalled()
  expect(actionDialog.values.value).toBe(11)
  actionDialog.values.value = 0
  expect(await submitAction()).toBe(true)
  expect(submit).toHaveBeenCalledWith({ value: 0 })
})

it('rejects too many selected friends before submission and accepts the boundary', async () => {
  const submit = vi.fn().mockResolvedValue(undefined)
  openAction({
    title: '邀请好友',
    fields: [{ ...field('member_uids', '好友', 'members'), max: 1 }],
    initial: { member_uids: ['42', '43'] },
    submit,
  })
  expect(await submitAction()).toBe(false)
  expect(actionDialog.error).toBe('最多选择1位好友')
  expect(submit).not.toHaveBeenCalled()
  actionDialog.values.member_uids = ['42']
  expect(await submitAction()).toBe(true)
  expect(submit).toHaveBeenCalledWith({ member_uids: ['42'] })
})
