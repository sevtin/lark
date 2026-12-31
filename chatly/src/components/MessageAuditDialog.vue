<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { NModal, NButton, NAlert } from 'naive-ui'
import { api } from '../api/client'
import { chat } from '../stores/chat'
import {
  MessageAuditService,
  MessageAuditDifference,
  type MessageAuditProgress,
  type MessageAuditResult,
} from '../models/message-audit'
import VirtualCollection from './VirtualCollection.vue'

const emit = defineEmits<{ close: [] }>()
const title = chat.selected?.title || chat.selected?.conversation.conv_name || '当前会话'
const running = ref(false)
const error = ref('')
const progress = ref<MessageAuditProgress>({ pages: 0, messages: 0 })
const result = ref<MessageAuditResult | null>(null)
const labels = {
  [MessageAuditDifference.Missing]: '本地缺失',
  [MessageAuditDifference.Extra]: '本地额外记录',
  [MessageAuditDifference.Changed]: '内容或状态不一致',
}
function differenceLabel(kind: MessageAuditDifference) {
  return labels[kind]
}
const consistent = computed(
  () => result.value && !result.value.issues.length && !result.value.holes,
)
let controller: AbortController | undefined
function stop() {
  controller?.abort()
  controller = undefined
  running.value = false
}
async function run() {
  if (running.value) return
  const task = new AbortController()
  controller = task
  running.value = true
  error.value = ''
  result.value = null
  progress.value = { pages: 0, messages: 0 }
  try {
    const conversation = chat.selected?.conversation
    const services = chat.messageServices
    const uid = chat.uid
    if (!conversation || !services) throw new Error('当前会话消息服务尚未就绪')
    const checkCurrent = () => {
      task.signal.throwIfAborted()
      if (
        chat.uid !== uid ||
        chat.selected?.conversation.conv_id !== conversation.conv_id ||
        chat.messageServices?.repository !== services.repository
      )
        throw new Error('账号或会话已切换，检查已停止')
    }
    const checked = await new MessageAuditService(api, services.repository, services.sync).run(
      conversation.conv_id,
      conversation.conv_type,
      checkCurrent,
      (value) => {
        if (!task.signal.aborted) progress.value = value
      },
    )
    if (!task.signal.aborted) result.value = checked
  } catch (cause) {
    if (!task.signal.aborted) error.value = (cause as Error).message
  } finally {
    if (controller === task) {
      running.value = false
      controller = undefined
    }
  }
}
function close() {
  stop()
  emit('close')
}
onBeforeUnmount(stop)
</script>

<template>
  <n-modal
    :show="true"
    preset="card"
    title="当前会话消息调试"
    class="message-audit-dialog"
    :style="{ width: 'min(720px, 94vw)' }"
    @close="close"
    @update:show="
      (show) => {
        if (!show) close()
      }
    "
  >
    <p>
      <strong>{{ title }}</strong>
      · 仅当前会话、当前账号可见的消息
    </p>
    <p class="audit-note">
      先分页同步全部可见历史到本地数据库，再核对消息
      ID、正文、版本及状态。撤回原位置元数据和不可见记录不作为额外消息，SEQ
      数字间隔不视为遗漏。检查不会发送消息或更改已读位置。
    </p>
    <n-alert v-if="error" type="error" :bordered="false" role="alert">
      检查未完成：{{ error }}
    </n-alert>
    <p v-if="running" role="status">
      正在同步并检查：{{ progress.pages }} 页，{{ progress.messages }} 条服务端记录
    </p>
    <section v-if="result" aria-label="消息核对结果">
      <n-alert :type="consistent ? 'success' : 'warning'" :bordered="false">
        {{ consistent ? '同步后本地消息与服务端一致，未发现遗漏' : '同步后仍存在差异或未确认范围' }}
      </n-alert>
      <dl class="audit-summary">
        <div>
          <dt>服务端记录</dt>
          <dd>{{ result.serverCount }}</dd>
        </div>
        <div>
          <dt>本地可见记录</dt>
          <dd>{{ result.localCount }}</dd>
        </div>
        <div>
          <dt>本轮补全／更新</dt>
          <dd>{{ result.updatedCount }}</dd>
        </div>
        <div>
          <dt>差异记录</dt>
          <dd>{{ result.issues.length }}</dd>
        </div>
      </dl>
      <p class="audit-note">
        未确认范围：{{ result.holes }}；本地／服务端事件水位：{{ result.localEventSeq }} /
        {{ result.serverEventSeq }}
      </p>
      <VirtualCollection
        v-if="result.issues.length"
        :items="result.issues"
        :item-key="(issue) => issue.seq"
        :item-size="72"
        height="min(35dvh, 320px)"
        aria-label="消息差异列表"
      >
        <template #default="{ item }">
          <div class="audit-issue">
            <strong>SEQ {{ item.seq }} · {{ differenceLabel(item.kind) }}</strong>
            <span v-if="item.fields.length" :title="item.fields.join('、')">
              差异字段：{{ item.fields.join('、') }}
            </span>
          </div>
        </template>
      </VirtualCollection>
    </section>
    <template #footer>
      <div class="audit-actions">
        <n-button @click="close">关闭</n-button>
        <n-button v-if="running" @click="stop">停止检查</n-button>
        <n-button v-else type="primary" @click="run">
          {{ result || error ? '重新检查' : '同步并检查' }}
        </n-button>
      </div>
    </template>
  </n-modal>
</template>

<style scoped>
.audit-note {
  color: var(--text);
  font-size: 13px;
  line-height: 1.7;
}
.audit-summary {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 16px;
  margin: 20px 0;
}
.audit-summary dt {
  color: var(--text);
  font-size: 13px;
}
.audit-summary dd {
  margin: 4px 0 0;
  font-size: 22px;
}
.audit-issue {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 10px 0;
}
.audit-issue span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12px;
}
.audit-actions {
  display: flex;
  justify-content: flex-end;
  gap: 10px;
}
</style>
