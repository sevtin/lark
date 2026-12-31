<script setup lang="ts">
import { ref } from 'vue'
import { NTabs, NTabPane, NButton, useMessage } from 'naive-ui'
import { api, sameSession } from '../api/client'
import { chat } from '../stores/chat'
import { notifications } from '../stores/notifications'
import { isPendingRequest, requestStatusLabel } from '../models/requests'
import type { dto_group } from '../api/contracts'
import PagedList from './PagedList.vue'
import Avatar from './Avatar.vue'
import { useActionScope } from '../composables/useActionScope'

withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const tab = ref('received')
const { captureScope } = useActionScope(() => tab.value)
const busy = ref(new Set<string>())
const toast = useMessage()
async function handle(item: dto_group.GroupRequest, accept: boolean) {
  if (busy.value.has(item.request_id)) return
  const session = api.sessions.read()
  const isCurrent = captureScope()
  busy.value.add(item.request_id)
  try {
    await api.call(accept ? 'api/group/accept_request' : 'api/group/reject_request', {
      conv_id: item.conv_id,
      request_id: item.request_id,
    })
    if (!isCurrent() || !sameSession(session, api.sessions.read())) return
    await notifications.refresh('group')
    await chat.loadSocial()
    if (!isCurrent() || !sameSession(session, api.sessions.read())) return
    toast.success(accept ? '已同意入群' : '已拒绝申请')
  } catch (error) {
    if (isCurrent() && sameSession(session, api.sessions.read()))
      toast.error((error as Error).message)
  } finally {
    busy.value.delete(item.request_id)
  }
}
</script>
<template>
  <div
    class="group-notifications"
    style="display: flex; flex-direction: column; min-height: 0; flex: 1"
  >
    <div class="list-toolbar">
      <p class="muted grow">查看待你审批和自己发出的入群申请。</p>
      <n-button secondary @click="notifications.refresh('group')">刷新</n-button>
    </div>
    <n-tabs v-model:value="tab" type="segment" class="contacts-tabs">
      <n-tab-pane
        v-for="mode in ['received', 'sent']"
        :key="mode"
        :name="mode"
        :tab="mode === 'received' ? '待我审批' : '我发出的申请'"
        display-directive="show:lazy"
      >
        <PagedList
          endpoint="api/group/request_list"
          fill
          :item-key="(item) => item.request_id"
          :active="active && tab === mode"
          :query="{ conv_id: '0', sent: mode === 'sent', pending: mode === 'received' }"
          :refresh="notifications.groupRevision"
        >
          <template #default="{ item }">
            <div class="setting-row">
              <Avatar :name="item.nickname || item.applicant_uid" :src="item.avatar_small" />
              <div class="grow">
                <b>{{ item.nickname || item.applicant_uid }}</b>
                <p>
                  {{
                    chat.groups.find((group) => group.conv_id === item.conv_id)?.conv_name ||
                    `群 ${item.conv_id}`
                  }}
                  ：{{ item.request_msg || '申请加入群聊' }}
                </p>
                <span class="muted" v-if="item.handle_msg">审批说明：{{ item.handle_msg }}</span>
              </div>
              <template v-if="mode === 'received' && isPendingRequest(item)">
                <n-button
                  secondary
                  :disabled="busy.has(item.request_id)"
                  @click="handle(item, false)"
                >
                  拒绝
                </n-button>
                <n-button
                  type="primary"
                  :disabled="busy.has(item.request_id)"
                  @click="handle(item, true)"
                >
                  同意
                </n-button>
              </template>
              <span v-else class="muted">{{ requestStatusLabel(item, '等待审批') }}</span>
            </div>
          </template>
        </PagedList>
      </n-tab-pane>
    </n-tabs>
  </div>
</template>
