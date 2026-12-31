<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { NAlert, NButton, NInput } from 'naive-ui'
import { api, ApiError, sameSession } from '../api/client'
import type { pb_wallet } from '../api/contracts'
import { chat } from '../stores/chat'
import { timeLabel } from '../models/chat'
import { commitFunding, queryFunding, isFundingRejection } from '../api/funding'
import { loadWalletRecordPage } from '../api/wallet-records'
import { walletRecordOptions, type WalletRecordCategory } from '../models/wallet-records'
import { useCursorPagination } from '../composables/useCursorPagination'
import VirtualCollection from './VirtualCollection.vue'
import {
  Wallet,
  ArrowDownLeft,
  ArrowUpRight,
  ChevronRight,
  ArrowLeft,
  ShieldCheck,
  ReceiptText,
  RefreshCw,
  Eye,
  EyeOff,
  LockKeyhole,
  CircleCheck,
  Clock3,
  Gift,
  ArrowLeftRight,
} from '@lucide/vue'
import {
  cnyToCents,
  isPayPassword,
  FundingRequestState,
  FundingResultCode,
  formatCny,
  fundingChanged,
  openFunding,
  readFundingRequest,
  saveFundingRequest,
  currentFundingRequest,
  fundingActionBusy,
  fundingActionSession,
  type FundingRequest,
} from '../models/funding'
const props = withDefaults(
  defineProps<{ active?: boolean; startView?: 'overview' | 'security' }>(),
  { active: true, startView: 'overview' },
)
const emit = defineEmits<{ resume: [request: FundingRequest]; back: [] }>()
type WalletView = 'overview' | 'recharge' | 'withdraw' | 'records' | 'security'
const securityReturn = ref<WalletView>('overview')
const view = ref<WalletView>(props.startView)
const viewTitles: Record<WalletView, string> = {
  overview: '我的钱包',
  recharge: '余额充值',
  withdraw: '余额提现',
  records: '账单与记录',
  security: '支付安全',
}
const viewDescriptions: Record<WalletView, string> = {
  overview: '管理余额，查看每一笔收支',
  recharge: '充值到余额，用于红包和转账',
  withdraw: '从可用余额转出测试资金',
  records: '余额明细、红包与转账，都在这里',
  security: '管理独立的支付密码，保护余额支付',
}
function navigate(target: WalletView) {
  view.value = target
  error.value = ''
  note.value = ''
  password.value = ''
  oldPassword.value = ''
  newPassword.value = ''
  confirmPassword.value = ''
}
function openSecurity() {
  securityReturn.value =
    view.value === 'recharge' || view.value === 'withdraw' ? view.value : 'overview'
  navigate('security')
}

const revealBalance = ref(true)
watch(
  () => props.startView,
  (value) => {
    securityReturn.value = 'overview'
    view.value = value
  },
)
watch(
  () => props.active,
  (active) => {
    if (active) {
      securityReturn.value = 'overview'
      view.value = props.startView
    }
  },
)
function openCash(nextMode: 'recharge' | 'withdraw') {
  mode.value = nextMode
  navigate(nextMode)
  cashCompleted.value = false
  amount.value = ''
  password.value = ''
  error.value = ''
  note.value = ''
}
function resume() {
  const item = pending.value
  if (!item) return
  if (item.mode === 'transfer' || item.mode === 'envelope') emit('resume', item)
  else {
    cashCompleted.value = false
    error.value = ''
    note.value = ''
    mode.value = item.mode
    view.value = item.mode
    amount.value = formatCny(item.amount)
  }
}
function showRecords(selected = category.value) {
  navigate('records')
  category.value = selected
  resetRecords()
  void loadRecords()
}
const detailLoading = ref(false)
const cashCompleted = ref(false)
const detail = ref<pb_wallet.WalletDetailData | null>(null),
  error = ref(''),
  note = ref('')
const amount = ref(''),
  password = ref(''),
  oldPassword = ref(''),
  newPassword = ref(''),
  confirmPassword = ref(''),
  remark = ref('')
