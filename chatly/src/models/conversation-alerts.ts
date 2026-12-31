import type { Conversation } from './chat'

// 浏览器定时器单次最多等待有符号 32 位毫秒数。
const maxTimerDelayMs = 2 ** 31 - 1

/** 只维护导航角标。免打扰不改变会话未读数和服务端已读位置。 */
export class ConversationAlerts {
  private total = 0n
  private contributions = new Map<string, bigint>()
  private timers = new Map<string, () => void>()

  get count() {
    return Number(this.total)
  }

  isMuted(item: Conversation) {
    return (
      this.timers.has(item.conversation.conv_id) || Number(item.settings.mute_until_ts) > Date.now()
    )
  }

  update(item: Conversation) {
    const id = item.conversation.conv_id
    this.remove(id)
    const until = Number(item.settings.mute_until_ts || 0)
    // 永久免打扰使用 uint64 最大值，超出 JS 的安全整数范围，不创建定时器。
    if (!Number.isSafeInteger(until)) return
    const remaining = until - Date.now()
    if (remaining > 0) {
      const timer = setTimeout(
        () => {
          if (this.timers.get(id) === cancel) this.update(item)
        },
        Math.min(remaining, maxTimerDelayMs),
      )
      const cancel = () => clearTimeout(timer)
      this.timers.set(id, cancel)
      return
    }
    if (item.unread_count) {
      const count = BigInt(item.unread_count)
      this.contributions.set(id, count)
      this.total += count
    }
  }

  remove(id: string) {
    // 后台页面可能延迟触发到期回调，扣减只依据上次实际计入的数量。
    const previous = this.contributions.get(id)
    if (previous !== undefined) {
      this.total -= previous
      this.contributions.delete(id)
    }
    const cancel = this.timers.get(id)
    if (cancel) {
      cancel()
      this.timers.delete(id)
    }
  }

  clear() {
    for (const cancel of this.timers.values()) cancel()
    this.timers.clear()
    this.contributions.clear()
    this.total = 0n
  }
}
