<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { NModal, NAlert, NButton, NInput, NPopconfirm } from 'naive-ui'
import {
  X,
  UserRound,
  Users,
  MessageSquare,
  UserPlus,
  ShieldCheck,
  ChevronRight,
  RefreshCw,
  Pencil,
  LockKeyhole,
} from '@lucide/vue'
import Avatar from './Avatar.vue'
import { api, sameSession } from '../api/client'
import type { dto_friend, dto_user, pb_friend, pb_group } from '../api/contracts'
import { chat } from '../stores/chat'
import { notifications } from '../stores/notifications'
import { RequestStatus } from '../models/requests'
import { ContactCardType, type CardConversation, type ContactCardSnapshot } from '../models/contact'
import {
  canManageGroup,
  GroupRight,
  GroupMemberStatus,
  GroupRole,
  GroupJoinPolicy,
} from '../models/group-permissions'

const popoverHost = ref<HTMLElement | null>(null)
// 好友申请来源：消息中的名片。
const friendRequestSourceCard = 4
const props = defineProps<{ id: string; type: ContactCardType; snapshot?: ContactCardSnapshot }>()
const emit = defineEmits<{
  close: []
  chat: [target: CardConversation]
  group: [id: string]
  self: []
  changed: []
}>()
const profile = ref<dto_user.PublicProfile | null>(null)
const relation = ref<pb_friend.RelationData | null>(null)
const friend = ref<dto_friend.FriendDetail | null>(null)
const group = ref<pb_group.CardData | null>(null)
const loading = ref(false),
  busy = ref(false),
  error = ref(''),
  note = ref('')
const view = ref<'profile' | 'request' | 'remark'>('profile')
const requestText = ref(''),
  remark = ref(''),
  requestSent = ref(false)
const person = computed(() => props.type === ContactCardType.Person)
const myself = computed(() => person.value && props.id === chat.uid)
const title = computed(() =>
  person.value
    ? friend.value?.remark || profile.value?.nickname || '个人名片'
    : group.value?.group.conv_name || '群聊名片',
)
const avatar = computed(() =>
  person.value ? profile.value?.avatar_small : group.value?.group.avatar,
)
const badge = computed(() => {
  if (person.value)
    return myself.value
      ? '我自己'
      : relation.value?.blocked
        ? '黑名单'
        : relation.value?.is_friend
          ? '我的好友'
          : '非好友'
  if (group.value?.group.conv_status) return '已解散'
  if (!group.value?.is_member) return '尚未加入'
  return ['群成员', '群管理员', '群主'][group.value.role] || '群成员'
})
const actor = computed(() =>
  group.value?.is_member
    ? {
        member_uid: chat.uid,
        member_status: GroupMemberStatus.Active,
        role: group.value.role,
        admin_rights: group.value.admin_rights,
        banned_rights: 0,
        banned_until_ts: 0,
      }
    : null,
)
const management = computed(() =>
  [GroupRight.invite, GroupRight.edit, GroupRight.moderate].some((right) =>
    canManageGroup(actor.value, right),
  ),
)
const groupRoleHint = computed(() => {
  if (group.value?.role === GroupRole.Owner) return '你是群主，可管理群设置、管理员和成员。'
  const rights = [
    canManageGroup(actor.value, GroupRight.invite) ? '邀请与入群审核' : '',
    canManageGroup(actor.value, GroupRight.edit) ? '群资料与公告' : '',
    canManageGroup(actor.value, GroupRight.moderate) ? '成员管理' : '',
  ].filter(Boolean)
  return rights.length
    ? `你的管理权限：${rights.join('、')}`
    : '可查看群资料与成员，管理操作按群权限开放。'
})
let alive = true,
  contextGeneration = 0,
  readGeneration = 0
