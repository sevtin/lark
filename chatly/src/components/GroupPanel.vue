<script setup lang="ts">
import { ref, watch, computed, onUnmounted } from 'vue'
import { NTabs, NTabPane, NButton, NSwitch, NSelect, NAlert, useMessage, NTag } from 'naive-ui'
import Avatar from './Avatar.vue'
import PagedList from './PagedList.vue'
import { api } from '../api/client'
import type { dto_group, pb_group } from '../api/contracts'
import { notifications } from '../stores/notifications'
import { groupMemberName } from '../models/group-members'
import { isPendingRequest, requestStatusLabel } from '../models/requests'
import { chat } from '../stores/chat'
import {
  GroupRight,
  isGroupOwner,
  canManageGroup,
  canInviteToGroup,
  canModerateGroupMember,
  isGroupMemberMuted,
} from '../models/group-permissions'
import { field, captureActionRevision } from '../composables/actions'
import { useActionScope } from '../composables/useActionScope'
const muteMinuteMilliseconds = 60_000
type GroupConfigUpdate = Omit<pb_group.UpdateConfigReq, 'uid' | 'conv_id'>
const configSwitches = [
  ['search_enabled', '允许被搜索'],
  ['history_visible', '新成员可见历史消息'],
] as const
const props = defineProps<{ id: string }>(),
  emit = defineEmits<{ left: [] }>(),
  toast = useMessage()
const { openAction, captureScope } = useActionScope(() => props.id)
const tab = ref('about')
const lastMemberTask = ref<string | null>(null)
const progressLoading = ref(false)
const group = ref<dto_group.Conversation | null>(null),
  self = ref<dto_group.ConversationMember | null>(null),
  notice = ref<dto_group.GroupNotice | null>(null),
  config = ref<dto_group.GroupConfig | null>(null),
  error = ref(''),
  version = ref(0)
const owner = computed(() => isGroupOwner(self.value))
const canEdit = computed(() => canManageGroup(self.value, GroupRight.edit)),
  canModerate = computed(() => canManageGroup(self.value, GroupRight.moderate)),
  canApprove = computed(() => canManageGroup(self.value, GroupRight.invite)),
  canInvite = computed(() => canInviteToGroup(self.value, group.value, config.value))
watch([owner, canApprove], () => {
  if ((tab.value === 'config' && !owner.value) || (tab.value === 'requests' && !canApprove.value))
    tab.value = 'about'
})
let loadVersion = 0
function clearDetails() {
  group.value = null
  self.value = null
  notice.value = null
  config.value = null
  tab.value = 'about'
}
async function load() {
  const current = ++loadVersion
  error.value = ''
  const id = props.id
  if (!group.value) {
    group.value =
      chat.groups.find((item) => item.conv_id === id) ||
      (chat.selected?.conversation.conv_id === id
        ? (chat.selected.conversation as dto_group.Conversation)
        : null)
  }
  try {
    const context = { conv_id: id }
    await Promise.all([
      chat.refreshGroup(id, { fresh: true }).then((value) => {
        if (current !== loadVersion || !value) return
        if (group.value?.member_ver !== value.member_ver) version.value++
        group.value = value
      }),
      api.call('api/group/self_detail', context).then((value) => {
        if (current === loadVersion) self.value = value
      }),
      api.call('api/group/notice', context).then((value) => {
        if (current === loadVersion) notice.value = value
      }),
      api.call('api/group/config', context).then((value) => {
        if (current === loadVersion) config.value = value
      }),
    ])
  } catch (e) {
    if (current === loadVersion) {
      loadVersion++
      clearDetails()
      error.value = (e as Error).message
    }
  }
}
watch(
  () => props.id,
  () => {
    lastMemberTask.value = null
    progressLoading.value = false
    clearDetails()
    version.value++
    void load()
  },
  { immediate: true },
)
onUnmounted(() => {
  loadVersion++
})
async function creationProgress() {
  if (progressLoading.value) return
  const isCurrent = captureScope()
  const isDialogCurrent = captureActionRevision()
  progressLoading.value = true
  try {
    const progress = await api.call('api/group/member_task_status', {
      conv_id: props.id,
      ...(owner.value ? {} : { task_id: lastMemberTask.value || undefined }),
    })
    if (!isCurrent() || !isDialogCurrent()) return
    openAction({
      title: '成员任务进度',
      description:
        `累计邀请：已处理 ${progress.succeeded_count} 人，待处理 ${progress.pending_count} 人，未加入 ${progress.failed_count} 人。` +
        (progress.failed_member_uids?.length
          ? `\n未加入的好友 UID：${progress.failed_member_uids.join('、')}`
          : ''),
      fields: [],
      submitLabel: '确定',
      submit: async () => {},
    })
    await load()
  } catch (error) {
    if (isCurrent() && isDialogCurrent()) toast.error((error as Error).message)
  } finally {
    if (isCurrent()) progressLoading.value = false
  }
}

