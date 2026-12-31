<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { NTabs, NTabPane, NButton, NSwitch, NSelect, NAlert, useMessage } from 'naive-ui'
import { ShieldCheck, Monitor, LogOut, Camera, HardDrive, Wallet, ChevronRight } from '@lucide/vue'
import Avatar from './Avatar.vue'
import PagedList from './PagedList.vue'
import VirtualCollection from './VirtualCollection.vue'
import { api } from '../api/client'
import { passwordDigest } from '../models/password'
import { chat } from '../stores/chat'
import { field } from '../composables/actions'
import { useActionScope } from '../composables/useActionScope'
import { timeLabel } from '../models/chat'
import type { dto_friend, dto_user } from '../api/contracts'
import { ContactCardType, type ContactCardSnapshot } from '../models/contact'
withDefaults(defineProps<{ active?: boolean; refresh?: number }>(), { active: true, refresh: 0 })
const emit = defineEmits<{
  wallet: []
  card: [id: string, type: ContactCardType, snapshot: ContactCardSnapshot]
}>()
const { openAction, captureScope } = useActionScope(() => chat.profile?.uid)
let loadGeneration = 0
const tab = ref('privacy')
const clearingListCache = ref(false)
const toast = useMessage(),
  config = ref<dto_user.UserConfig | null>(null),
  devices = ref<dto_user.Device[]>([]),
  error = ref(''),
  version = ref(0),
  saving = ref(false)