function capture() {
  const token = contextGeneration,
    session = api.sessions.read()
  return () => alive && token === contextGeneration && sameSession(session, api.sessions.read())
}
async function load() {
  const current = capture(),
    token = ++readGeneration,
    id = props.id
  loading.value = true
  error.value = ''
  profile.value = null
  relation.value = null
  friend.value = null
  group.value = null
  try {
    if (person.value) {
      const state = myself.value ? null : await api.call('api/friend/relation', { target_uid: id })
      const details = state?.is_friend
        ? await api.call('api/friend/detail', { target_uid: id })
        : null
      const user = myself.value
        ? await api.call('api/user/detail')
        : details?.profile ||
          chat.profiles[id] || {
            uid: id,
            account_id: '',
            nickname: props.snapshot?.display_name || '',
            bio: props.snapshot?.description || '',
            gender: 0,
            birth_date: '',
            city_id: 0,
            avatar_small: props.snapshot?.avatar_small || '',
          }
      if (!current() || token !== readGeneration) return
      profile.value = {
        uid: user.uid,
        account_id: user.account_id || '',
        nickname: user.nickname,
        bio: user.bio || '',
        gender: user.gender || 0,
        birth_date: user.birth_date || '',
        city_id: user.city_id || 0,
        avatar_small: user.avatar_small,
      }
      relation.value = details
        ? { is_friend: true, blocked: details.blocked, blocked_by: details.blocked_by }
        : state
      friend.value = details
      remark.value = details?.remark || ''
      if (myself.value || details) chat.profiles[user.uid] = user
      chat.decorate()
    } else {
      const card = await api.call('api/group/card', { conv_id: id })
      if (current() && token === readGeneration) group.value = card
    }
  } catch (cause) {
    if (current() && token === readGeneration) error.value = (cause as Error).message
  } finally {
    if (current() && token === readGeneration) loading.value = false
  }
}
watch(
  () => [props.id, props.type, chat.uid, api.sessions.read()?.session_id],
  () => {
    contextGeneration++
    requestSent.value = false
    view.value = 'profile'
    busy.value = false
    note.value = ''
    requestText.value = `你好，我是${chat.profile?.nickname || 'Chatly 用户'}`
    void load()
  },
  { immediate: true },
)
onScopeDispose(() => {
  alive = false
  contextGeneration++
  readGeneration++
})
async function sendRequest() {
  if (busy.value || loading.value) return
  const current = capture(),
    id = props.id
  busy.value = true
  error.value = ''
  note.value = ''
  try {
    if (person.value) {
      if (myself.value || !relation.value || relation.value.is_friend || relation.value.blocked)
        return
      const result = await api.call('api/friend/send_request', {
        target_uid: id,
        source: friendRequestSourceCard,
        request_msg: requestText.value,
      })
      if (!current()) return
      requestSent.value = result.status === RequestStatus.Pending
      note.value =
        result.status === RequestStatus.Accepted ? '已添加为好友' : '好友申请已发送，等待对方确认'
      if (result.status === RequestStatus.Accepted) await chat.loadSocial()
    } else {
      if (!group.value?.can_join || group.value.is_member) return
      const result = await api.call('api/group/send_request', {
        conv_id: id,
        request_msg: requestText.value,
      })
      if (!current()) return
      note.value =
        result.status === RequestStatus.Accepted ? '已加入群聊' : '入群申请已发送，等待审核'
      if (result.status === RequestStatus.Accepted) {
        await chat.loadSocial()
        if (!current()) return
        await chat.loadConversations()
      }
    }
    if (!current()) return
    view.value = 'profile'
    await load()
    if (current()) void notifications.refresh(person.value ? 'friend' : 'group')
  } catch (cause) {
    if (current()) error.value = (cause as Error).message
  } finally {
    if (current()) busy.value = false
  }
}
async function saveRemark() {
  if (busy.value || !relation.value?.is_friend) return
  const current = capture(),
    id = props.id
  busy.value = true
  error.value = ''
  try {
    await api.call('api/friend/update_remark', { target_uid: id, remark: remark.value })
    if (!current()) return
    await chat.loadSocial()
    if (!current()) return
    view.value = 'profile'
    note.value = '备注已更新'
    await load()
  } catch (cause) {
    if (current()) error.value = (cause as Error).message
  } finally {
    if (current()) busy.value = false
  }
}
async function changeRelation(action: 'block' | 'unblock' | 'delete') {
  if (busy.value || myself.value) return
  const current = capture(),
    id = props.id,
    convID = friend.value?.conv_id
  busy.value = true
  error.value = ''
  try {
    await api.call(`api/friend/${action}`, { target_uid: id })
    if (!current()) return
    emit('changed')
    await chat.loadSocial()
    if (!current()) return
    if (convID && convID !== '0') await chat.refreshConversations([convID])
    else if (action === 'unblock') await chat.loadConversations()
    if (!current()) return
    note.value = { block: '已加入黑名单', unblock: '已移出黑名单', delete: '已删除好友' }[action]
    await load()
  } catch (cause) {
    if (current()) error.value = (cause as Error).message
  } finally {
    if (current()) busy.value = false
  }
}
async function startChat() {
  if (busy.value || loading.value) return
  const current = capture(),
    id = props.id,
    name = title.value,
    image = avatar.value
  busy.value = true
  error.value = ''
  try {
    if (person.value) {
      if (!relation.value?.is_friend || relation.value.blocked) return
      const result = await api.call('api/friend/open_conversation', { target_uid: id })
      if (!current()) return
      emit('chat', { id: result.conv_id, type: 1, title: name, avatar: image })
    } else if (group.value?.is_member && !group.value.group.conv_status) {
      emit('chat', { id, type: 2, title: name, avatar: image })
    } else return
    emit('close')
  } catch (cause) {
    if (current()) error.value = (cause as Error).message
  } finally {
    if (current()) busy.value = false
  }
}
function selfInfo() {
  emit('self')
  emit('close')
}
function groupInfo() {
  emit('group', props.id)
  emit('close')
}
</script>
<template>
  <n-modal :show="true" @update:show="!$event && emit('close')">
    <div ref="popoverHost" class="ui-dialog-host">
      <div
        class="contact-detail ui-dialog"
        role="dialog"
        :aria-label="person ? '个人名片详情' : '群聊名片详情'"
      >
        <header class="ui-dialog-header">
          <span>
            <UserRound v-if="person" :size="17" />
            <Users v-else :size="18" />
            {{ person ? '个人名片' : '群聊名片' }}
          </span>
          <button class="ui-dialog-close" aria-label="关闭名片详情" @click="emit('close')">
            <X :size="20" />
          </button>
        </header>
        <div class="contact-detail-body">
          <n-alert v-if="error" type="error" :bordered="false">
            {{ error }}
            <n-button text :disabled="busy || loading" @click="load">重新读取</n-button>
          </n-alert>
          <n-alert v-if="note" type="success" :bordered="false">{{ note }}</n-alert>
          <p v-if="loading" class="contact-loading">正在读取当前资料与身份…</p>
          <template v-else-if="profile || group">
            <div class="contact-detail-hero">
              <Avatar :name="title" :src="avatar" :size="68" :group="!person" />
              <h2>{{ title }}</h2>
              <span
                class="contact-status"
                :class="{ 'is-owner': !person && group?.is_member && group.role === GroupRole.Owner }"
              >
                {{ badge }}
              </span>
              <p v-if="person && friend?.remark">昵称：{{ profile?.nickname }}</p>
            </div>
            <dl class="contact-facts">
              <template v-if="person">
                <dt>Chatly 账号</dt>
                <dd>{{ profile?.account_id || '未设置' }}</dd>
                <dt>个性签名</dt>
                <dd>{{ profile?.bio || '暂无签名' }}</dd>
              </template>
              <template v-else>
                <dt>群聊人数</dt>
                <dd>{{ group?.group.member_count }} 人</dd>
                <dt>群聊简介</dt>
                <dd>{{ group?.group.about || '暂无简介' }}</dd>
              </template>
            </dl>
            <template v-if="view === 'remark'">
              <label class="contact-field-label">好友备注</label>
              <n-input
                v-model:value="remark"
                :maxlength="64"
                :disabled="busy"
                placeholder="为这位好友设置备注"
              />
              <n-button
                block
                type="primary"
                class="contact-primary"
                :loading="busy"
                @click="saveRemark"
              >
                保存备注
              </n-button>
              <n-button
                block
                text
                class="contact-secondary"
                :disabled="busy"
                @click="view = 'profile'"
              >
                取消
              </n-button>
            </template>
            <template v-else-if="view === 'request'">
              <label class="contact-field-label">{{ person ? '好友验证消息' : '入群说明' }}</label>
              <n-input
                v-model:value="requestText"
                type="textarea"
                :maxlength="255"
                :disabled="busy"
                placeholder="向对方介绍一下自己"
              />
              <n-button
                block
                type="primary"
                class="contact-primary"
                :loading="busy"
                @click="sendRequest"
              >
                {{ person ? '发送好友申请' : '发送入群申请' }}
              </n-button>
              <n-button
                block
                text
                class="contact-secondary"
                :disabled="busy"
                @click="view = 'profile'"
              >
                取消
              </n-button>
            </template>
            <template v-else-if="person">
              <template v-if="myself">
                <p class="contact-permission-note">这是你自己的名片。</p>
                <n-button block type="primary" class="contact-primary" @click="selfInfo">
                  前往个人设置
                </n-button>
              </template>
              <template v-else>
                <p v-if="relation?.blocked" class="contact-permission-note">
                  <LockKeyhole :size="14" />
                  已加入黑名单：双方暂时无法发送私聊消息。
                </p>
                <p v-if="relation?.blocked_by && relation.is_friend" class="contact-permission-note">
                  对方已将你加入黑名单：双方暂时无法发送私聊消息。
                </p>
                <n-button
                  v-if="relation?.is_friend && !relation.blocked"
                  block
                  type="primary"
                  class="contact-primary"
                  :loading="busy"
                  @click="startChat"
                >
                  <MessageSquare :size="17" />
                  发消息
                </n-button>
                <n-button
                  v-else-if="relation && !relation.is_friend && !relation.blocked && !requestSent"
                  block
                  type="primary"
                  class="contact-primary"
                  :disabled="busy"
                  @click="view = 'request'"
                >
                  <UserPlus :size="17" />
                  {{ relation?.blocked_by ? '申请恢复好友' : '添加好友' }}
                </n-button>
                <p v-else-if="requestSent" class="contact-permission-note">
                  申请已发送，等待对方确认
                </p>
                <p v-else-if="relation?.blocked_by" class="contact-permission-note">
                  当前无法添加好友
                </p>
                <button
                  v-if="relation?.is_friend"
                  class="contact-action-row"
                  :disabled="busy"
                  @click="view = 'remark'"
                >
                  <Pencil :size="16" />
                  设置备注
                  <ChevronRight :size="15" />
                </button>
                <n-button
                  v-if="relation?.blocked"
                  block
                  secondary
                  class="contact-secondary"
                  :loading="busy"
                  @click="changeRelation('unblock')"
                >
                  移出黑名单
                </n-button>
                <div v-if="relation?.is_friend" class="contact-danger-actions">
                  <n-popconfirm
                    :to="popoverHost || undefined"
                    class="ui-confirm-popover"
                    @positive-click="changeRelation('delete')"
                  >
                    <template #trigger>
                      <n-button text type="error" :disabled="busy">删除好友</n-button>
                    </template>
                    仅删除你的好友关系和会话列表，确认继续？
                  </n-popconfirm>
                  <n-popconfirm
                    v-if="!relation.blocked"
                    :to="popoverHost || undefined"
                    class="ui-confirm-popover"
                    @positive-click="changeRelation('block')"
                  >
                    <template #trigger>
                      <n-button text type="error" :disabled="busy">加入黑名单</n-button>
                    </template>
                    加入后双方均无法发送私聊消息，并从你的通讯录和会话列表隐藏此好友；移出黑名单后恢复显示。确认加入？
                  </n-popconfirm>
                </div>
              </template>
            </template>
            <template v-else-if="group?.is_member && !group.group.conv_status">
              <p class="contact-permission-note">
                <ShieldCheck :size="15" />
                {{ groupRoleHint }}
              </p>
              <n-button
                block
                type="primary"
                class="contact-primary"
                :disabled="busy"
                @click="startChat"
              >
                <MessageSquare :size="17" />
                进入群聊
              </n-button>
              <button class="contact-action-row" @click="groupInfo">
                <ShieldCheck v-if="management" :size="17" />
                <Users v-else :size="17" />
                {{ management ? '管理群聊' : '查看群资料' }}
                <ChevronRight :size="15" />
              </button>
            </template>
            <template v-else-if="group">
              <p v-if="group.join_hint" class="contact-permission-note">{{ group.join_hint }}</p>
              <n-button
                v-if="group.can_join"
                block
                type="primary"
                class="contact-primary"
                :loading="busy"
                @click="
                  group.join_policy === GroupJoinPolicy.Open ? sendRequest() : (view = 'request')
                "
              >
                <UserPlus :size="17" />
                {{ group.join_policy === GroupJoinPolicy.Open ? '加入群聊' : '申请加入群聊' }}
              </n-button>
              <n-button v-else block secondary class="contact-secondary" disabled>
                {{
                  group.group.conv_status
                    ? '群聊已解散'
                    : group.request_pending
                      ? '等待审核'
                      : '暂时无法加入'
                }}
              </n-button>
            </template>
          </template>
          <n-button v-if="!loading" text class="contact-refresh" :disabled="busy" @click="load">
            <RefreshCw :size="13" />
            刷新当前资料
          </n-button>
        </div>
      </div>
    </div>
  </n-modal>
