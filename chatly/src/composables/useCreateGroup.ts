import { useMessage } from 'naive-ui'
import { api } from '../api/client'
import { chat } from '../stores/chat'
import { field } from './actions'
import { useActionScope } from './useActionScope'

/** Shared create form for the message menu and the contacts group list. */
export function useCreateGroup(onCreated: () => void) {
  const toast = useMessage()
  const { openAction, captureScope } = useActionScope(() => chat.authenticated)
  function createGroup() {
    openAction({
      title: '发起群聊',
      description: '填写群聊名称，也可以邀请好友一起加入。',
      submitLabel: '创建群聊',
      fields: [
        field('conv_name', '群聊名称', 'text', true),
        field('about', '群简介', 'textarea'),
        { ...field('member_uids', '邀请好友', 'members'), selectAll: true, max: 10000 },
      ],
      initial: { member_uids: [] },
      submit: async (values) => {
        const isCurrent = captureScope()
        const result = await api.call('api/group/create', values)
        const group = result.conversation
        if (!isCurrent()) return
        if (result.queued_member_count)
          toast.info(
            `群聊已创建，${result.queued_member_count} 位好友将在后台加入，可在群资料中查看成员任务进度。`,
          )
        try {
          await Promise.all([chat.loadSocial(), chat.refreshConversations([group.conv_id])])
        } catch (error) {
          // Creation has already committed; a list failure must not invite a duplicate submission.
          if (isCurrent()) toast.warning(`群聊已创建，列表刷新失败：${(error as Error).message}`)
        }
        if (!isCurrent()) return
        await chat.openConversation(group.conv_id, 2, group.conv_name, group.avatar)
        if (isCurrent()) onCreated()
      },
    })
  }
  return { createGroup }
}