async function load() {
  const current = ++loadGeneration
  const isCurrent = captureScope()
  error.value = ''
  try {
    const [nextConfig, nextDevices] = await Promise.all([
      api.call('api/user/config'),
      api.call('api/user/device_list').then((d) => d.devices || []),
    ])
    if (!isCurrent() || current !== loadGeneration) return
    config.value = nextConfig
    devices.value = nextDevices
  } catch (e) {
    if (isCurrent() && current === loadGeneration) error.value = (e as Error).message
  }
}
onMounted(load)
async function clearListCache() {
  if (clearingListCache.value) return
  clearingListCache.value = true
  let cleared = false
  try {
    await chat.clearListCache()
    cleared = true
    await chat.loadSocial()
    await chat.loadConversations()
    toast.success('列表缓存已清除并重新同步')
  } catch (e) {
    toast.error(
      `${cleared ? '列表缓存已清除，重新同步失败' : '清除列表缓存失败'}：${(e as Error).message}`,
    )
  } finally {
    clearingListCache.value = false
  }
}
function editProfile() {
  const p = chat.profile
  openAction({
    title: '编辑个人资料',
    fields: [
      { ...field('phone', '手机号'), disabled: true, placeholder: '未绑定' },
      field('nickname', '昵称', 'text', true),
      { ...field('account_id', 'Chatly 账号'), disabled: true },
      field('bio', '个性签名', 'textarea'),
      field('first_name', '名字'),
      field('last_name', '姓氏'),
      {
        ...field('gender', '性别', 'select'),
        options: [
          { label: '保密', value: 0 },
          { label: '男', value: 1 },
          { label: '女', value: 2 },
        ],
      },
      field('birth_date', '生日（YYYY-MM-DD）'),
      field('city_id', '城市编号', 'number'),
      field('timezone', '时区（如 Asia/Shanghai）'),
    ],
    initial: {
      ...p,
      phone: p?.phone ? [p.country_code, p.phone].filter(Boolean).join(' ') : '',
    },
    submit: async (v) => {
      const { nickname, bio, first_name, last_name, gender, birth_date, city_id, timezone } = v
      await api.call('api/user/update', {
        nickname,
        bio,
        first_name,
        last_name,
        gender,
        birth_date,
        city_id,
        timezone,
      })
      chat.profile = await api.call('api/user/detail')
    },
  })
}
async function uploadAvatar(event: Event) {
  const file = (event.target as HTMLInputElement).files?.[0]
  if (!file) return
  try {
    if (file.size > 5 * 1024 * 1024) throw new Error('头像不能超过 5 MiB')
    const form = new FormData()
    form.append('file', file)
    const data = await api.call('api/oss/upload_avatar', form)
    await api.call('api/user/update', {
      avatar_small: data.resource_id,
      avatar_medium: data.resource_id,
      avatar_large: data.resource_id,
    })
    chat.profile = await api.call('api/user/detail')
    toast.success('头像已更新')
  } catch (e) {
    toast.error((e as Error).message)
  }
}
async function setConfig(key: keyof dto_user.UserConfig, value: boolean | number) {
  if (saving.value) return
  const isCurrent = captureScope()
  ++loadGeneration
  saving.value = true
  try {
    await api.call('api/user/update_config', { [key]: value })
    if (!isCurrent()) return
    // Invalidate reads started before the write completed, including a manual reload.
    const current = ++loadGeneration
    const updated = await api.call('api/user/config')
    if (isCurrent() && current === loadGeneration) config.value = updated
  } catch (e) {
    if (isCurrent()) toast.error((e as Error).message)
  } finally {
    saving.value = false
  }
}
function password() {
  openAction({
    title: '修改密码',
    description: '修改后所有设备将退出登录，请使用新密码重新登录。',
    fields: [
      field('old_password', '当前密码', 'password', true),
      field('password', '新密码（8～72 字节）', 'password', true),
    ],
    submit: async (v) => {
      await api.call('api/user/update_password', {
        old_password: passwordDigest(v.old_password),
        password: passwordDigest(v.password),
      })
      api.expire()
    },
  })
}
function remove(device: dto_user.Device) {
  openAction({
    title: '移除登录设备',
    description: `确认移除 ${device.device_name || '此设备'}？该设备需要重新登录。`,
    fields: [],
    danger: true,
    submit: async () => {
      await api.call('api/user/remove_device', { session_id: device.session_id })
      if (device.current) api.expire()
      else await load()
    },
  })
}
function logout() {
  openAction({
    title: '退出登录',
    description: '确认退出当前设备的登录？',
    fields: [],
    submitLabel: '退出登录',
    submit: async () => {
      await api.call('api/user/sign_out')
      api.expire()
    },
  })
}
function deleteAccount() {
  openAction({
    title: '注销账户',
    description: '此操作会注销账户并撤销所有登录会话，请确认后输入密码。',
    fields: [field('password', '当前密码', 'password', true)],
    danger: true,
    submitLabel: '确认注销',
    submit: async (v) => {
      await api.call('api/user/delete', { password: passwordDigest(v.password) })
      api.expire()
    },
  })
}
function openBlockedCard(item: dto_friend.UserBlock) {
  // 黑名单列表刚读取的公开展示字段覆盖旧缓存，避免已删除好友的名片一直使用旧资料。
  chat.profiles[item.blocked_uid] = {
    ...chat.profiles[item.blocked_uid],
    uid: item.blocked_uid,
    nickname: item.nickname,
    avatar_small: item.avatar_small,
  }
  emit('card', item.blocked_uid, ContactCardType.Person, {
    display_name: item.nickname,
    avatar_small: item.avatar_small,
  })
}
function unblock(uid: string) {
  openAction({
    title: '移出黑名单',
    fields: [],
    submit: async () => {
      await api.call('api/friend/unblock', { target_uid: uid })
      await chat.loadSocial()
      const convID = chat.friends.find((friend) => friend.friend_uid === uid)?.conv_id
      if (convID && convID !== '0') await chat.refreshConversations([convID])
      else await chat.loadConversations()
      version.value++
    },
  })
}
</script>
<template>
  <div class="settings-panel">
    <n-alert v-if="error" type="error">
      {{ error }}
      <n-button text @click="load">重试</n-button>
    </n-alert>
    <div class="profile-hero">
      <label class="avatar-edit">
        <Avatar :name="chat.profile?.nickname" :src="chat.profile?.avatar_medium" :size="76" />
        <span><Camera :size="15" /></span>
        <input type="file" accept="image/*" @change="uploadAvatar" />
      </label>
      <div class="profile-copy">
        <span class="eyebrow">我的账户</span>
        <h2>{{ chat.profile?.nickname || '我的账户' }}</h2>
        <p>{{ chat.profile?.bio || '写一句签名，让朋友更了解你。' }}</p>
      </div>
      <n-button secondary @click="editProfile">编辑资料</n-button>
    </div>
    <button class="settings-wallet-entry" @click="emit('wallet')">
      <span class="settings-wallet-icon"><Wallet :size="25" /></span>
      <span>
        <b>我的钱包</b>
        <small>余额、账单与支付安全</small>
      </span>
      <ChevronRight :size="20" />
    </button>
    <n-tabs v-model:value="tab" type="segment" class="settings-tabs">
      <n-tab-pane name="privacy" tab="隐私与通知">
        <div v-if="config" class="setting-list">
          <div class="setting-row">
            <div class="grow">
              <b>好友添加方式</b>
              <p>选择谁可以与你建立联系</p>
            </div>
            <n-select
              style="width: 136px"
              :value="config.friend_policy"
              :disabled="saving"
              :options="[
                { label: '允许所有人', value: 0 },
                { label: '需要验证', value: 1 },
                { label: '拒绝添加', value: 2 },
              ]"
              @update:value="setConfig('friend_policy', $event)"
            />
          </div>
          <div
            v-for="[key, label, desc] in [
              ['allow_phone_search', '手机号搜索', '允许别人通过手机号找到你'],
              ['allow_account_id_search', '账号搜索', '允许别人通过 Chatly 账号找到你'],
              ['notify_enabled', '消息通知', '接收新消息提醒'],
              ['notify_preview', '消息预览', '在提醒中显示消息内容'],
            ]"
            :key="key"
            class="setting-row"
          >
            <div class="grow">
              <b>{{ label }}</b>
              <p>{{ desc }}</p>
            </div>
            <n-switch
              :value="!!config[key as keyof dto_user.UserConfig]"
              :disabled="saving"
              @update:value="setConfig(key as keyof dto_user.UserConfig, $event)"
            />
          </div>
        </div>
      </n-tab-pane>
      <n-tab-pane name="devices" display-directive="show:lazy" tab="登录设备">
        <p class="muted">管理已登录的设备，保护账户安全。</p>
        <VirtualCollection
          :active="active && tab === 'devices'"
          :items="devices"
          :item-key="(item) => item.session_id"
          :item-size="96"
          item-resizable
        >
          <template #default="{ item: device }">
            <div class="setting-row">
              <Monitor :size="24" />
              <div class="grow">
                <b>
                  {{ device.device_name || '未命名设备' }}
                  <small v-if="device.current" class="pill">当前设备</small>
                </b>
                <p>{{ device.login_ip }} · {{ timeLabel(device.active_ts, true) }}</p>
              </div>
              <n-button quaternary type="error" @click="remove(device)">移除</n-button>
            </div>
          </template>
        </VirtualCollection>
      </n-tab-pane>
      <n-tab-pane name="blocked" display-directive="show:lazy" tab="黑名单">
        <PagedList
          endpoint="api/friend/blocked_list"
          :active="active && tab === 'blocked'"
          :item-key="(item) => item.block_id"
          :refresh="version + refresh"
        >
          <template #default="{ item }">
            <div class="setting-row">
              <button
                class="blocked-profile grow"
                :aria-label="`查看${item.nickname || '用户'}的名片`"
                @click="openBlockedCard(item)"
              >
                <Avatar :name="item.nickname || '用户'" :src="item.avatar_small" />
                <span>{{ item.nickname || '用户' }}</span>
              </button>
              <n-button secondary @click="unblock(item.blocked_uid)">移出</n-button>
            </div>
          </template>
        </PagedList>
      </n-tab-pane>
      <n-tab-pane name="cache" tab="本地缓存">
        <div class="setting-row">
          <HardDrive :size="24" />
          <div class="grow">
            <b>会话、好友和群列表缓存</b>
            <p>清除当前账号在此浏览器保存的列表与同步游标，并重新拉取。</p>
            <p>聊天记录和登录状态保留。</p>
          </div>
          <n-button secondary :loading="clearingListCache" @click="clearListCache">
            清除并重新同步
          </n-button>
        </div>
      </n-tab-pane>
      <n-tab-pane name="security" tab="账户安全">
        <div class="setting-row">
          <ShieldCheck :size="24" />
          <div class="grow">
            <b>登录密码</b>
            <p>建议定期更新你的密码</p>
          </div>
          <n-button secondary @click="password">修改密码</n-button>
        </div>
        <div class="setting-row">
          <LogOut :size="24" />
          <div class="grow">
            <b>退出当前账户</b>
            <p>下次使用时需要重新登录</p>
          </div>
          <n-button secondary @click="logout">退出登录</n-button>
        </div>
        <div class="danger-zone">
          <b>注销账户</b>
          <p class="muted">注销将停用你的账户，请谨慎操作。</p>
          <n-button secondary type="error" @click="deleteAccount">注销账户</n-button>
        </div>
      </n-tab-pane>
    </n-tabs>
  </div>
