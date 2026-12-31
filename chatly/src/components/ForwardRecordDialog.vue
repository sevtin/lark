<script setup lang="ts">
import type { ContactCardSnapshot } from '../models/contact'
import { computed } from 'vue'
import { NModal } from 'naive-ui'
import Avatar from './Avatar.vue'
import MessageContent from './MessageContent.vue'
import VirtualCollection from './VirtualCollection.vue'
import { bodyOf, timeLabel, type Message } from '../models/chat'
const props = defineProps<{ message: Message | null }>()
const emit = defineEmits<{
  close: []
  card: [id: string, type: number, snapshot?: ContactCardSnapshot]
}>()
const body = computed(() => (props.message ? bodyOf(props.message) : {}))
const forwardItems = computed<Message[]>(() =>
  Array.isArray(body.value.items) ? body.value.items : [],
)
</script>
<template>
  <n-modal
    :show="!!message"
    @update:show="!$event && emit('close')"
    class="forward-record-dialog"
    preset="card"
    :title="body.title || '聊天记录'"
    style="
      width: 680px;
      max-width: calc(100vw - 32px);
      max-height: calc(100dvh - 32px);
      overflow: auto;
    "
  >
    <VirtualCollection
      :items="forwardItems"
      :item-key="(item) => item.srv_msg_id"
      :item-size="80"
      item-resizable
      height="min(60dvh, 560px)"
    >
      <template #default="{ item }">
        <div class="forward-detail">
          <div class="forward-author">
            <Avatar :name="item.sender_name || '用户'" :src="item.sender_avatar" :size="32" />
            <div>
              <b>{{ item.sender_name || '用户' }}</b>
              <time>{{ timeLabel(item.srv_ts, true) }}</time>
            </div>
          </div>
          <MessageContent
            v-if="item.msg_type !== 7"
            :message="item"
            @card="(id, type, snapshot) => emit('card', id, type, snapshot)"
          />
        </div>
      </template>
    </VirtualCollection>
  </n-modal>
</template>
<style scoped>
.forward-detail {
  padding: 12px;
  border-bottom: 1px solid var(--border);
}
.forward-detail > p {
  margin: 0 0 8px;
  font-size: 12px;
}
.forward-author {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 10px;
}
.forward-author > div {
  display: flex;
  flex-direction: column;
  gap: 3px;
}
.forward-author b {
  font-size: 13px;
}
.forward-author time {
  font-size: 11px;
  color: var(--text-secondary);
}
</style>
