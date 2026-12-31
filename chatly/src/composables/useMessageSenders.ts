import { computed } from 'vue'
import { chat } from '../stores/chat'
import { messageSender } from '../models/sender'
import type { Message } from '../models/chat'

/** Rebuild the local friend index only when the friend list changes; resolve each sender by UID. */
export function useMessageSenders() {
  const friendsByUID = computed(
    () =>
      new Map(
        chat.friends
          .filter((friend) => !Number(friend.deleted_ts))
          .map((friend) => [friend.friend_uid, friend]),
      ),
  )
  function sender(
    message: Pick<Message, 'sender_uid' | 'sender_name' | 'sender_avatar' | 'conv_type'>,
  ) {
    const friend = friendsByUID.value.get(message.sender_uid)
    return messageSender(
      message,
      chat.profile?.uid === message.sender_uid
        ? chat.profile
        : chat.profiles[message.sender_uid] ||
            (friend && {
              nickname: friend.nickname,
              avatar_small: friend.avatar_small,
              avatar_medium: '',
              avatar_large: '',
            }),
      message.conv_type === 1 ? friend?.remark : message.sender_name,
    )
  }
  function recallActorName(message: Message) {
    const uid = message.recalled_by || message.sender_uid
    const name = sender({
      conv_type: message.conv_type,
      sender_uid: uid,
      sender_name: uid === message.sender_uid ? message.sender_name : '',
      sender_avatar: '',
    }).name
    return name === uid ? '' : name
  }
  return { sender, recallActorName }
}