function edit() {
  let uploaded: { file: File; resourceId: string } | undefined
  openAction({
    title: '编辑群资料',
    fields: [
      field('conv_name', '群名称', 'text', true),
      field('about', '群简介', 'textarea'),
      field('avatar', '群头像', 'avatar'),
    ],
    initial: {
      conv_name: group.value?.conv_name,
      about: group.value?.about,
      avatar: group.value?.avatar,
    },
    submit: async (v) => {
      const isCurrent = captureScope()
      const isDialogCurrent = captureActionRevision()
      const convId = props.id
      let avatar = v.avatar as string | File | undefined
      if (avatar instanceof File) {
        if (uploaded?.file !== avatar) {
          const form = new FormData()
          form.append('file', avatar)
          const result = await api.call('api/oss/upload_avatar', form)
          if (!isCurrent() || !isDialogCurrent()) return
          uploaded = { file: avatar, resourceId: result.resource_id }
        }
        avatar = uploaded.resourceId
      }
      await api.call('api/group/update', {
        conv_id: convId,
        conv_name: v.conv_name,
        about: v.about,
        avatar,
      })
      if (!isCurrent()) return
      await load()
      if (!isCurrent()) return
      await chat.loadSocial()
    },
  })
}
function nickname() {
  openAction({
    title: '我在本群的昵称',
    fields: [field('nickname', '群昵称')],
    initial: { nickname: self.value?.alias || '' },
    submit: async (v) => {
      const isCurrent = captureScope()
      await api.call('api/group/update_nickname', { conv_id: props.id, ...v })
      if (!isCurrent()) return
      await load()
      if (!isCurrent()) return
      version.value++
    },
  })
}
function editNotice() {
  openAction({
    title: '编辑群公告',
    fields: [field('content', '公告内容', 'textarea')],
    initial: { content: notice.value?.content || '' },
    submit: async (v) => {
      const isCurrent = captureScope()
      await api.call('api/group/update_notice', {
        conv_id: props.id,
        content: v.content,
        expected_ver: notice.value?.ver || '0',
      })
      if (!isCurrent()) return
      await load()
    },
  })
}
async function updateConfig<K extends keyof GroupConfigUpdate>(
  key: K,
  value: GroupConfigUpdate[K],
) {
  const isCurrent = captureScope()
  try {
    await api.call('api/group/update_config', { conv_id: props.id, [key]: value })
    if (isCurrent()) await load()
  } catch (e) {
    if (isCurrent()) toast.error((e as Error).message)
  }
}
function invite() {
  openAction({
    title: '邀请好友加入群聊',
    fields: [{ ...field('member_uids', '选择好友', 'members', true), selectAll: true, max: 10000 }],
    initial: { member_uids: [] },
    submit: async (v) => {
      const isCurrent = captureScope()
      const task = await api.call('api/group/add_member', { conv_id: props.id, ...v })
      if (!isCurrent()) return
      lastMemberTask.value = task.queued_member_count ? task.task_id : null
      toast.info(
        `${task.queued_member_count || v.member_uids.length} 位好友的邀请已受理，正在后台处理。`,
      )
      await load()
      if (!isCurrent()) return
      version.value++
    },
  })
}
function leave(dissolve = false) {
  openAction({
    title: dissolve ? '解散群聊' : '退出群聊',
    description: dissolve
      ? '解散后所有成员将无法继续在此群聊中交流。'
      : '退出后将不再接收此群聊的消息。',
    fields: [],
    danger: true,
    submit: async () => {
      const isCurrent = captureScope()
      const id = props.id
      await api.call(dissolve ? 'api/group/dissolve' : 'api/group/leave', { conv_id: id })
      if (!isCurrent()) return
      if (chat.selected?.conversation.conv_id === props.id) {
        chat.selected = null
        chat.clearMessages()
      }
      await chat.loadSocial()
      if (!isCurrent()) return
      await chat.refreshConversations([id])
      if (isCurrent()) emit('left')
    },
  })
}
function memberAction(
  action:
    | 'remove_member'
    | 'add_admin'
    | 'remove_admin'
    | 'transfer_ownership'
    | 'mute_member'
    | 'unmute_member',
  member: dto_group.ConversationMember,
) {
  const labels = {
    remove_member: '移出群聊',
    add_admin: member.role === 1 ? '修改管理员权限' : '设为管理员',
    remove_admin: '移除管理员',
    transfer_ownership: '转让群主',
    mute_member: '禁言成员',
    unmute_member: '解除禁言',
  }
  openAction({
    title: labels[action],
    description: `目标成员：${groupMemberName(member)}`,
    danger: action === 'remove_member' || action === 'transfer_ownership',
    fields:
      action === 'mute_member'
        ? [field('minutes', '禁言时长（分钟，0 为永久）', 'number', true)]
        : action === 'add_admin'
          ? [
              {
                ...field('admin_rights', '管理员权限', 'select', true),
                options: [
                  { label: '完整管理权限', value: 63 },
                  { label: '成员邀请与审批', value: 4 },
                  { label: '群资料与公告', value: 8 },
                  { label: '消息置顶', value: 16 },
                  { label: '成员管理与禁言', value: 32 },
                ],
              },
            ]
          : [],
    initial: { minutes: 60, admin_rights: member.role === 1 ? member.admin_rights : 63 },
    submit: async (v) => {
      const isCurrent = captureScope()
      const untilTS =
        action === 'mute_member' && v.minutes !== 0
          ? Date.now() + v.minutes * muteMinuteMilliseconds
          : 0
      if (!Number.isSafeInteger(untilTS)) throw new Error('禁言时长超出支持范围')
      await api.call(`api/group/${action}`, {
        conv_id: props.id,
        target_uid: member.member_uid,
        ...(action === 'mute_member' ? { until_ts: untilTS } : {}),
        ...(action === 'add_admin' ? { admin_rights: v.admin_rights } : {}),
      })
      if (!isCurrent()) return
      await load()
      if (!isCurrent()) return
      version.value++
    },
  })
}
async function memberDetail(uid: string) {
  const isCurrent = captureScope()
  try {
    const member = await api.call('api/group/member_detail', { conv_id: props.id, target_uid: uid })
    if (!isCurrent()) return
    const muted = isGroupMemberMuted(member)
    toast.info(
      `成员 ${groupMemberName(member)} · ${['普通成员', '管理员', '群主'][member.role]} · ${muted ? '已禁言' : '正常'}`,
      { duration: 5000 },
    )
  } catch (e) {
    if (isCurrent()) toast.error((e as Error).message)
  }
}
async function muteAll(mute: boolean) {
  const isCurrent = captureScope()
  try {
    await api.call(mute ? 'api/group/mute_all' : 'api/group/unmute_all', { conv_id: props.id })
    if (!isCurrent()) return
    await load()
    if (isCurrent()) toast.success('群发言权限已更新')
  } catch (e) {
    if (isCurrent()) toast.error((e as Error).message)
  }
}
</script>
<template>
  <div class="group-panel">
    <n-alert v-if="error" type="error">
      {{ error }}
      <n-button text @click="load">重试</n-button>
    </n-alert>
    <div v-if="group" class="group-hero">
      <Avatar :name="group.conv_name" :src="group.avatar" :size="72" group />
      <h2>{{ group.conv_name }}</h2>
      <p class="muted">{{ group.member_count }} 位成员 · 群 ID {{ group.conv_id }}</p>
      <n-button
        v-if="owner || lastMemberTask"
        text
        type="primary"
        :loading="progressLoading"
        @click="creationProgress"
      >
        查看成员任务进度
      </n-button>
      <p>{{ group.about || '在这里，分享共同的兴趣与日常。' }}</p>
      <n-button v-if="canEdit" secondary @click="edit">编辑群资料</n-button>
    </div>
    <n-tabs v-if="group && self?.member_status === 0" v-model:value="tab" type="segment">
      <n-tab-pane name="about" tab="群资料">
        <div class="notice-card">
          <div class="section-line">
            <b>群公告</b>
            <n-button v-if="canEdit" text type="primary" @click="editNotice">编辑</n-button>
          </div>
          <p>{{ notice?.content || '暂无公告' }}</p>
        </div>
        <div class="setting-row">
          <div class="grow">
            <b>我的群昵称</b>
            <p>{{ self?.alias || '未设置，使用个人昵称' }}</p>
          </div>
          <n-button secondary @click="nickname">修改</n-button>
        </div>
        <div v-if="canModerate" class="setting-row">
          <div class="grow">
            <b>群内发言</b>
            <p>开启或解除全员禁言</p>
          </div>
          <n-button secondary @click="muteAll(true)">全员禁言</n-button>
          <n-button secondary @click="muteAll(false)">解除</n-button>
        </div>
        <div class="danger-zone">
          <n-button v-if="!owner" secondary type="error" @click="leave()">退出群聊</n-button>
          <n-button v-if="owner" secondary type="error" @click="leave(true)">解散群聊</n-button>
        </div>
      </n-tab-pane>
      <n-tab-pane name="members" display-directive="show:lazy" tab="群成员">
        <div class="section-line">
          <p class="muted">共同构成这个温暖的小圈子。</p>
          <n-button v-if="canInvite" secondary @click="invite">邀请好友</n-button>
        </div>
        <PagedList
          endpoint="api/group/member_list"
          :active="tab === 'members'"
          :item-key="(item) => item.member_uid"
          :query="{ conv_id: id }"
          :refresh="version"
        >
          <template #default="{ item }">
            <div class="member-card">
              <div class="setting-row">
                <Avatar :name="groupMemberName(item)" :src="item.avatar_small" />
                <div class="grow">
                  <b>
                    {{ groupMemberName(item) }}
                  </b>
                  <p>{{ item.member_uid }}</p>
                </div>
                <n-tag
                  v-if="item.role"
                  size="small"
                  :bordered="false"
                  :type="item.role === 2 ? 'warning' : 'info'"
                >
                  {{ item.role === 2 ? '群主' : '管理员' }}
                </n-tag>
                <n-button text @click="memberDetail(item.member_uid)">详情</n-button>
              </div>
              <div v-if="canModerateGroupMember(self, item)" class="member-actions">
                <n-button text @click="memberAction('mute_member', item)">禁言</n-button>
                <n-button text @click="memberAction('unmute_member', item)">解除禁言</n-button>
                <n-button
                  v-if="owner && item.role === 0"
                  text
                  @click="memberAction('add_admin', item)"
                >
                  设为管理员
                </n-button>
                <n-button
                  v-if="owner && item.role === 1"
                  text
                  @click="memberAction('add_admin', item)"
                >
                  修改管理员权限
                </n-button>
                <n-button
                  v-if="owner && item.role === 1"
                  text
                  @click="memberAction('remove_admin', item)"
                >
                  移除管理员
                </n-button>
                <n-button v-if="owner" text @click="memberAction('transfer_ownership', item)">
                  转让群主
                </n-button>
                <n-button text type="error" @click="memberAction('remove_member', item)">
                  移出
                </n-button>
              </div>
            </div>
          </template>
        </PagedList>
      </n-tab-pane>
      <n-tab-pane v-if="canApprove" name="requests" display-directive="show:lazy" tab="入群申请">
        <PagedList
          endpoint="api/group/request_list"
          :active="tab === 'requests'"
          :item-key="(item) => item.request_id"
          :query="{ conv_id: id }"
          :refresh="version"
        >
          <template #default="{ item }">
            <div class="setting-row">
              <Avatar :name="item.nickname || item.applicant_uid" :src="item.avatar_small" />
              <div class="grow">
                <b>{{ item.nickname || item.applicant_uid }}</b>
                <p>{{ item.request_msg || '申请加入群聊' }}</p>
                <p v-if="item.handle_msg">审批说明：{{ item.handle_msg }}</p>
              </div>
              <template v-if="isPendingRequest(item)">
                <n-button
                  v-for="accept in [false, true]"
                  :key="String(accept)"
                  :type="accept ? 'primary' : 'default'"
                  secondary
                  @click="
                    () => {
                      openAction({
                        title: accept ? '同意入群' : '拒绝入群',
                        fields: [field('handle_msg', '审批说明')],
                        submit: async (v) => {
                          const isCurrent = captureScope()
                          await api.call(
                            accept ? 'api/group/accept_request' : 'api/group/reject_request',
                            { conv_id: id, request_id: item.request_id, ...v },
                          )
                          await notifications.refresh('group')
                          if (!isCurrent()) return
                          version++
                          await load()
                        },
                      })
                    }
                  "
                >
                  {{ accept ? '同意' : '拒绝' }}
                </n-button>
              </template>
              <span v-else class="muted">
                {{ requestStatusLabel(item, '等待审批') }}
              </span>
            </div>
          </template>
        </PagedList>
      </n-tab-pane>
      <n-tab-pane v-if="owner" name="config" tab="群设置">
        <template v-if="config">
          <div class="setting-row">
            <div class="grow">
              <b>加群方式</b>
              <p>控制新成员的加入规则</p>
            </div>
            <n-select
              style="width: 140px"
              :value="config.join_policy"
              :options="[
                { label: '自由加入', value: 0 },
                { label: '需要审批', value: 1 },
                { label: '仅限邀请', value: 2 },
              ]"
              @update:value="updateConfig('join_policy', $event)"
            />
          </div>
          <div class="setting-row">
            <b class="grow">邀请权限</b>
            <n-select
              style="width: 140px"
              :value="config.invite_policy"
              :options="[
                { label: '仅群主和管理员', value: 0 },
                { label: '所有成员', value: 1 },
              ]"
              @update:value="updateConfig('invite_policy', $event)"
            />
          </div>
          <div class="setting-row">
            <b class="grow">@所有人权限</b>
            <n-select
              style="width: 140px"
              :value="config.mention_all_policy"
              :options="[
                { label: '仅群主和管理员', value: 0 },
                { label: '所有成员', value: 1 },
              ]"
              @update:value="updateConfig('mention_all_policy', $event)"
            />
          </div>
          <div v-for="[key, label] in configSwitches" :key="key" class="setting-row">
            <b class="grow">{{ label }}</b>
            <n-switch :value="!!config[key]" @update:value="updateConfig(key, $event)" />
          </div>
          <div class="setting-row">
            <div class="grow">
              <b>成员人数上限</b>
              <p>{{ config.member_limit }} 人</p>
            </div>
            <n-button
              secondary
              @click="
                () => {
                  openAction({
                    title: '成员上限',
                    fields: [field('member_limit', '人数', 'number', true)],
                    initial: { member_limit: config?.member_limit },
                    submit: async (v) => {
                      const isCurrent = captureScope()
                      await api.call('api/group/update_config', { conv_id: id, ...v })
                      if (!isCurrent()) return
                      await load()
                    },
                  })
                }
              "
            >
              修改
            </n-button>
          </div>
        </template>
      </n-tab-pane>
    </n-tabs>
  </div>
</template>
