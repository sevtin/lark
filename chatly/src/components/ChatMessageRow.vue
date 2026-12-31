<script setup lang="ts">
import type { ContactCardSnapshot } from '../models/contact'
import { NDropdown, NCheckbox } from 'naive-ui'
import { Check, MoreHorizontal } from '@lucide/vue'
import Avatar from './Avatar.vue'
import MessageContent from './MessageContent.vue'
import { timeLabel, type Message } from '../models/chat'

defineProps<{
  message: Message
  showTime: boolean
  own: boolean
  selecting?: boolean
  selected?: boolean
  selectable?: boolean
  readStatus?: '已读' | '未读'
  name: string
  avatar?: string
  recallText: string
  menu: { label: string; key: string }[]
}>()
const emit = defineEmits<{
  inspectForward: [message: Message]
  toggle: []
  action: [key: string]
  card: [id: string, type: number, snapshot?: ContactCardSnapshot]
}>()
function selectAction(key: string | number) {
  emit('action', String(key))
}
</script>
<template>
  <div v-if="showTime" class="time-separator">{{ timeLabel(message.srv_ts, true) }}</div>
  <div v-if="message.status === 1" class="message-row recalled-message" role="status">
    {{ recallText }}
  </div>
  <div v-else class="message-row" :class="{ own, system: message.msg_type === 11 }">
    <n-checkbox
      v-if="selecting && message.msg_type !== 11"
      :checked="selected"
      :disabled="!selectable"
      aria-label="选择消息"
      @update:checked="emit('toggle')"
    />
    <Avatar v-if="message.msg_type !== 11" :name="name" :src="avatar" :size="35" />
    <div class="message-stack">
      <span v-if="message.msg_type !== 11" class="message-sender">{{ name }}</span>
      <div
        class="message-bubble"
        :class="{
          'attachment-bubble': [2, 3, 4].includes(message.msg_type),
          'contact-card-bubble': message.msg_type === 8,
          'funding-card-bubble': message.msg_type >= 12 && message.msg_type <= 17,
        }"
      >
        <small v-if="Number(message.reply_seq)" class="reply-reference">
          回复消息 #{{ message.reply_seq }}
        </small>
        <MessageContent
          :message="message"
          @inspect-forward="emit('inspectForward', $event)"
          @card="(id, type, snapshot) => emit('card', id, type, snapshot)"
        />
      </div>
      <div class="message-meta">
        <time>{{ timeLabel(message.srv_ts) }}</time>
        <span v-if="message.conv_type !== 1 && message.visibility_scope === 1">部分成员可见</span>
        <span
          v-if="readStatus"
          class="message-read-status"
          :class="{ read: readStatus === '已读' }"
        >
          {{ readStatus }}
        </span>
        <span v-else-if="own" title="已确认写入服务端"><Check :size="12" /></span>
      </div>
    </div>
    <n-dropdown v-if="menu.length" trigger="click" :options="menu" @select="selectAction">
      <button class="message-more icon-button" aria-label="消息操作">
        <MoreHorizontal :size="17" />
      </button>
    </n-dropdown>
  </div>
</template>

<style scoped>
.message-bubble.funding-card-bubble {
  padding: 0;
  border: 0;
  background: transparent;
  box-shadow: none;
  overflow: hidden;
  border-radius: 11px;
}
.message-read-status.read {
  color: var(--primary);
}
</style>
