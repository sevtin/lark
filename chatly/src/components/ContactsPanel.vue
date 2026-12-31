<script setup lang="ts">
import { contactName, contactAvatar, ContactCardType } from '../models/contact'
import { ref, computed, watch, onUnmounted } from 'vue'
import {
  NTabs,
  NTabPane,
  NInput,
  NButton,
  NEmpty,
  NSelect,
  NBadge,
  NAlert,
  useMessage,
} from 'naive-ui'
import { Search, UserPlus, Users, MessageSquare, Plus } from '@lucide/vue'
import Avatar from './Avatar.vue'
import GroupNotifications from './GroupNotifications.vue'
import FriendNotifications from './FriendNotifications.vue'
import { notifications } from '../stores/notifications'
import VirtualCollection from './VirtualCollection.vue'
import type { ListViewport } from '../models/list'
import { api } from '../api/client'
import { RequestStatus } from '../models/requests'
import { chat } from '../stores/chat'
import { openAction, field } from '../composables/actions'
import type { dto_friend } from '../api/contracts'
withDefaults(defineProps<{ active?: boolean }>(), { active: true })
const emit = defineEmits<{
  chat: []
  group: [id: string]
  createGroup: []
  card: [id: string, type: ContactCardType]
}>()
const tab = defineModel<string>('tab', { default: 'friends' })
const toast = useMessage(),
  search = ref(''),
  searchMode = ref('account'),
  country = ref('+86'),
  result = ref<any>(null),
  busy = ref(false),
  filter = ref('')