</template>

<style scoped>
.blocked-profile {
  display: flex;
  align-items: center;
  gap: 14px;
  border: 0;
  background: transparent;
  color: inherit;
  text-align: left;
  padding: 0;
  cursor: pointer;
}
.blocked-profile > span:last-child {
  min-width: 0;
  overflow-wrap: anywhere;
}
.settings-wallet-entry {
  display: flex;
  align-items: center;
  gap: 15px;
  width: 100%;
  border: 1px solid var(--border);
  background: var(--surface-subtle);
  border-radius: 13px;
  text-align: left;
  padding: 19px 20px;
  margin: 0 0 26px;
}
.settings-wallet-icon {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border-radius: 12px;
  background: var(--primary-soft);
  color: var(--primary);
}
.settings-wallet-entry > span:nth-child(2) {
  flex: 1;
}
.settings-wallet-entry b,
.settings-wallet-entry small {
  display: block;
}
.settings-wallet-entry b {
  font-size: 15px;
  color: var(--text);
}
.settings-wallet-entry small {
  font-size: 12px;
  color: var(--text-secondary);
  margin-top: 5px;
}
.settings-wallet-entry > svg {
  color: var(--text-muted);
}
.settings-wallet-entry:hover {
  background: var(--primary-soft);
}
</style>