const mode = ref<'recharge' | 'withdraw'>('recharge')
const busy = fundingActionBusy
const pending = computed({
  get: () => (currentFundingRequest.value?.uid === chat.uid ? currentFundingRequest.value : null),
  set: (item) => {
    currentFundingRequest.value = item
  },
})
const category = ref<WalletRecordCategory>('flow')
const recordsPager = useCursorPagination(
  async (cursor) => {
    const session = api.sessions.read()
    const page = await loadWalletRecordPage(category.value, chat.uid, cursor)
    if (!sameSession(session, api.sessions.read())) throw new Error('登录会话已变更，请重新加载')
    return page
  },
  (item) => item.id,
)
const {
  items: records,
  busy: recordsBusy,
  error: recordsError,
  more: hasMore,
  reset: resetRecords,
  load: loadRecords,
} = recordsPager
let generation = 0
const modeLabels: Record<FundingRequest['mode'], string> = {
  recharge: '充值',
  withdraw: '提现',
  transfer: '转账',
  envelope: '红包',
}
const cashNeedsSecurity = computed(
  () =>
    !!detail.value &&
    !detail.value.has_pay_password &&
    (view.value === 'withdraw' || !detail.value.can_recharge),
)
const cashAmount = computed(() => {
  try {
    return formatCny(cnyToCents(amount.value))
  } catch {
    return '0.00'
  }
})
function recordAmount(item: (typeof records.value)[number]) {
  const formatted = formatCny(item.amount)
  if (formatted === '—') return formatted
  if (item.direction === 'in') return `+${formatted.replace(/^-/, '')}`
  if (item.direction === 'out') return `−${formatted.replace(/^-/, '')}`
  return formatted
}
function selectCategory(value: WalletRecordCategory) {
  if (recordsBusy.value || value === category.value) return
  category.value = value
  resetRecords()
  void loadRecords()
}
function refresh() {
  error.value = ''
  void load()
  if (view.value === 'records') {
    resetRecords()
    void loadRecords()
  }
}
async function load() {
  const owner = chat.uid,
    token = ++generation
  if (!owner || !props.active) return
  detailLoading.value = true
  try {
    const result = await api.call('api/wallet/detail')
    if (owner === chat.uid && token === generation) detail.value = result
  } catch (e) {
    if (owner === chat.uid && token === generation) error.value = (e as Error).message
  } finally {
    if (owner === chat.uid && token === generation) detailLoading.value = false
  }
}
watch(
  () => [chat.uid, props.active],
  () => {
    const session = api.sessions.read()
    const sessionKey = session ? `${session.uid}:${session.session_id}` : ''
    if (fundingActionSession.value !== sessionKey) {
      fundingActionSession.value = sessionKey
      busy.value = false
    }
    detail.value = null
    resetRecords()
    error.value = ''
    note.value = ''
    password.value = ''
    oldPassword.value = ''
    newPassword.value = ''
    confirmPassword.value = ''
    cashCompleted.value = false
    pending.value = readFundingRequest(chat.uid)
    void load()
  },
  { immediate: true },
)
// 钱包通知只刷新读模型，不重置正在编辑的表单或操作结果。
watch(fundingChanged, () => {
  resetRecords()
  void load()
  if (props.active && view.value === 'records') void loadRecords()
})
function complete() {
  pending.value = null
  saveFundingRequest(null, chat.uid)
  password.value = ''
  amount.value = ''
  cashCompleted.value = true
  note.value = '操作已提交，可在资金记录中查询当前结果'
  fundingChanged.value++
}
async function confirmResult() {
  const item = pending.value,
    session = api.sessions.read()
  if (!item || busy.value) return
  busy.value = true
  error.value = ''
  try {
    const result = await queryFunding(item)
    if (!sameSession(session, api.sessions.read())) return
    if (result.request_state === FundingRequestState.Committed) complete()
    else note.value = '暂未确认这笔操作的结果，请继续查询，或输入支付密码重试这笔操作。'
  } catch (e) {
    if (sameSession(session, api.sessions.read())) error.value = (e as Error).message
  } finally {
    if (sameSession(session, api.sessions.read())) busy.value = false
  }
}
async function submit() {
  if (busy.value) return
  const owner = chat.uid,
    session = api.sessions.read(),
    first = !pending.value
  busy.value = true
  error.value = ''
  note.value = ''
  try {
    const item: FundingRequest = pending.value || {
      uid: owner,
      mode: mode.value,
      amount: cnyToCents(amount.value),
      requestId: crypto.randomUUID(),
      remark: remark.value,
    }
    if (first && item.mode !== 'recharge' && !detail.value?.has_pay_password) {
      openSecurity()
      throw new Error('请先设置支付密码后再操作')
    }
    if (item.mode !== 'recharge' && !isPayPassword(password.value))
      throw new Error('请输入6位数字支付密码')
    if (item.mode === 'recharge' && !detail.value?.can_recharge && first) {
      openSecurity()
      throw new Error('请先设置支付密码')
    }
    // 保存先于网络写入；结果未知时锁定业务参数，并始终复用原UUID。
    saveFundingRequest(item)
    pending.value = item
    await commitFunding(item, password.value)
    if (sameSession(session, api.sessions.read())) complete()
  } catch (e) {
    if (!sameSession(session, api.sessions.read())) return
    error.value = (e as Error).message
    if (e instanceof ApiError && e.code === FundingResultCode.PasswordRequired) openSecurity()
    if (first && isFundingRejection(e)) {
      pending.value = null
      saveFundingRequest(null, chat.uid)
    }
    if (pending.value) note.value = '已保留这笔操作，请先查询结果；重试不会新建交易。'
  } finally {
    if (sameSession(session, api.sessions.read())) {
      password.value = ''
      busy.value = false
    }
  }
}
async function changePassword() {
  if (busy.value) return
  const session = api.sessions.read()
  busy.value = true
  error.value = ''
  try {
    if (!isPayPassword(newPassword.value)) throw new Error('支付密码必须为6位数字')
    if (newPassword.value !== confirmPassword.value) throw new Error('两次输入的支付密码不一致')
    if (detail.value?.has_pay_password && !isPayPassword(oldPassword.value))
      throw new Error('请输入原6位数字支付密码')
    if (detail.value?.has_pay_password)
      await api.call('api/wallet/change_pay_password', {
        old_pay_password: oldPassword.value,
        pay_password: newPassword.value,
      })
    else await api.call('api/wallet/set_pay_password', { pay_password: newPassword.value })
    if (sameSession(session, api.sessions.read())) {
      await load()
      if (!sameSession(session, api.sessions.read())) return
      view.value = securityReturn.value
      note.value = '支付密码已更新'
    }
  } catch (e) {
    if (sameSession(session, api.sessions.read())) error.value = (e as Error).message
  } finally {
    if (sameSession(session, api.sessions.read())) {
      oldPassword.value = ''
      newPassword.value = ''
      confirmPassword.value = ''
      busy.value = false
    }
  }
}
</script>
<template>
  <section class="wallet-page" aria-label="我的钱包">
    <button class="wallet-settings-return" @click="emit('back')">
      <ArrowLeft :size="16" />
      个人设置
    </button>
    <header class="wallet-page-heading">
      <div>
        <span class="wallet-eyebrow">MY WALLET</span>
        <h1>
          我的钱包
          <span>．</span>
        </h1>
        <p>余额、账单与支付安全，一处管理</p>
      </div>
      <button
        class="wallet-refresh"
        aria-label="刷新钱包"
        :disabled="detailLoading"
        @click="refresh"
      >
        <RefreshCw :size="17" :class="{ 'is-spinning': detailLoading }" />
        <span>{{ detailLoading ? '更新中' : '刷新' }}</span>
      </button>
    </header>
    <nav class="wallet-navigation ui-segmented" aria-label="钱包导航">
      <button
        :aria-current="['overview', 'recharge', 'withdraw'].includes(view) ? 'page' : undefined"
        @click="navigate('overview')"
      >
        <Wallet :size="17" />
        余额
      </button>
      <button :aria-current="view === 'records' ? 'page' : undefined" @click="showRecords()">
        <ReceiptText :size="17" />
        账单与记录
      </button>
      <button :aria-current="view === 'security' ? 'page' : undefined" @click="openSecurity">
        <ShieldCheck :size="17" />
        支付安全
      </button>
    </nav>
    <n-alert v-if="error" type="error" :bordered="false" class="wallet-feedback">
      {{ error }}
    </n-alert>
    <n-alert
      v-if="note && !(cashCompleted && (view === 'recharge' || view === 'withdraw'))"
      type="success"
      :bordered="false"
      class="wallet-feedback"
    >
      {{ note }}
    </n-alert>
    <div v-if="pending" class="wallet-pending">
      <span class="wallet-pending-icon"><Clock3 :size="20" /></span>
      <div>
        <b>有一笔{{ modeLabels[pending.mode] }}待确认</b>
        <p>¥{{ formatCny(pending.amount) }} · 查询结果后再发起新的交易</p>
        <div class="wallet-pending-actions">
          <n-button size="small" :loading="busy" @click="confirmResult">查询结果</n-button>
          <n-button size="small" text :disabled="busy" @click="resume">
            继续处理原交易
            <ChevronRight :size="14" />
          </n-button>
        </div>
      </div>
    </div>
    <template v-if="view === 'overview'">
      <div class="wallet-overview-grid">
        <div class="wallet-balance-card">
          <div class="wallet-balance-heading">
            <span class="wallet-logo"><Wallet :size="20" /></span>
            <b>我的余额</b>
            <button
              :aria-label="revealBalance ? '隐藏余额' : '显示余额'"
              @click="revealBalance = !revealBalance"
            >
              <Eye v-if="revealBalance" :size="18" />
              <EyeOff v-else :size="18" />
            </button>
          </div>
          <p>可用余额 · 人民币</p>
          <strong class="wallet-balance">
            <small>¥</small>
            {{ revealBalance ? formatCny(detail?.wallet.balance) : '••••••' }}
          </strong>
          <span class="wallet-frozen">
            冻结金额 ¥{{ revealBalance ? formatCny(detail?.wallet.frozen_amount) : '••••' }}
          </span>
          <div class="wallet-cash-actions">
            <button :disabled="busy || !detail || !!pending" @click="openCash('recharge')">
              <ArrowDownLeft :size="18" />
              充值
            </button>
            <button :disabled="busy || !detail || !!pending" @click="openCash('withdraw')">
              <ArrowUpRight :size="18" />
              提现
            </button>
          </div>
        </div>
        <aside class="wallet-security-overview">
          <span class="wallet-security-emblem"><ShieldCheck :size="27" /></span>
          <span class="wallet-section-kicker">支付安全</span>
          <h2>
            {{
              !detail
                ? '正在读取钱包'
                : detail.has_pay_password
                  ? '支付密码已设置'
                  : '先为钱包加一道保护'
            }}
          </h2>
          <p>
            {{
              !detail
                ? '稍候即可查看余额与安全状态'
                : detail.has_pay_password
                  ? '转账、发红包和提现时验证，领取与自动退回无需输入。'
                  : '设置独立的6位数字支付密码，用于转账、发红包与提现。'
            }}
          </p>
          <n-button :disabled="!detail" @click="openSecurity">
            {{ detail?.has_pay_password ? '管理支付密码' : '设置支付密码' }}
            <ChevronRight :size="15" />
          </n-button>
        </aside>
      </div>
      <div class="wallet-section-heading">
        <h2>钱包服务</h2>
        <span>查看记录，管理支付</span>
      </div>
      <div class="wallet-service-grid">
        <button class="wallet-service-card" @click="showRecords()">
          <span class="wallet-service-icon"><ReceiptText :size="23" /></span>
          <span>
            <b>账单与记录</b>
            <small>余额明细、红包与转账</small>
          </span>
          <ChevronRight :size="18" />
        </button>
        <button class="wallet-service-card" @click="openSecurity">
          <span class="wallet-service-icon is-secure"><LockKeyhole :size="22" /></span>
          <span>
            <b>支付安全</b>
            <small>
              {{ detail?.has_pay_password ? '修改独立支付密码' : '设置支付密码，开启余额支付' }}
            </small>
          </span>
          <ChevronRight :size="18" />
        </button>
      </div>
    </template>
    <template v-else-if="view === 'recharge' || view === 'withdraw'">
      <div class="wallet-content-heading">
        <h2>{{ viewTitles[view] }}</h2>
        <p>{{ viewDescriptions[view] }}</p>
      </div>
      <div class="wallet-action-grid">
        <div class="wallet-form-card">
          <template v-if="cashCompleted">
            <div class="wallet-result">
              <CircleCheck :size="44" />
              <h3>{{ view === 'recharge' ? '充值已提交' : '提现已提交' }}</h3>
              <p>可在对应账单中查看这笔操作</p>
            </div>
            <n-button
              block
              class="wallet-primary"
              @click="showRecords(view === 'recharge' ? 'recharge' : 'withdrawal')"
            >
              查看账单
            </n-button>
            <n-button block text class="wallet-secondary" @click="openCash(view)">
              {{ view === 'recharge' ? '继续充值' : '继续提现' }}
            </n-button>
          </template>
          <template v-else>
            <div class="wallet-form-account">
              <span class="wallet-service-icon is-secure"><Wallet :size="21" /></span>
              <div>
                <b>{{ view === 'recharge' ? '充值至我的余额' : '从我的余额转出' }}</b>
                <small>可用余额 ¥{{ formatCny(detail?.wallet.balance) }}</small>
              </div>
            </div>
            <n-alert v-if="detail && !detail.has_pay_password" type="warning" :bordered="false">
              {{
                cashNeedsSecurity
                  ? '请先设置支付密码，再继续操作'
                  : '当前允许充值，建议先设置支付密码'
              }}
              <n-button text @click="openSecurity">
                去设置
                <ChevronRight :size="14" />
              </n-button>
            </n-alert>
            <div class="wallet-form-field">
              <label for="wallet-cash-amount">
                {{ view === 'recharge' ? '充值金额' : '提现金额' }}
                <small>人民币 / 元</small>
              </label>
              <div class="wallet-amount-input">
                <span>¥</span>
                <n-input
                  id="wallet-cash-amount"
                  v-model:value="amount"
                  placeholder="0.00"
                  :bordered="false"
                  :disabled="busy || !!pending"
                  :input-props="{ inputmode: 'decimal', 'aria-label': '人民币金额' }"
                />
              </div>
            </div>
            <div v-if="view === 'withdraw' && !cashNeedsSecurity" class="wallet-form-field">
              <label>支付密码</label>
              <n-input
                v-model:value="password"
                type="password"
                placeholder="请输入6位支付密码"
                :maxlength="6"
                :disabled="busy"
                :input-props="{ inputmode: 'numeric', autocomplete: 'off' }"
              />
            </div>
            <div class="wallet-payment-total">
              <span>{{ view === 'recharge' ? '充值金额' : '提现金额' }}</span>
              <strong>
                ¥{{ pending && pending.mode === view ? formatCny(pending.amount) : cashAmount }}
              </strong>
            </div>
            <n-button
              v-if="cashNeedsSecurity && !pending"
              block
              class="wallet-primary"
              @click="openSecurity"
            >
              设置支付密码
            </n-button>
            <n-button
              v-else
              block
              class="wallet-primary"
              :loading="busy"
              :disabled="!detail || (!!pending && pending.mode !== view)"
              @click="submit"
            >
              {{ pending ? '按原请求重试' : view === 'recharge' ? '确认充值' : '确认提现' }}
            </n-button>
          </template>
        </div>
        <aside class="wallet-help-card">
          <span class="wallet-section-kicker">操作说明</span>
          <h3>{{ view === 'recharge' ? '充值后即可使用余额' : '仅可提现可用余额' }}</h3>
          <p>
            {{
              view === 'recharge'
                ? '余额可用于发红包、转账等操作，充值结果以账单与最新余额为准。'
                : '冻结金额不参与提现。提现需验证支付密码，操作结果可在账单中查询。'
            }}
          </p>
          <div class="wallet-help-divider"></div>
          <ShieldCheck :size="18" />
          <p>当前为测试模拟资金账户，不关联银行卡或真实支付渠道。</p>
        </aside>
      </div>
    </template>
    <template v-else-if="view === 'security'">
      <div class="wallet-content-heading">
        <h2>支付安全</h2>
        <p>支付密码与登录密码独立，请妥善保管</p>
      </div>
      <div class="wallet-action-grid">
        <div class="wallet-form-card">
          <div class="wallet-form-account">
            <span class="wallet-service-icon is-secure"><LockKeyhole :size="22" /></span>
            <div>
              <b>{{ detail?.has_pay_password ? '修改支付密码' : '设置支付密码' }}</b>
              <small>
                {{
                  detail?.has_pay_password
                    ? '验证原密码后设置新的支付密码'
                    : '为余额支付设置独立凭证'
                }}
              </small>
            </div>
          </div>
          <div v-if="detail?.has_pay_password" class="wallet-form-field">
            <label>原支付密码</label>
            <n-input
              v-model:value="oldPassword"
              type="password"
              placeholder="原6位数字支付密码"
              :maxlength="6"
              :disabled="busy"
              :input-props="{ inputmode: 'numeric', autocomplete: 'off' }"
            />
          </div>
          <div class="wallet-form-field">
            <label>{{ detail?.has_pay_password ? '新支付密码' : '支付密码' }}</label>
            <n-input
              v-model:value="newPassword"
              type="password"
              placeholder="设置6位数字支付密码"
              :maxlength="6"
              :disabled="busy"
              :input-props="{ inputmode: 'numeric', autocomplete: 'off' }"
            />
          </div>
          <div class="wallet-form-field">
            <label>确认支付密码</label>
            <n-input
              v-model:value="confirmPassword"
              type="password"
              placeholder="再次输入6位数字支付密码"
              :maxlength="6"
              :disabled="busy"
              :input-props="{ inputmode: 'numeric', autocomplete: 'off' }"
              @keyup.enter="changePassword"
            />
          </div>
          <n-button
            block
            class="wallet-primary"
            :loading="busy"
            :disabled="!detail"
            @click="changePassword"
          >
            {{
              securityReturn === 'recharge'
                ? '保存并继续充值'
                : securityReturn === 'withdraw'
                  ? '保存并继续提现'
                  : '保存支付密码'
            }}
          </n-button>
        </div>
        <aside class="wallet-help-card">
          <span class="wallet-section-kicker">使用说明</span>
          <h3>在需要支付时验证</h3>
          <ul>
            <li>转账、发红包与提现需要支付密码</li>
            <li>领取红包、收款和自动退回无需输入</li>
            <li>连续输错5次将锁定15分钟</li>
          </ul>
          <div class="wallet-help-divider"></div>
          <ShieldCheck :size="18" />
          <p>支付密码不在本地保存。请勿向他人透露。</p>
        </aside>
      </div>
    </template>
    <template v-else>
      <div class="wallet-content-heading">
        <h2>账单与记录</h2>
        <p>{{ viewDescriptions.records }}</p>
      </div>
      <div class="wallet-record-card">
        <div class="wallet-record-filters" role="group" aria-label="账单分类">
          <button
            v-for="option in walletRecordOptions"
            :key="option.value"
            :aria-pressed="category === option.value"
            :disabled="recordsBusy"
            @click="selectCategory(option.value)"
          >
            {{ option.label }}
          </button>
        </div>
        <n-alert v-if="recordsError" type="error" :bordered="false" class="wallet-record-error">
          {{ recordsError }}
          <n-button text @click="loadRecords()">重试</n-button>
        </n-alert>
        <VirtualCollection
          v-if="records.length"
          :key="category"
          :items="records"
          :item-key="(item) => item.id"
          :item-size="82"
          item-resizable
          :active="props.active && view === 'records'"
          :gap="0"
          class="wallet-record-list"
          :aria-busy="recordsBusy"
        >
          <template #default="{ item }">
            <div class="wallet-record-row">
              <span
                class="wallet-record-icon"
                :class="{
                  'is-red': item.kind === 'envelope',
                  'is-income': item.direction === 'in',
                }"
              >
                <Gift v-if="item.kind === 'envelope'" :size="20" />
                <ArrowDownLeft v-else-if="item.direction === 'in'" :size="20" />
                <ArrowUpRight v-else-if="item.direction === 'out'" :size="20" />
                <ArrowLeftRight v-else :size="20" />
              </span>
              <div class="wallet-record-copy">
                <b>{{ item.title }}</b>
                <small>
                  {{ item.createdTs ? timeLabel(item.createdTs, true) : '—' }} · {{ item.label }}
                </small>
              </div>
              <strong
                class="wallet-record-amount"
                :class="{ 'is-income': item.direction === 'in' }"
              >
                {{ recordAmount(item) }}
                <small>元</small>
              </strong>
              <button
                v-if="item.kind"
                class="wallet-record-detail"
                :aria-label="`查看${item.title}详情`"
                @click="openFunding(item.kind, item.id)"
              >
                <ChevronRight :size="17" />
              </button>
            </div>
          </template>
        </VirtualCollection>
        <div v-if="!records.length && !recordsError" class="wallet-record-empty">
          <ReceiptText :size="32" />
          <b>{{ recordsBusy ? '正在读取账单…' : '还没有相关记录' }}</b>
          <p>{{ recordsBusy ? '请稍候' : '完成交易后，可在这里查看资金记录' }}</p>
        </div>
        <n-button
          v-if="hasMore"
          block
          text
          class="wallet-record-more"
          :loading="recordsBusy"
          @click="loadRecords()"
        >
          加载更多记录
        </n-button>
        <p v-else-if="records.length && !recordsBusy" class="wallet-record-end">已显示全部记录</p>
      </div>
    </template>
    <p class="wallet-environment">
      <ShieldCheck :size="13" />
      Chatly 测试资金账户 · 人民币 CNY
    </p>
  </section>