let searchGeneration = 0
function invalidateSearch() {
  searchGeneration++
  result.value = null
  busy.value = false
}
watch([searchMode, search, country], invalidateSearch, { flush: 'sync' })
onUnmounted(invalidateSearch)
const friendGrid = ref<ListViewport>()
const friendKey = (friend: dto_friend.Friend) => friend.friend_uid
const groupKey = (group: { conv_id: string }) => group.conv_id
const friends = computed(() => {
  const needle = filter.value.trim().toLowerCase()
  if (!needle) return chat.friends
  return chat.friends.filter((friend) =>
    `${contactName(friend, chat.profiles[friend.friend_uid])}${friend.nickname || ''}${friend.friend_uid}`
      .toLowerCase()
      .includes(needle),
  )
})
watch(filter, () => friendGrid.value?.scrollTo({ top: 0 }))
async function find(more = false) {
  if (busy.value) return
  const previous = result.value
  if (more && (searchMode.value !== 'group' || !previous?.has_more)) return
  const current = ++searchGeneration
  const mode = searchMode.value
  const cursor = more ? previous.next_id : undefined
  busy.value = true
  if (!more) result.value = null
  try {
    const data =
      mode === 'group'
        ? await api.call('api/group/search', { keyword: search.value, after_id: cursor })
        : await api.call(
            'api/user/search',
            mode === 'phone'
              ? { country_code: country.value, phone: search.value }
              : { account_id: search.value },
          )
    if (current !== searchGeneration) return
    if (more && 'items' in data) {
      if (data.has_more && (!data.next_id || data.next_id === cursor))
        throw new Error('分页游标未推进，请重新搜索')
      const items = new Map(
        (previous.items || []).map((item: { conv_id: string }) => [item.conv_id, item]),
      )
      for (const item of data.items || []) items.set(item.conv_id, item)
      result.value = { ...data, items: [...items.values()] }
    } else result.value = data
  } catch (e) {
    if (current === searchGeneration) toast.error((e as Error).message)
  } finally {
    if (current === searchGeneration) busy.value = false
  }
}
function request(target: string) {
  const source = searchMode.value === 'phone' ? 2 : 1
  const currentSearch = searchGeneration
  openAction({
    title: '添加好友',
    fields: [field('request_msg', '验证消息', 'textarea')],
    initial: { request_msg: `你好，我是${chat.profile?.nickname || 'Chatly 用户'}` },
    submit: async (v) => {
      const response = await api.call('api/friend/send_request', {
        target_uid: target,
        source,
        ...v,
      })
      if (response.status === RequestStatus.Accepted) {
        await chat.loadSocial()
        await chat.loadConversations()
        if (currentSearch === searchGeneration && result.value?.uid === target)
          result.value = { ...result.value, is_friend: true }
        toast.success('已添加为好友')
      } else toast.success('好友申请已发送，等待对方确认')
      await notifications.refresh('friend')
    },
  })
}
async function friendDetail(friend: dto_friend.Friend) {
  try {
    const detail = await api.call('api/friend/detail', { target_uid: friend.friend_uid })
    const profile = detail.profile
    chat.profiles[profile.uid] = profile
    chat.decorate()
    openAction({
      title: profile.nickname || '好友资料',
      description: `账号：${profile.account_id || '未设置'} · ${profile.bio || '暂无签名'}${detail.blocked ? ' · 已加入黑名单' : ''}`,
      fields: [field('remark', '好友备注')],
      initial: { remark: detail.remark },
      submit: async (v) => {
        await api.call('api/friend/update_remark', {
          target_uid: friend.friend_uid,
          remark: v.remark,
        })
        await chat.loadSocial()
      },
    })
  } catch (e) {
    toast.error((e as Error).message)
  }
}
function friendAction(friend: dto_friend.Friend, block: boolean) {
  openAction({
    title: block ? '加入黑名单' : '删除好友',
    description: block
      ? '加入后双方均无法发送私聊消息，并从你的通讯录和会话列表隐藏此好友；移出黑名单后恢复显示。'
      : '从你的通讯录和会话列表中移除，对方的通讯录和会话列表不受影响。',
    danger: true,
    fields: [],
    submit: async () => {
      await api.call(block ? 'api/friend/block' : 'api/friend/delete', {
        target_uid: friend.friend_uid,
      })
      await chat.loadSocial()
      if (friend.conv_id && friend.conv_id !== '0')
        await chat.refreshConversations([friend.conv_id])
      else await chat.loadConversations()
    },
  })
}
async function openFriend(friend: dto_friend.Friend) {
  try {
    let id = friend.conv_id
    if (!Number(id)) {
      const opened = await api.call('api/friend/open_conversation', {
        target_uid: friend.friend_uid,
      })
      id = opened.conv_id
      await chat.loadSocial()
      await chat.loadConversations()
    }
    await chat.openConversation(
      id,
      1,
      contactName(friend, chat.profiles[friend.friend_uid]),
      contactAvatar(friend, chat.profiles[friend.friend_uid]),
    )
    emit('chat')
  } catch (e) {
    toast.error((e as Error).message)
  }
}
</script>
<template>
  <div class="contacts-panel">
    <div class="panel-heading">
      <div>
        <span class="eyebrow">YOUR CONNECTIONS</span>
        <h1>
          通讯录
          <span class="heading-dot">.</span>
        </h1>
      </div>
      <n-button type="primary" @click="tab = 'discover'">
        <template #icon><UserPlus :size="18" /></template>
        添加朋友
      </n-button>
    </div>
    <n-alert v-if="notifications.error" type="error">
      {{ notifications.error }}
      <n-button text @click="notifications.refreshAll()">重试通知同步</n-button>
    </n-alert>
    <n-tabs v-model:value="tab" type="segment" class="contacts-tabs">
      <n-tab-pane name="friends" display-directive="show:lazy" :tab="`好友 ${chat.friends.length}`">
        <div class="list-toolbar">
          <n-input v-model:value="filter" placeholder="搜索好友昵称或备注" clearable>
            <template #prefix><Search :size="16" /></template>
          </n-input>
          <n-button secondary @click="chat.loadSocial().catch((e) => toast.error(e.message))">
            刷新
          </n-button>
        </div>
        <VirtualCollection
          v-if="friends.length"
          ref="friendGrid"
          :items="friends"
          :item-key="friendKey"
          :min-item-width="280"
          :item-size="190"
          fill
          :active="active && tab === 'friends'"
        >
          <template #default="{ item: friend }">
            <article class="contact-card">
              <Avatar
                :name="contactName(friend, chat.profiles[friend.friend_uid])"
                :src="contactAvatar(friend, chat.profiles[friend.friend_uid])"
                :size="52"
              />
              <div class="grow">
                <b>
                  {{ contactName(friend, chat.profiles[friend.friend_uid]) }}
                </b>
                <p class="muted">
                  {{ chat.profiles[friend.friend_uid]?.bio || '很高兴与你成为朋友' }}
                </p>
              </div>
              <n-button quaternary circle aria-label="发送消息" @click="openFriend(friend)">
                <MessageSquare :size="19" />
              </n-button>
              <div class="contact-actions">
                <n-button text @click="friendDetail(friend)">资料与备注</n-button>
                <n-button text @click="friendAction(friend, true)">拉黑</n-button>
                <n-button text type="error" @click="friendAction(friend, false)">删除</n-button>
              </div>
            </article>
          </template>
        </VirtualCollection>
        <n-empty
          v-if="!friends.length"
          description="还没有好友，去认识新朋友吧"
          class="contacts-empty"
        />
      </n-tab-pane>
      <n-tab-pane name="groups" display-directive="show:lazy" :tab="`群聊 ${chat.groups.length}`">
        <div class="list-toolbar">
          <p class="muted grow">共同话题，让我们聚在一起。</p>
          <n-button secondary @click="emit('createGroup')">
            <template #icon><Plus :size="17" /></template>
            发起群聊
          </n-button>
        </div>
        <VirtualCollection
          v-if="chat.groups.length"
          :items="chat.groups"
          :item-key="groupKey"
          :min-item-width="280"
          :item-size="190"
          fill
          :active="active && tab === 'groups'"
        >
          <template #default="{ item: group }">
            <article class="contact-card">
              <Avatar :name="group.conv_name" :src="group.avatar" :size="52" group />
              <div class="grow">
                <b>{{ group.conv_name }}</b>
                <p class="muted">
                  {{ group.member_count }} 位成员 · {{ group.about || '一起聊聊吧' }}
                </p>
              </div>
              <n-button
                secondary
                @click="
                  () => {
                    chat.openConversation(group.conv_id, 2, group.conv_name, group.avatar)
                    emit('chat')
                  }
                "
              >
                聊天
              </n-button>
              <div class="contact-actions">
                <n-button text @click="emit('group', group.conv_id)">群资料与管理</n-button>
              </div>
            </article>
          </template>
        </VirtualCollection>
        <n-empty
          v-if="!chat.groups.length"
          description="加入或创建你的第一个群聊"
          class="contacts-empty"
        />
      </n-tab-pane>
      <n-tab-pane name="requests" display-directive="show:lazy">
        <template #tab>
          <n-badge dot :show="notifications.friendPending">新的朋友</n-badge>
        </template>
        <FriendNotifications :active="active && tab === 'requests'" />
      </n-tab-pane>
      <n-tab-pane name="group-notifications" display-directive="show:lazy">
        <template #tab><n-badge dot :show="notifications.groupPending">群通知</n-badge></template>
        <GroupNotifications :active="active && tab === 'group-notifications'" />
      </n-tab-pane>
      <n-tab-pane name="discover" tab="添加朋友 / 群" class="discovery-pane">
        <div v-if="!result" class="discover-intro">
          <Users :size="42" :stroke-width="1.3" />
          <h2>发现新的连接</h2>
          <p class="muted">通过账号、手机号找到朋友，或加入感兴趣的群聊。</p>
        </div>
        <form class="discovery-search" @submit.prevent="find()">
          <n-select
            v-model:value="searchMode"
            :options="[
              { label: 'Chatly 账号', value: 'account' },
              { label: '手机号', value: 'phone' },
              { label: '群名称 / 群 ID', value: 'group' },
            ]"
            style="width: 160px"
          />
          <n-input
            v-if="searchMode === 'phone'"
            v-model:value="country"
            style="width: 90px"
            placeholder="+86"
          />
          <n-input
            v-model:value="search"
            :placeholder="searchMode === 'group' ? '搜索公开群聊' : '精确搜索好友'"
            clearable
          />
          <n-button type="primary" attr-type="submit" :loading="busy">搜索</n-button>
        </form>
        <template v-if="result">
          <template v-if="searchMode === 'group'">
            <VirtualCollection
              :items="result.items || []"
              :item-key="groupKey"
              :active="active && tab === 'discover'"
              :item-size="100"
              item-resizable
            >
              <template #default="{ item: group }">
                <div class="setting-row">
                  <Avatar :name="group.conv_name" :src="group.avatar" group />
                  <div class="grow">
                    <b>{{ group.conv_name }}</b>
                    <p>{{ group.about }} · {{ group.member_count }} 人</p>
                  </div>
                  <n-button secondary @click="emit('card', group.conv_id, ContactCardType.Group)">
                    查看群名片
                  </n-button>
                </div>
              </template>
            </VirtualCollection>
            <n-button v-if="result.has_more" secondary :loading="busy" @click="find(true)">
              加载更多
            </n-button>
            <n-empty v-if="!result.items?.length" description="没有找到相关群聊" />
          </template>
          <div v-else class="setting-row">
            <Avatar :name="result.nickname" :src="result.avatar_small" :size="56" />
            <div class="grow">
              <b>{{ result.nickname }}</b>
              <p>{{ result.bio || result.account_id }}</p>
            </div>
            <n-button
              v-if="result.uid !== chat.uid && !result.is_friend && !result.blocked"
              type="primary"
              @click="request(result.uid)"
            >
              {{ result.blocked_by ? '申请恢复好友' : '添加好友' }}
            </n-button>
            <span v-else class="pill">
              {{
                result.uid === chat.uid
                  ? '这是你'
                  : result.blocked
                    ? '已加入黑名单'
                    : result.is_friend
                      ? '已是好友'
                      : '当前无法添加好友'
              }}
            </span>
          </div>
        </template>
      </n-tab-pane>
    </n-tabs>
  </div>
</template>
