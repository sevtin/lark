import { computed, ref, watch } from 'vue'
import { chat } from '../stores/chat'
import { api } from '../api/client'
import { pb_msg } from '../api/contracts'
import { maxForwardMessages } from '../api/forward'
import type { Message } from '../models/chat'

export function canForwardMessage(message: Message): boolean {
  return (
    message.status === pb_msg.MsgStatus.MSG_STATUS_NORMAL &&
    message.msg_type >= pb_msg.MsgType.MSG_TYPE_TEXT &&
    message.msg_type <= pb_msg.MsgType.MSG_TYPE_LINK &&
    message.msg_type !== pb_msg.MsgType.MSG_TYPE_MERGE_FORWARD &&
    (!message.forward_parent_id || message.forward_parent_id === '0')
  )
}

/** 选择跟随当前会话的已加载消息，撤回、删除或切换身份后不能继续提交旧选择。 */
export function useMessageSelection() {
  const selectingMessages = ref(false)
  const selectedMessageIDs = ref(new Set<string>())
  const forwardMessages = ref<Message[] | null>(null)
  const selectedMessages = computed(() =>
    chat.messages
      .filter(
        (message) => selectedMessageIDs.value.has(message.srv_msg_id) && canForwardMessage(message),
      )
      .sort((left, right) => (BigInt(left.msg_seq) < BigInt(right.msg_seq) ? -1 : 1)),
  )
  function cancelMessageSelection() {
    selectingMessages.value = false
    selectedMessageIDs.value = new Set()
  }
  function toggleMessage(message: Message) {
    if (!canForwardMessage(message)) return
    if (selectedMessageIDs.value.has(message.srv_msg_id))
      selectedMessageIDs.value.delete(message.srv_msg_id)
    else if (selectedMessageIDs.value.size < maxForwardMessages)
      selectedMessageIDs.value.add(message.srv_msg_id)
  }
  function forwardSelection() {
    if (selectedMessages.value.length)
      forwardMessages.value = selectedMessages.value.map((message) => ({ ...message }))
  }
  watch(
    () =>
      `${chat.authenticated}:${chat.uid}:${api.sessions.read()?.uid}:${api.sessions.read()?.session_id}:${chat.selected?.conversation.conv_id}:${chat.canWrite()}`,
    () => {
      cancelMessageSelection()
      forwardMessages.value = null
    },
    { flush: 'sync' },
  )
  watch(
    () => chat.messages,
    () => {
      const valid = new Set(
        chat.messages.filter(canForwardMessage).map((message) => message.srv_msg_id),
      )
      selectedMessageIDs.value = new Set(
        [...selectedMessageIDs.value].filter((id) => valid.has(id)),
      )
    },
    { deep: true },
  )
  return {
    selectingMessages,
    selectedMessageIDs,
    selectedMessages,
    forwardMessages,
    toggleMessage,
    cancelMessageSelection,
    forwardSelection,
  }
}