</template>
<style scoped>
.wallet-page {
  max-width: 880px;
  margin: 0 auto;
  color: var(--text);
}
.wallet-settings-return {
  border: 0;
  background: transparent;
  color: var(--text-muted);
  display: inline-flex;
  align-items: center;
  gap: 7px;
  padding: 4px 0;
  font-size: 12px;
}
.wallet-settings-return:hover {
  color: var(--primary);
}
.wallet-page-heading {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 20px;
  margin: 24px 0;
}
.wallet-eyebrow {
  color: var(--text-muted);
  font-size: 10px;
  font-weight: 650;
  letter-spacing: 2px;
}
.wallet-page-heading h1 {
  font-size: 30px;
  letter-spacing: -1px;
  margin: 7px 0 8px;
  line-height: 1.25;
}
.wallet-page-heading h1 > span {
  color: var(--primary);
}
.wallet-page-heading p {
  margin: 0;
  color: var(--text-muted);
  font-size: 13px;
}
.wallet-refresh {
  display: flex;
  align-items: center;
  gap: 7px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 10px;
  padding: 9px 12px;
  color: var(--text-secondary);
  font-size: 12px;
}
.wallet-navigation {
  margin-bottom: 24px;
}
.wallet-navigation button {
  display: flex;
  justify-content: center;
  align-items: center;
  gap: 8px;
  font-size: 13px;
}

