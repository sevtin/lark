// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import FundingRecipientSelect from '../src/components/FundingRecipientSelect.vue'
import { api } from '../src/api/client'
let stop: (() => void) | undefined
afterEach(() => {
  stop?.()
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
it('loads only search candidates, searches each changed keyword and discards stale results', async () => {
  let finishOld!: (value: unknown) => void
  const calls = vi.spyOn(api, 'call').mockImplementation(async (_, req: any) => {
    if (req.keyword === '旧')
      return new Promise((resolve) => {
        finishOld = resolve
      }) as never
    return {
      items: [{ member_uid: req.keyword ? '30' : '20', nickname: req.keyword || '初始成员' }],
    } as never
  })
  const selected = vi.fn()
  const root = document.createElement('div')
  document.body.append(root)
  const app = createApp(FundingRecipientSelect, {
    convId: '40',
    modelValue: [],
    'onUpdate:modelValue': selected,
  })
  const vm = (app.mount(root) as any).$.setupState
  stop = () => app.unmount()
  await vi.waitFor(() => expect(vm.items[0]?.member_uid).toBe('20'))
  expect(calls).toHaveBeenCalledWith('api/group/member_search', { conv_id: '40', keyword: '' })
  vm.query = '旧'
  await nextTick()
  await vi.waitFor(() => expect(finishOld).toBeDefined())
  vm.query = '新'
  await nextTick()
  await vi.waitFor(() => expect(vm.items[0]?.nickname).toBe('新'))
  finishOld({ items: [{ member_uid: '99', nickname: '迟到结果' }] })
  await nextTick()
  await nextTick()
  expect(vm.items[0]?.member_uid).toBe('30')
  vm.select(vm.items[0])
  expect(selected).toHaveBeenCalledWith([{ uid: '30', name: '新' }])
  expect(calls.mock.calls.every(([endpoint]) => endpoint === 'api/group/member_search')).toBe(true)
})
