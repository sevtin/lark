<script setup lang="ts">
import { NButton } from 'naive-ui'
import { CircleAlert } from '@lucide/vue'
import Avatar from './Avatar.vue'
import { timeLabel, type PendingMessage, type Profile } from '../models/chat'
defineProps<{ pending: PendingMessage; profile: Profile | null }>()
const emit = defineEmits<{ retry: [id: string] }>()
</script>
<template>
  <div class="message-row own">
    <Avatar
      :name="profile?.nickname || '我'"
      :src="profile?.avatar_small || profile?.avatar_medium || profile?.avatar_large"
      :size="35"
    />
    <div class="message-stack">
      <span class="message-sender">{{ profile?.nickname || '我' }}</span>
      <div class="pending-content">
        <n-button
          v-if="pending.state === 'needs_confirmation'"
          circle
          quaternary
          type="error"
          size="small"
          aria-label="查询消息发送结果"
          :title="pending.error || '查询原请求的执行结果'"
          @click="emit('retry', pending.id)"
        >
          <template #icon><CircleAlert :size="20" /></template>
        </n-button>
        <div class="message-bubble">
          <div class="message-text">{{ pending.text }}</div>
        </div>
      </div>
      <p
        v-if="pending.state === 'failed' || pending.state === 'needs_confirmation'"
        class="message-send-error"
        role="alert"
      >
        {{ pending.error || '尚无执行结果，请查询原请求状态' }}
      </p>
      <div class="message-meta">
        <time>{{ timeLabel(pending.sent_ts) }}</time>
        <span>
          {{
            pending.state === 'queued'
              ? '等待发送'
              : pending.state === 'sending'
                ? '发送中…'
                : pending.state === 'accepted' || pending.state === 'needs_confirmation'
                  ? pending.state === 'needs_confirmation'
                    ? '结果未知，等待确认'
                    : '已接收，等待确认'
                  : '发送失败'
          }}
        </span>
        <n-button
          v-if="pending.state === 'needs_confirmation'"
          text
          type="error"
          size="tiny"
          :title="pending.error"
          @click="emit('retry', pending.id)"
        >
          查询结果
        </n-button>
      </div>
    </div>
  </div>
</template>
<style scoped>
.pending-content {
  display: flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  min-width: 0;
}
.pending-content > .n-button {
  flex-shrink: 0;
}
.pending-content > .message-bubble {
  min-width: 0;
}
.message-send-error {
  margin: 6px 3px 0;
  color: var(--danger);
  font-size: 12px;
  line-height: 1.6;
  overflow-wrap: anywhere;
}
</style>