.wallet-feedback {
  margin-bottom: 16px;
}
.wallet-overview-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr);
  gap: 20px;
}
.wallet-balance-card {
  position: relative;
  background: radial-gradient(ellipse at 95% 0%, #ffffff15, transparent 60%), var(--inverse);
  border-radius: 20px;
  padding: 25px 28px;
  color: var(--surface);
  box-shadow: 0 9px 24px #30251a15;
}
.wallet-balance-heading {
  display: flex;
  align-items: center;
  gap: 10px;
}
.wallet-logo {
  display: grid;
  place-items: center;
  background: #ffffff1c;
  width: 34px;
  height: 34px;
  border-radius: 11px;
}
.wallet-balance-heading > b {
  font-size: 14px;
  flex: 1;
  font-weight: 550;
}
.wallet-balance-heading button {
  border: 0;
  background: transparent;
  color: var(--inverse-muted);
  padding: 6px;
}
.wallet-balance-card > p {
  font-size: 12px;
  color: var(--inverse-muted);
  margin: 23px 0 6px;
}
.wallet-balance {
  display: flex;
  align-items: baseline;
  gap: 9px;
  font-size: clamp(29px, 3.5vw, 43px);
  font-weight: 550;
  letter-spacing: -1px;
  line-height: 1.4;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
}
.wallet-balance > small {
  font-size: 22px;
  font-weight: 400;
}
.wallet-frozen {
  display: block;
  font-size: 12px;
  color: var(--inverse-muted);
  margin-top: 8px;
}
.wallet-cash-actions {
  display: flex;
  gap: 12px;
  margin-top: 25px;
}
.wallet-cash-actions button {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  border: 1px solid #ffffff35;
  border-radius: 10px;
  background: #ffffff12;
  color: var(--surface);
  min-height: 42px;
  font-size: 13px;
  font-weight: 550;
  transition: background 150ms;
}
.wallet-cash-actions button:first-child {
  background: var(--surface);
  color: var(--primary);
  border-color: var(--surface);
}
.wallet-cash-actions button:hover {
  box-shadow: 0 3px 12px #30251a20;
}
.wallet-security-overview {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 20px;
  padding: 25px;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
}
.wallet-security-emblem {
  display: grid;
  place-items: center;
  color: var(--primary);
  background: var(--primary-soft);
  width: 48px;
  height: 48px;
  border-radius: 15px;
  margin-bottom: 18px;
}
.wallet-section-kicker {
  color: var(--text-muted);
  font-size: 12px;
}
.wallet-security-overview h2 {
  font-size: 16px;
  margin: 7px 0 9px;
}
.wallet-security-overview p {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.8;
  margin: 0 0 16px;
}
.wallet-security-overview > .n-button {
  margin-top: auto;
}
.wallet-section-heading {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  margin: 28px 0 12px;
}
.wallet-section-heading h2 {
  margin: 0;
  font-size: 14px;
}
.wallet-section-heading span {
  color: var(--text-muted);
  font-size: 12px;
}
.wallet-service-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}
.wallet-service-card {
  width: 100%;
  border: 1px solid var(--border);
  border-radius: 15px;
  background: var(--surface);
  display: flex;
  align-items: center;
  text-align: left;
  gap: 13px;
  padding: 20px;
  color: inherit;
  transition:
    border-color 150ms,
    box-shadow 150ms;
}
.wallet-service-card:hover {
  border-color: var(--border-strong);
  box-shadow: 0 4px 12px #30251a0a;
}
.wallet-service-card > span:nth-child(2) {
  flex: 1;
  min-width: 0;
}
.wallet-service-card b,
.wallet-service-card small {
  display: block;
}
.wallet-service-card b {
  font-size: 13px;
  font-weight: 600;
}
.wallet-service-card small {
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.6;
  margin-top: 5px;
}
.wallet-service-card > svg {
  color: var(--text-muted);
}
.wallet-service-icon {
  width: 42px;
  height: 42px;
  border-radius: 13px;
  background: var(--accent-soft);
  color: var(--accent-strong);
  display: grid;
  place-items: center;
  flex-shrink: 0;
}
.wallet-service-icon.is-secure {
  background: var(--primary-soft);
  color: var(--primary);
}
.wallet-environment {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  margin: 27px 0 8px;
  color: var(--text-muted);
  font-size: 12px;
}
.wallet-pending {
  background: var(--warning-soft);
  border: 1px solid var(--border);
  border-radius: 14px;
  display: flex;
  gap: 12px;
  padding: 18px;
  margin-bottom: 20px;
  color: var(--warning);
}
.wallet-pending-icon {
  padding-top: 2px;
}
.wallet-pending b {
  font-size: 13px;
}
.wallet-pending p {
  font-size: 12px;
  line-height: 1.6;
  margin: 6px 0 12px;
}
.wallet-pending-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 16px;
  align-items: center;
}
.wallet-content-heading {
  margin: 0 0 20px;
}
.wallet-content-heading h2 {
  font-size: 20px;
  margin: 0 0 7px;
}
.wallet-content-heading p {
  font-size: 12px;
  color: var(--text-muted);
  margin: 0;
}
.wallet-action-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.55fr) minmax(0, 1fr);
  gap: 20px;
  align-items: start;
}
.wallet-form-card {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 18px;
  padding: 26px;
  min-width: 0;
}
.wallet-form-account {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 24px;
}
.wallet-form-account b,
.wallet-form-account small {
  display: block;
}
.wallet-form-account b {
  font-size: 14px;
}
.wallet-form-account small {
  margin-top: 5px;
  font-size: 12px;
  color: var(--text-muted);
}
.wallet-form-card > .n-alert {
  margin-bottom: 22px;
}
.wallet-form-field {
  margin-top: 20px;
}
.wallet-form-field > label {
  display: block;
  font-size: 12px;
  color: var(--text-secondary);
  margin: 0 0 9px;
}
.wallet-form-field > label small {
  float: right;
  color: var(--text-muted);
  font-size: 12px;
}
.wallet-amount-input {
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--surface-subtle);
  border: 1px solid var(--border);
  border-radius: 12px;
  padding: 10px 13px;
}
.wallet-amount-input:focus-within {
  border-color: var(--primary);
  box-shadow: 0 0 0 3px var(--primary-soft);
}
.wallet-amount-input > span {
  font-size: 21px;
}
.wallet-amount-input :deep(.n-input) {
  font-size: 28px;
  background: transparent;
  --n-color: transparent !important;
}
.wallet-amount-input :deep(.n-input__input-el) {
  height: 38px;
  line-height: 38px;
}
.wallet-payment-total {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 15px;
  border-top: 1px solid var(--border);
  padding-top: 18px;
  margin-top: 24px;
}
.wallet-payment-total span {
  font-size: 12px;
  color: var(--text-muted);
}
.wallet-payment-total strong {
  font-size: 23px;
  font-weight: 600;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
}
.wallet-primary {
  margin-top: 24px;
  height: 44px;
  border-radius: 10px;
  --n-color: var(--primary) !important;
  --n-color-hover: var(--primary-hover) !important;
  --n-text-color: var(--surface) !important;
  --n-text-color-hover: var(--surface) !important;
  --n-border: none !important;
  --n-border-hover: none !important;
}
.wallet-secondary {
  margin-top: 14px;
}
.wallet-help-card {
  background: var(--surface-muted);
  border: 1px solid var(--border);
  border-radius: 16px;
  padding: 23px;
}
.wallet-help-card h3 {
  font-size: 14px;
  margin: 10px 0;
}
.wallet-help-card p,
.wallet-help-card li {
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.9;
}
.wallet-help-card p {
  margin: 8px 0 0;
}
.wallet-help-card ul {
  padding-left: 16px;
  margin: 14px 0 0;
}
.wallet-help-card li + li {
  margin-top: 8px;
}
.wallet-help-card > svg {
  color: var(--text-muted);
}
.wallet-help-divider {
  border-top: 1px solid var(--border);
  margin: 20px 0 16px;
}
.wallet-result {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  color: var(--primary);
  padding: 20px 0 8px;
}
.wallet-result h3 {
  font-size: 18px;
  margin: 18px 0 8px;
}
.wallet-result p {
  color: var(--text-muted);
  font-size: 12px;
  margin: 0;
}
.wallet-record-card {
  border: 1px solid var(--border);
  border-radius: 17px;
  background: var(--surface);
  overflow: hidden;
}
.wallet-record-filters {
  display: flex;
  gap: 6px;
  padding: 16px;
  border-bottom: 1px solid var(--border);
  flex-wrap: wrap;
}
.wallet-record-filters button {
  padding: 8px 11px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-muted);
  font-size: 12px;
}
.wallet-record-filters button[aria-pressed='true'] {
  color: var(--primary);
  background: var(--primary-soft);
  font-weight: 550;
}
.wallet-record-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 18px 20px;
  border-bottom: 1px solid var(--border);
}
.wallet-record-icon {
  color: var(--accent-strong);
  background: var(--accent-soft);
  width: 39px;
  height: 39px;
  border-radius: 12px;
  display: grid;
  place-items: center;
  flex-shrink: 0;
}
.wallet-record-icon.is-red {
  color: var(--danger);
  background: var(--danger-soft);
}
.wallet-record-icon.is-income {
  color: var(--primary);
  background: var(--primary-soft);
}
.wallet-record-copy {
  flex: 1;
  min-width: 0;
}
.wallet-record-copy b,
.wallet-record-copy small {
  display: block;
}
.wallet-record-copy b {
  font-size: 13px;
  font-weight: 550;
}
.wallet-record-copy small {
  color: var(--text-muted);
  font-size: 12px;
  line-height: 1.6;
  margin-top: 5px;
  overflow-wrap: anywhere;
}
.wallet-record-amount {
  font-weight: 600;
  font-size: 16px;
  overflow-wrap: anywhere;
  font-variant-numeric: tabular-nums;
  max-width: 44%;
  text-align: right;
}
.wallet-record-amount.is-income {
  color: var(--primary);
}
.wallet-record-amount small {
  color: var(--text-muted);
  font-size: 10px;
  font-weight: 400;
  margin-left: 4px;
}
.wallet-record-detail {
  display: grid;
  place-items: center;
  border: 0;
  color: var(--text-muted);
  background: transparent;
  border-radius: 8px;
  padding: 7px;
}
.wallet-record-detail:hover {
  background: var(--primary-soft);
  color: var(--primary);
}
.wallet-record-empty {
  display: grid;
  justify-items: center;
  padding: 50px 15px;
  color: var(--text-muted);
  text-align: center;
}
.wallet-record-empty b {
  color: var(--text-muted);
  font-size: 13px;
  font-weight: 500;
  margin-top: 15px;
}
.wallet-record-empty p {
  font-size: 12px;
  margin: 8px 0 0;
}
.wallet-record-more {
  border-top: 1px solid var(--border);
  padding: 20px;
  height: 48px;
}
.wallet-record-end {
  text-align: center;
  color: var(--text-muted);
  font-size: 12px;
  padding: 8px 0 15px;
  margin: 0;
}
.wallet-record-error {
  margin: 16px;
}
button {
  cursor: pointer;
}
button:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}
button:focus-visible {
  outline: 2px solid var(--focus-ring);
  outline-offset: 3px;
}
.is-spinning {
  animation: wallet-refresh-spin 1s linear infinite;
}
@keyframes wallet-refresh-spin {
  to {
    transform: rotate(360deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .is-spinning {
    animation: none;
  }
}
@media (max-width: 760px) {
  .wallet-overview-grid,
  .wallet-action-grid {
    grid-template-columns: minmax(0, 1fr);
  }
  .wallet-security-overview {
    display: none;
  }
  .wallet-help-card {
    padding: 20px;
  }
}
@media (max-width: 520px) {
  .wallet-page-heading {
    margin: 18px 0 22px;
  }
  .wallet-page-heading h1 {
    font-size: 26px;
  }
  .wallet-page-heading p {
    font-size: 12px;
  }
  .wallet-refresh {
    padding: 8px;
  }
  .wallet-refresh > span {
    display: none;
  }
  .wallet-balance-card {
    padding: 23px;
  }
  .wallet-balance {
    font-size: 36px;
  }
  .wallet-service-grid {
    grid-template-columns: minmax(0, 1fr);
    gap: 12px;
  }
  .wallet-form-card {
    padding: 22px 20px;
  }
  .wallet-record-row {
    padding: 16px 12px;
    gap: 9px;
  }
  .wallet-record-amount {
    font-size: 14px;
  }
  .wallet-navigation button {
    gap: 5px;
    font-size: 12px;
    padding: 11px 6px;
  }
  .wallet-record-filters {
    padding: 12px;
  }
}
</style>
