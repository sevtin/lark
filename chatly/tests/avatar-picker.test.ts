// @vitest-environment happy-dom
import { configureResources } from './helpers/app-config'
import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import AvatarPicker from '../src/components/AvatarPicker.vue'

beforeEach(async () => {
  await configureResources()
})
const OriginalURL = URL
let dispose: (() => void) | undefined
const createURL = vi.fn(() => 'blob:avatar-preview')
const revokeURL = vi.fn()
afterEach(() => {
  dispose?.()
  localStorage.clear()
  vi.unstubAllGlobals()
  createURL.mockClear()
  revokeURL.mockClear()
})
function mount() {
  vi.stubGlobal(
    'URL',
    class extends OriginalURL {
      static createObjectURL = createURL
      static revokeObjectURL = revokeURL
    },
  )
  const value = ref<string | File>('current.png')
  const host = document.createElement('div')
  const app = createApp({
    render: () =>
      h(AvatarPicker, {
        modelValue: value.value,
        'onUpdate:modelValue': (next) => {
          value.value = next
        },
      }),
  })
  app.mount(host)
  dispose = () => app.unmount()
  return { host, value }
}
it('previews a selected file and releases its object URL when removed', async () => {
  const { host, value } = mount()
  expect(host.querySelector('img')?.getAttribute('src')).toBe('https://example.test/current.png')
  const input = host.querySelector<HTMLInputElement>('input[type=file]')!
  const file = new File(['image'], 'avatar.png', { type: 'image/png' })
  Object.defineProperty(input, 'files', { value: [file] })
  input.dispatchEvent(new Event('change'))
  await nextTick()
  expect((value.value as File).name).toBe(file.name)
  expect((value.value as File).type).toBe(file.type)
  expect(host.querySelector('img')?.getAttribute('src')).toBe('blob:avatar-preview')
  value.value = ''
  await nextTick()
  expect(revokeURL).toHaveBeenCalledWith('blob:avatar-preview')
  expect(host.querySelector('img')).toBeNull()
})
it('rejects oversized files and keeps the current avatar', async () => {
  const { host, value } = mount()
  const input = host.querySelector<HTMLInputElement>('input[type=file]')!
  const file = new File([new Uint8Array(5 * 1024 * 1024 + 1)], 'large.png', { type: 'image/png' })
  Object.defineProperty(input, 'files', { value: [file] })
  input.dispatchEvent(new Event('change'))
  await nextTick()
  expect(host.textContent).toContain('头像不能超过 5 MiB')
  expect(value.value).toBe('current.png')
})
