import { ref } from 'vue'
import { pb_msg } from '../api/contracts'

// 仅用于“你”的展示替换，不参与授权或修改服务端快照。
export const relationViewer = ref('')
function tipOf(message: Pick<pb_msg.Message, 'msg_type' | 'body'>): pb_msg.OperationTipMsg | null {
  if (message.msg_type !== pb_msg.MsgType.MSG_TYPE_OPERATION_TIP) return null
  try {
    const tip = JSON.parse(message.body) as pb_msg.OperationTipMsg
    return tip.relation_tip?.actor &&
      !tip.code &&
      [
        pb_msg.MsgOperation.MSG_OPERATION_FRIEND_ESTABLISHED,
        pb_msg.MsgOperation.MSG_OPERATION_GROUP_MEMBER_INVITED,
        pb_msg.MsgOperation.MSG_OPERATION_GROUP_MEMBER_JOINED,
      ].includes(tip.operation)
      ? tip
      : null
  } catch {
    return null
  }
}
export function isRelationTip(message: Pick<pb_msg.Message, 'msg_type' | 'body'>): boolean {
  return tipOf(message) !== null
}
export function relationTipText(
  message: Pick<pb_msg.Message, 'msg_type' | 'body'>,
  viewer = relationViewer.value,
): string {
  const tip = tipOf(message)
  if (!tip) return ''
  const data = tip.relation_tip!
  const name = (user: pb_msg.OperationUser) =>
    user.uid === viewer ? '你' : user.display_name || user.uid
  const actor = name(data.actor)
  const members = data.members || []
  switch (tip.operation) {
    case pb_msg.MsgOperation.MSG_OPERATION_FRIEND_ESTABLISHED:
      return '你们已成为好友，可以开始聊天了'
    case pb_msg.MsgOperation.MSG_OPERATION_GROUP_MEMBER_JOINED:
      return `${actor}加入群聊`
    case pb_msg.MsgOperation.MSG_OPERATION_GROUP_MEMBER_INVITED: {
      const visible = members.slice(0, 3).map(name)
      const rest = members.length - visible.length
      const targets = `${visible.join('、')}${rest > 0 ? `等 ${members.length} 人` : ''}`
      return `${actor}邀请${targets}加入群聊`
    }
  }
  return ''
}
