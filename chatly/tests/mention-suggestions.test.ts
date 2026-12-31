// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import MentionSuggestions from '../src/components/MentionSuggestions.vue'
import { api } from '../src/api/client'
import { chat } from '../src/stores/chat'

let unmount: (() => void) | undefined
afterEach(() => {
  unmount?.()
  chat.reset()
  api.sessions.clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

it('requests only 20 server-matched members on first @ and each changed query', async () => {
  api.sessions.write({ uid: '42', session_id: '1' } as never)
  const call = vi.spyOn(api, 'call')
    .mockResolvedValueOnce({
      items: [
        { member_uid: '43', alias: '研发🍀', nickname: 'Lin' },
        { member_uid: '44', alias: '运营' },
      ],
      can_mention_all: true,
    } as never)
    .mockResolvedValueOnce({
      items: [{ member_uid: '43', alias: '研发🍀', nickname: 'Lin' }],
      can_mention_all: true,
    } as never)
  const open = ref(false)
  const query = ref('')
  const selected: string[] = []
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () =>
      h(MentionSuggestions, {
        convId: '90',
        memberVersion: '1',
        open: open.value,
        query: query.value,
        onSelect: (member) => selected.push(member.uid),
      }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  expect(call).not.toHaveBeenCalled()
  open.value = true
  await vi.waitFor(() => expect(host.querySelectorAll('.mention-option')).toHaveLength(3))
  expect(call).toHaveBeenCalledWith('api/group/member_search', { conv_id: '90', keyword: '' })
  expect(host.textContent).toContain('@所有人')
  query.value = '研发'
  await vi.waitFor(() => expect(call).toHaveBeenCalledWith('api/group/member_search', {
    conv_id: '90', keyword: '研发',
  }))
  await vi.waitFor(() => expect(host.querySelectorAll('.mention-option')).toHaveLength(1))
  host.querySelector<HTMLElement>('.mention-option')!.click()
  expect(selected).toEqual(['43'])
})

it('hides @all when the current group policy does not allow this member', async () => {
  vi.spyOn(api, 'call').mockResolvedValue({
    items: [{ member_uid: '43', alias: '小林' }],
    can_mention_all: false,
  } as never)
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({
    render: () => h(MentionSuggestions, {
      convId: '90', memberVersion: '1', open: true, query: '',
    }),
  })
  app.mount(host)
  unmount = () => app.unmount()
  await vi.waitFor(() => expect(host.textContent).toContain('小林'))
  expect(host.textContent).not.toContain('@所有人')
})

it('keeps the last member visible after keyboard wraparound and resizing', async () => {
  let resize!: () => void
  const disconnect = vi.fn()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(private callback: () => void) {}
      observe(target: Element) {
        if (target.matches('.mention-suggestions')) resize = this.callback
      }
      disconnect = disconnect
    },
  )
  vi.spyOn(api, 'call').mockResolvedValue({
    items: Array.from({ length: 20 }, (_, index) => ({
      member_uid: String(index + 100),
      alias: '成员' + index,
    })),
  } as never)
  const host = document.createElement('div')
  document.body.append(host)
  const selected = vi.fn()
  const app = createApp(MentionSuggestions, {
    convId: '90',
    memberVersion: '1',
    open: true,
    query: '',
    onSelect: selected,
  })
  const picker = app.mount(host) as InstanceType<typeof MentionSuggestions>
  unmount = () => app.unmount()
  await vi.waitFor(() => expect(host.querySelectorAll('.mention-option')).toHaveLength(20))
  const last = host.querySelector<HTMLElement>('.mention-option:last-child')!
  const scroll = vi.spyOn(last, 'scrollIntoView')
  picker.move(-1)
  await nextTick()
  expect(scroll).toHaveBeenCalledWith({ block: 'nearest' })
  scroll.mockClear()
  resize()
  expect(scroll).toHaveBeenCalledWith({ block: 'nearest' })
  picker.choose()
  expect(selected).toHaveBeenCalledWith({ uid: '119', name: '成员19' })
  app.unmount()
  unmount = undefined
  expect(disconnect).toHaveBeenCalled()
})
