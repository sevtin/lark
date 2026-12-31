// @vitest-environment happy-dom
import { afterEach, expect, it, vi } from 'vitest'
import { effectScope, nextTick } from 'vue'
import { chat } from '../src/stores/chat'
import { canForwardMessage, useMessageSelection } from '../src/composables/useMessageSelection'
import { message, conversation } from './helpers/message-fixture'

let stop = () => {}
afterEach(() => {
  stop()
  chat.reset()
  vi.restoreAllMocks()
})
function install() {
  chat.selected = conversation()
  const scope = effectScope()
  const selection = scope.run(useMessageSelection)!
  stop = () => scope.stop()
  return selection
}
it('orders selected messages by sequence and removes revoked or deleted sources', async () => {
  const selection = install()
  chat.history.records = [message('3'), message('1'), message('2')]
  selection.toggleMessage(message('3'))
  selection.toggleMessage(message('1'))
  expect(selection.selectedMessages.value.map((item) => item.msg_seq)).toEqual(['1', '3'])
  selection.forwardSelection()
  expect(selection.forwardMessages.value?.map((item) => item.msg_seq)).toEqual(['1', '3'])
  chat.history.records = [{ ...message('1'), status: 1 }]
  await nextTick()
  expect(selection.selectedMessages.value).toHaveLength(0)
  expect(selection.selectedMessageIDs.value.size).toBe(0)
})
it('limits selection to 100 and clears it when switching conversations', async () => {
  const selection = install()
  chat.history.records = Array.from({ length: 101 }, (_, index) => message(String(index + 1)))
  for (const item of chat.messages) selection.toggleMessage(item)
  expect(selection.selectedMessageIDs.value.size).toBe(100)
  selection.selectingMessages.value = true
  selection.forwardSelection()
  chat.selected = conversation('91')
  await nextTick()
  expect(selection.selectedMessageIDs.value.size).toBe(0)
  expect(selection.selectingMessages.value).toBe(false)
  expect(selection.forwardMessages.value).toBeNull()
})

it('never selects or forwards an existing forwarded message', () => {
  expect(canForwardMessage({ ...message('1'), msg_type: 7 })).toBe(false)
  expect(canForwardMessage({ ...message('1'), forward_parent_id: '100' })).toBe(false)
})