</template>
<style scoped>
.contact-detail {
  width: min(420px, calc(100vw - 28px));
}
.contact-detail > header {
  color: var(--text-secondary);
}
.contact-detail > header > span {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
}
.contact-detail-body {
  padding: var(--dialog-padding);
  max-height: calc(90dvh - 60px);
  overflow-y: auto;
}
.contact-detail-body > .n-alert {
  margin-bottom: 16px;
}
.contact-loading {
  color: var(--text-secondary);
  text-align: center;
  padding: 40px 0;
  font-size: 13px;
}
.contact-detail-hero {
  display: flex;
  flex-direction: column;
  align-items: center;
  padding: 5px 0 23px;
}
.contact-detail-hero h2 {
  font-size: 21px;
  font-weight: 600;
  margin: 16px 0 10px;
  overflow-wrap: anywhere;
  text-align: center;
}
.contact-detail-hero p {
  font-size: 12px;
  color: var(--text-secondary);
  margin: 10px 0 0;
}
.contact-status {
  color: var(--text-secondary);
  background: var(--surface-muted);
  padding: 4px 10px;
  border-radius: 6px;
  font-size: 11px;
}
.contact-status.is-owner {
  color: var(--warning);
  background: var(--warning-soft);
}
.contact-facts {
  display: grid;
  grid-template-columns: 82px minmax(0, 1fr);
  gap: 15px;
  padding: 19px 0;
  border-top: 1px solid var(--border);
  border-bottom: 1px solid var(--border);
  margin: 0;
  font-size: 12px;
  line-height: 1.8;
}
.contact-facts dt {
  color: var(--text-secondary);
}
.contact-facts dd {
  margin: 0;
  color: var(--text);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.contact-permission-note {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin: 17px 0 0;
  color: var(--text-secondary);
  font-size: 12px;
  line-height: 1.8;
}
.contact-permission-note > svg {
  flex-shrink: 0;
  margin-top: 3px;
}
.contact-primary {
  height: 43px;
  border-radius: 10px;
  margin-top: 22px;
}
.contact-primary :deep(.n-button__content) {
  gap: 8px;
}
.contact-secondary {
  margin-top: 14px;
}
.contact-action-row {
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  text-align: left;
  border: 0;
  border-bottom: 1px solid var(--surface-muted);
  background: transparent;
  padding: 18px 1px;
  color: var(--text-secondary);
  font-size: 12px;
  cursor: pointer;
}
.contact-action-row > svg:last-child {
  margin-left: auto;
}
.contact-danger-actions {
  display: flex;
  justify-content: center;
  gap: 24px;
  margin-top: 22px;
}
.contact-danger-actions :deep(.n-button) {
  font-size: 11px;
  color: var(--danger);
}
.contact-field-label {
  display: block;
  margin: 22px 0 10px;
  font-size: 12px;
  color: var(--text-secondary);
}
.contact-refresh {
  display: flex;
  margin: 22px auto 0;
  color: var(--text-muted) !important;
  font-size: 11px !important;
}
.contact-refresh :deep(.n-button__content) {
  gap: 5px;
}
button:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}
</style>
