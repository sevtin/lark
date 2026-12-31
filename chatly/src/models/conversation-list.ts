import type { Conversation } from './chat'

export function conversationSettingsMenu(item: Conversation, muted: boolean, disabled: boolean) {
  const pinned = !!item.settings.pinned_order
  return [
    { label: pinned ? '取消置顶' : '置顶会话', key: pinned ? 'unpin' : 'pin', disabled },
    { label: muted ? '关闭免打扰' : '消息免打扰', key: muted ? 'unmute' : 'mute', disabled },
  ]
}

export function compareConversations(a: Conversation, b: Conversation): number {
  const ap = Number(a.settings.pinned_order || 0),
    bp = Number(b.settings.pinned_order || 0)
  if (!!ap !== !!bp) return ap ? -1 : 1
  const time = Number(a.last?.srv_ts || 0) - Number(b.last?.srv_ts || 0)
  if (time) return -time
  const ai = BigInt(a.conversation.conv_id),
    bi = BigInt(b.conversation.conv_id)
  return ai === bi ? 0 : ai > bi ? -1 : 1
}

// Existing rows stay sorted; only changed rows are sorted, then merged linearly.
export function mergeConversations(
  current: Conversation[],
  changed: Conversation[],
  removed: string[],
): Conversation[] {
  const replacements = new Map(changed.map((item) => [item.conversation.conv_id, item]))
  const discarded = new Set([...removed, ...replacements.keys()])
  const kept = current.filter((item) => !discarded.has(item.conversation.conv_id))
  const incoming = [...replacements.values()].sort(compareConversations)
  const result: Conversation[] = []
  let a = 0,
    b = 0
  while (a < kept.length || b < incoming.length) {
    if (
      b >= incoming.length ||
      (a < kept.length && compareConversations(kept[a]!, incoming[b]!) <= 0)
    )
      result.push(kept[a++]!)
    else result.push(incoming[b++]!)
  }
  return result
}
