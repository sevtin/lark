import type { Message, PendingMessage } from './chat'

export type TimelineEntry =
  | { key: string; type: 'message'; message: Message; showTime: boolean }
  | { key: string; type: 'pending'; pending: PendingMessage }

export function messageTimeline(messages: Message[], pending: PendingMessage[]): TimelineEntry[] {
  return [
    ...messages.map((message, index): TimelineEntry => ({
      key: `message:${message.conv_id}:${message.msg_seq}`,
      type: 'message',
      message,
      showTime:
        message.status !== 1 &&
        (index === 0 || Number(message.srv_ts) - Number(messages[index - 1]?.srv_ts) > 300000),
    })),
    ...pending.map((item): TimelineEntry => ({
      key: `pending:${item.id}`,
      type: 'pending',
      pending: item,
    })),
  ]
}
