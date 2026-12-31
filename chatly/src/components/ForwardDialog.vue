<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { NModal, NInput, NCheckbox, NButton, NAlert, NRadioGroup, NRadioButton } from 'naive-ui'
import { chat } from '../stores/chat'
import { api, sameSession, type Session } from '../api/client'
import { forwardBatch, maxForwardTargets, type ForwardTarget } from '../api/forward'
import { pb_msg } from '../api/contracts'
import type { Message } from '../models/chat'
import VirtualCollection from './VirtualCollection.vue'

const props = defineProps<{ messages: Message[] | null }>()
const emit = defineEmits<{ close: [] }>()
const targets = shallowRef<ForwardTarget[]>([])
const selected = ref(new Set<string>())
const search = ref('')
const title = ref('分享的聊天记录')
const mode = ref(pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL)
let batchSources: Message[] = []
let batchMode = pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL
let batchTargets: ForwardTarget[] = []
let batchRequestID = ''
const batchState = ref<'idle' | 'pending' | 'accepted'>('idle')
const running = ref(false)
const stopping = ref(false)
const error = ref('')
let dialogRevision = 0
let batchTitle = ''
let batchOwner: Session | null = null
const visibleTargets = computed(() => {
  const needle = search.value.trim().toLowerCase()
  return needle
    ? targets.value.filter((target) => target.label.toLowerCase().includes(needle))
    : targets.value
})
watch(
  () => props.messages,
  (messages) => {
    dialogRevision++
    running.value = false
    if (!messages) {
      stopping.value = true
      return
    }
    targets.value = [
      ...new Map(
        chat.conversations
          .filter(
            (item) =>
              [1, 2].includes(item.conversation.conv_type) &&
              chat.canWrite(item.conversation.conv_id, item),
          )
          .map((item) => [
            item.conversation.conv_id,
            {
              conv_id: item.conversation.conv_id,
              conv_type: item.conversation.conv_type,
              label: item.title || item.conversation.conv_name || '聊天',
            },
          ]),
      ).values(),
    ]
    selected.value = new Set()
    search.value = ''
    title.value = '分享的聊天记录'
    mode.value = pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL
    batchTargets = []
    batchRequestID = ''
    batchState.value = 'idle'
    error.value = ''
    stopping.value = false
  },
  { immediate: true },
)
function selectAll(checked: boolean) {
  selected.value = new Set(checked ? targets.value.map((target) => target.conv_id) : [])
}
function selectOne(id: string, checked: boolean) {
  if (checked) selected.value.add(id)
  else selected.value.delete(id)
}
async function submit() {
  if (running.value || !props.messages?.length || !selected.value.size) return
  if (selected.value.size > maxForwardTargets) {
    error.value = `每次最多转发到 ${maxForwardTargets} 个会话`
    return
  }
  if (batchState.value === 'idle') {
    batchTitle = title.value
    batchMode = mode.value
    batchSources = props.messages.map((message) => ({ ...message }))
    batchOwner = api.sessions.read()
    batchRequestID = crypto.randomUUID()
    batchTargets = targets.value.filter((target) => selected.value.has(target.conv_id))
    batchState.value = 'pending'
  }
  if (!sameSession(api.sessions.read(), batchOwner)) {
    error.value = '登录账号已变化，请重新打开转发窗口'
    return
  }
  const revision = dialogRevision
  const owner = batchOwner
  running.value = true
  stopping.value = false
  error.value = ''
  try {
    const accepted = await forwardBatch(
      batchTargets,
      batchRequestID,
      batchSources,
      batchTitle,
      batchMode,
      () =>
        revision === dialogRevision && !stopping.value && sameSession(api.sessions.read(), owner),
    )
    if (revision === dialogRevision && accepted) batchState.value = 'accepted'
  } catch (cause) {
    if (revision === dialogRevision) error.value = (cause as Error).message
  } finally {
    if (revision === dialogRevision) running.value = false
  }
}
onBeforeUnmount(() => {
  stopping.value = true
})
</script>
<template>
  <n-modal
    :show="!!messages"
    class="forward-dialog"
    preset="card"
    title="转发消息"
    style="
      width: 520px;
      max-width: calc(100vw - 32px);
      max-height: calc(100dvh - 32px);
      overflow: auto;
    "
    :mask-closable="!running"
    :close-on-esc="!running"
    :closable="!running"
    @update:show="!$event && emit('close')"
  >
    <n-alert v-if="error" type="error">{{ error }}</n-alert>
    <p class="muted">已选 {{ messages?.length || 0 }} 条消息</p>
    <n-radio-group
      v-model:value="mode"
      :disabled="batchState !== 'idle'"
      aria-label="转发方式"
      style="margin-bottom: 12px"
    >
      <n-radio-button :value="pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL">逐条转发</n-radio-button>
      <n-radio-button :value="pb_msg.ForwardMode.FORWARD_MODE_MERGED">合并转发</n-radio-button>
    </n-radio-group>
    <p class="muted">
      {{
        mode === pb_msg.ForwardMode.FORWARD_MODE_INDIVIDUAL
          ? '每条消息单独发送，按原消息顺序排列'
          : '合并为一张聊天记录卡片，保留发送者和消息内容'
      }}
    </p>
    <n-input
      v-if="mode === pb_msg.ForwardMode.FORWARD_MODE_MERGED"
      v-model:value="title"
      :maxlength="128"
      :disabled="batchState !== 'idle'"
      placeholder="聊天记录标题"
      style="margin-bottom: 12px"
    />
    <n-input v-model:value="search" placeholder="搜索单聊或群聊" clearable />
    <div class="forward-selection">
      <n-checkbox
        :checked="targets.length > 0 && selected.size === targets.length"
        :indeterminate="selected.size > 0 && selected.size < targets.length"
        :disabled="batchState !== 'idle'"
        @update:checked="selectAll"
      >
        全选所有会话
      </n-checkbox>
      <span class="muted">已选 {{ selected.size }} / {{ targets.length }}</span>
    </div>
    <VirtualCollection
      :items="visibleTargets"
      :item-key="(item) => item.conv_id"
      :item-size="56"
      :gap="0"
      height="min(45dvh, 360px)"
      :active="!!messages"
    >
      <template #default="{ item }">
        <div class="forward-row">
          <n-checkbox
            :checked="selected.has(item.conv_id)"
            :disabled="batchState !== 'idle'"
            @update:checked="selectOne(item.conv_id, $event)"
          >
            <span class="forward-name">{{ item.label }}</span>
          </n-checkbox>
          <span class="muted">{{ item.conv_type === 1 ? '单聊' : '群聊' }}</span>
        </div>
      </template>
    </VirtualCollection>
    <p v-if="stopping && running" class="muted">
      停止尚未提交的任务；已经受理的后台任务会继续执行。
    </p>
    <p v-if="batchState === 'accepted'" class="muted">
      {{ batchTargets.length }} 个目标的任务已受理；完成事件会触发会话同步，允许部分目标转发失败。
    </p>
    <p v-else-if="batchState === 'pending' && !running" class="muted">
      提交结果尚未确认，可用原任务编号重试全部 {{ batchTargets.length }} 个目标。
    </p>
    <div class="dialog-footer">
      <n-button v-if="running" :disabled="stopping" @click="stopping = true">
        {{ stopping ? '正在停止' : '停止提交' }}
      </n-button>
      <n-button v-else @click="emit('close')">关闭</n-button>
      <n-button
        type="primary"
        :loading="running"
        :disabled="!selected.size || batchState === 'accepted'"
        @click="submit"
      >
        {{
          batchState === 'accepted' ? '任务已受理' : batchState === 'pending' ? '重试提交' : '转发'
        }}
      </n-button>
    </div>
  </n-modal>
</template>
<style scoped>
.forward-selection,
.forward-row {
  display: flex;
  align-items: center;
  gap: 12px;
}
.forward-selection {
  justify-content: space-between;
  padding: 12px 0;
}
.forward-row {
  height: 56px;
  min-width: 0;
}
.forward-row :deep(.n-checkbox) {
  flex: 1;
  min-width: 0;
  overflow: hidden;
}
.forward-name {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
