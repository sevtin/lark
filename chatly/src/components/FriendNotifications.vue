<script setup lang="ts">
import { ref } from 'vue'
import { NTabs, NTabPane, NButton, useMessage } from 'naive-ui'
import { api, sameSession } from '../api/client'
import { chat } from '../stores/chat'
import { notifications } from '../stores/notifications'
import { isPendingRequest, requestStatusLabel } from '../models/requests'
import type { dto_friend } from '../api/contracts'
import PagedList from './PagedList.vue'
import Avatar from './Avatar.vue'
import { useActionScope } from '../composables/useActionScope'

const props = withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const tab = ref('received')
const { captureScope } = useActionScope(() => `${props.active}:${tab.value}`)
const busy = ref(new Set<string>())
const toast = useMessage()
async function handle(item: dto_friend.FriendRequest, accept: boolean) {
  if (busy.value.has(item.request_id)) return
  const session = api.sessions.read()
  const isCurrent = captureScope()
  const current = () => isCurrent() && sameSession(session, api.sessions.read())
  busy.value.add(item.request_id)
  try {
    await api.call(accept ? 'api/friend/accept_request' : 'api/friend/reject_request', {
      request_id: item.request_id,
    })
    if (!current()) return
    await notifications.refresh('friend')
    if (!current()) return
    await chat.loadSocial()
    if (!current()) return
    await chat.loadConversations()
    if (!current()) return
    toast.success(accept ? '已添加好友' : '已拒绝申请')
  } catch (error) {
    if (current()) toast.error((error as Error).message)
  } finally {
    busy.value.delete(item.request_id)
  }
}
</script>
<template>
  <div
    class="friend-notifications"
    style="display: flex; flex-direction: column; min-height: 0; flex: 1"
  >
    <div class="list-toolbar">
      <p class="muted grow">查看好友申请；同意将恢复好友关系，并解除你对申请人的拉黑。</p>
      <n-button secondary @click="notifications.refresh('friend')">刷新</n-button>
    </div>
    <n-tabs v-model:value="tab" type="segment" class="contacts-tabs">
      <n-tab-pane
        v-for="mode in ['received', 'sent']"
        :key="mode"
        :name="mode"
        :tab="mode === 'received' ? '待我处理' : '我发出的申请'"
        display-directive="show:lazy"
      >
        <PagedList
          endpoint="api/friend/request_list"
          fill
          :item-key="(item) => item.request_id"
          :active="active && tab === mode"
          :query="{ sent: mode === 'sent', pending: mode === 'received' }"
          :refresh="notifications.friendRevision"
        >
          <template #default="{ item }">
            <div class="setting-row">
              <Avatar
                :name="item.nickname || (mode === 'sent' ? item.receiver_uid : item.sender_uid)"
                :src="item.avatar_small"
              />
              <div class="grow">
                <b>
                  {{ item.nickname || (mode === 'sent' ? item.receiver_uid : item.sender_uid) }}
                </b>
                <p>
                  {{ item.request_msg || (mode === 'sent' ? '申请添加好友' : '请求添加你为好友') }}
                </p>
                <span v-if="item.handle_msg" class="muted">验证说明：{{ item.handle_msg }}</span>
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
              <span v-else class="muted">{{ requestStatusLabel(item) }}</span>
            </div>
          </template>
        </PagedList>
      </n-tab-pane>
    </n-tabs>
  </div>
</template>
