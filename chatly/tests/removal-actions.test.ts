// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, ref } from 'vue'
import { NMessageProvider } from 'naive-ui'
import { useComposer } from '../src/composables/useComposer'
import { useChatActions } from '../src/composables/useChatActions'
import { actionDialog } from '../src/composables/actions'
import { chat } from '../src/stores/chat'
import { api } from '../src/api/client'
import type { Conversation, Message } from '../src/models/chat'
let dispose: (() => void) | undefined
afterEach(() => {
  dispose?.()
  chat.reset()
  actionDialog.show = false
  vi.restoreAllMocks()
  document.body.innerHTML = ''
})
it('closes an open editor and prevents a late upload from sending after removal', async () => {
  vi.spyOn(api.sessions, 'read').mockReturnValue({ uid: '42', session_id: '1' } as never)
  vi.spyOn(chat, 'loadSocial').mockResolvedValue(undefined)
  chat.selected = {
    conversation: { conv_id: '9', conv_type: 2, member_ver: '3' },
    settings: { member_status: 0 },
    unread_count: 0,
  } as Conversation
  let completeUpload!: (data: never) => void
  const request = vi.spyOn(api, 'call').mockImplementation(async (endpoint) => {
    if (endpoint === 'api/oss/upload_file')
      return (await new Promise((resolve) => {
        completeUpload = resolve
      })) as never
    throw new Error('not a member')
  })
  let composer!: ReturnType<typeof useComposer>
  let actions!: ReturnType<typeof useChatActions>
  const Harness = defineComponent({
    setup() {
      composer = useComposer(ref(null))
      actions = useChatActions()
      return () => h('div')
    },
  })
  const app = createApp({ render: () => h(NMessageProvider, null, { default: () => h(Harness) }) })
  const host = document.createElement('div')
  document.body.append(host)
  app.mount(host)
  dispose = () => app.unmount()
  actions.messageAction('update', {
    conv_id: '9',
    conv_type: 2,
    msg_type: 1,
    sender_uid: '42',
    msg_seq: '1',
    body: '{"content":"before"}',
  } as Message)
  expect(actionDialog.show).toBe(true)
  const upload = composer.sendAttachment(new File(['data'], 'file.txt', { type: 'text/plain' }))
  chat.receiveEvent({
    id: '900',
    kind: 'group_member_removed',
    conv_id: '9',
    member_uid: '42',
    member_ver: '4',
  })
  expect(actionDialog.show).toBe(false)
  completeUpload({ resource_id: 'file', size_bytes: 4, mime_type: 'text/plain' } as never)
  await upload
  expect(
    request.mock.calls.some(
      ([endpoint]) => endpoint === 'api/msg/send' || endpoint === 'api/msg/update',
    ),
  ).toBe(false)
  expect(chat.pending).toHaveLength(0)
})
