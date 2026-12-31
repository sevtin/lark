<script setup lang="ts">
import type { ContactCardSnapshot } from '../models/contact'
import FundingMessageCard from './FundingMessageCard.vue'
import { relationTipText } from '../models/relation-tip'

import { computed, ref, watch } from 'vue'
import { NButton, NImage } from 'naive-ui'
import { FileText, MapPin, Link, Contact, Users, Layers, Download } from '@lucide/vue'
import { resourceUrl } from '../api/app-config'
import { bodyOf, safeUrl, preview, type Message } from '../models/chat'
const props = defineProps<{ message: Message }>()
const body = computed(() => bodyOf(props.message))
const forwardItems = computed<Message[]>(() =>
  Array.isArray(body.value.items) ? body.value.items : [],
)
const url = computed(() =>
  resourceUrl(body.value.source?.object?.resource_id || body.value.source?.resource_id),
)
const cover = computed(() => resourceUrl(body.value.cover?.object?.resource_id))
const failed = ref(false)
watch([url, () => props.message.msg_seq], () => {
  failed.value = false
})
function mediaError(event: Event) {
  const source = (event.target as HTMLElement)?.getAttribute('src')
  if (source === url.value) failed.value = true
}
const emit = defineEmits<{
  inspectForward: [message: Message]
  card: [id: string, type: number, snapshot?: ContactCardSnapshot]
}>()
</script>
<template>
  <span v-if="message.status === 1" class="recalled">此消息已撤回</span>
  <template v-else>
    <div v-if="[1, 6].includes(message.msg_type)" class="message-text">{{ body.content }}</div>
    <div v-else-if="failed && url" class="media-message" role="status">
      <span>资源加载失败</span>
      <n-button text type="primary" @click="failed = false">重新加载</n-button>
      <p v-if="body.caption">{{ body.caption }}</p>
    </div>
    <div v-else-if="message.msg_type === 2" class="image-message">
      <n-image
        v-if="url"
        :key="url"
        :src="url"
        @error="mediaError"
        :alt="body.caption || '聊天图片'"
        :width="240"
        :img-props="{ style: 'max-width:100%;border-radius:10px;display:block' }"
      />
      <span v-else>图片暂不可用</span>
      <p v-if="body.caption">{{ body.caption }}</p>
    </div>
    <div v-else-if="message.msg_type === 3" class="media-message">
      <audio v-if="url" :key="url" controls :src="url" preload="metadata" @error="mediaError" />
      <span v-else>资源地址不可用</span>
      <small>{{ Math.ceil(Number(body.duration_ms) / 1000) }} 秒</small>
    </div>
    <div v-else-if="message.msg_type === 4" class="media-message">
      <video
        v-if="url"
        controls
        :key="url"
        :src="url"
        @error="mediaError"
        :poster="cover"
        preload="metadata"
        style="max-width: 300px; width: 100%"
      />
      <span v-else>资源地址不可用</span>
      <p>{{ body.caption }}</p>
    </div>
    <a
      v-else-if="message.msg_type === 5 && url"
      class="file-message"
      :href="url"
      target="_blank"
      rel="noopener noreferrer"
      :download="body.file_name"
    >
      <span class="file-icon"><FileText :size="27" /></span>
      <span class="grow">
        <b>{{ body.file_name || '文件' }}</b>
        <small>{{ (Number(body.source?.size_bytes || 0) / 1024).toFixed(1) }} KB</small>
      </span>
      <Download :size="16" />
    </a>
    <div v-else-if="message.msg_type === 5" class="file-message">
      <FileText />
      资源地址不可用
    </div>
    <div v-else-if="message.msg_type === 7" class="forward-card">
      <div class="section-line">
        <Layers :size="20" />
        <b>{{ body.title || '聊天记录' }}</b>
      </div>
      <div v-for="item in forwardItems.slice(0, 3)" :key="item.srv_msg_id" class="forward-preview">
        {{ item.sender_name || '用户' }}：{{ preview(item) }}
      </div>
      <n-button text type="primary" @click="emit('inspectForward', message)">
        查看聊天记录 · {{ body.items?.length || 0 }} 条
      </n-button>
    </div>
    <button
      v-else-if="message.msg_type === 8"
      class="content-card contact-message-card"
      @click="
        emit('card', body.target_id, body.card_type, {
          display_name: body.display_name,
          description: body.description,
        })
      "
    >
      <span class="contact-card-main">
        <span class="contact-card-copy">
          <b>{{ body.display_name || '未命名名片' }}</b>
          <span v-if="body.description" class="contact-card-description">
            {{ body.description }}
          </span>
        </span>
        <span class="contact-card-icon">
          <Contact v-if="body.card_type === 1" :size="24" />
          <Users v-else :size="24" />
        </span>
      </span>
      <small>{{ body.card_type === 1 ? '个人名片' : '群聊名片' }}</small>
    </button>
    <a
      v-else-if="message.msg_type === 9"
      class="content-card"
      :href="`https://www.openstreetmap.org/?mlat=${Number(body.latitude)}&mlon=${Number(body.longitude)}#map=16/${Number(body.latitude)}/${Number(body.longitude)}`"
      target="_blank"
      rel="noopener noreferrer"
    >
      <MapPin :size="25" />
      <b>{{ body.title }}</b>
      <p>{{ body.address }}</p>
      <small>{{ body.latitude }}, {{ body.longitude }}</small>
    </a>
    <a
      v-else-if="message.msg_type === 10"
      class="content-card"
      :href="safeUrl(body.url)"
      target="_blank"
      rel="noopener noreferrer"
    >
      <Link :size="25" />
      <b>{{ body.title || body.url }}</b>
      <p>{{ body.description }}</p>
      <small>{{ body.site_name || body.url }}</small>
    </a>
    <p v-else-if="message.msg_type === 11" class="muted">
      {{ relationTipText(message) || body.msg || '会话状态已更新' }}
    </p>
    <FundingMessageCard
      v-else-if="message.msg_type >= 12 && message.msg_type <= 17"
      :message="message"
    />
    <p v-else>暂不支持的消息类型</p>
  </template>
</template>

<style scoped>
.forward-preview {
  max-width: 300px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
  color: var(--text-muted);
  font-size: 12px;
  padding-block: 3px;
}
</style>
