<script setup lang="ts">
import { computed, ref, watch, onUnmounted } from 'vue'
import { NModal, NInput, NButton, NAlert, NSelect } from 'naive-ui'
import { X, ArrowLeft, ArrowLeftRight, Gift, ShieldCheck, ChevronRight, Check } from '@lucide/vue'
import Avatar from './Avatar.vue'
import FundingRecipientSelect from './FundingRecipientSelect.vue'
import type { GroupMemberSelection } from '../models/group-members'
import { api, sameSession } from '../api/client'
import { commitFunding, queryFunding, isFundingRejection } from '../api/funding'
import type { pb_wallet } from '../api/contracts'
import { chat } from '../stores/chat'
import {
  cnyToCents,
  isPayPassword,
  FundingRequestState,
  maximumEnvelopeShares,
  maximumFundingAmountCents,
  formatCny,
  currentFundingRequest,
  fundingActionBusy,
  fundingActionSession,
  fundingChanged,
  readFundingRequest,
  saveFundingRequest,
  openFunding,
  type FundingKind,
  type FundingRequest,
} from '../models/funding'
const props = defineProps<{
  kind: FundingKind
  convId: string
  convType: number
  peerName?: string
  peerAvatar?: string
}>()
const emit = defineEmits<{ close: []; wallet: []; resume: [request: FundingRequest] }>()
const stage = ref<'edit' | 'pay' | 'done'>('edit')
const amount = ref(''),
  remark = ref(''),
  password = ref(''),
  error = ref(''),
  notice = ref('')
const wallet = ref<pb_wallet.WalletDetailData | null>(null)
const resultID = ref('')
const paying = ref(false),
  walletLoading = ref(false)
const count = ref('1'),
  envelopeType = ref(2)
const receivers = ref<GroupMemberSelection[]>([])
const prepared = ref<FundingRequest | null>(null)
// 只标记当前组件亲自提交或查单的请求，区分关闭后重开的原交易。
let handledRequestID = ''
const packetStyle = ref(2)
const exclusive = computed(() => group.value && red.value && packetStyle.value === 3)
const group = computed(() => props.convType === 2)
const busy = fundingActionBusy
const red = computed(() => props.kind === 'envelope')
const title = computed(() => (red.value ? '发红包' : '转账'))
const pending = computed(() =>
  currentFundingRequest.value?.uid === chat.uid ? currentFundingRequest.value : null,
)
const chatPending = computed(() => {
  const item = pending.value
  return item?.mode === 'transfer' || item?.mode === 'envelope' ? item : null
})
const matches = computed(
  () =>
    !pending.value ||
    (chatPending.value?.mode === props.kind && chatPending.value.convId === props.convId),
)
const payeeName = computed(() =>
  group.value && (!red.value || exclusive.value)
    ? chatPending.value?.receiverName || receivers.value[0]?.name || '请选择群内收款人'
    : props.peerName || '私聊好友',
)
const money = computed(() =>
  pending.value && matches.value
    ? formatCny(pending.value.amount)
    : prepared.value && stage.value !== 'edit'
      ? formatCny(prepared.value.amount)
      : amount.value || '0.00',
)
const previewTotal = computed(() => {
  try {
    let cents = BigInt(cnyToCents(amount.value))
    if (group.value && red.value && !exclusive.value && envelopeType.value === 1) {
      const shares = Number(count.value)
      if (!Number.isInteger(shares) || shares < 1 || shares > maximumEnvelopeShares) return '0.00'
      cents *= BigInt(shares)
    }
    return formatCny(String(cents))
  } catch {
    return '0.00'
  }
})
function draft(): FundingRequest {
  const totalCount = group.value && red.value && !exclusive.value ? Number(count.value) : 1
  if (!Number.isInteger(totalCount) || totalCount < 1 || totalCount > maximumEnvelopeShares)
    throw new Error(`红包份数须为1至${maximumEnvelopeShares}份`)
  let total = BigInt(cnyToCents(amount.value))
  if (group.value && red.value && envelopeType.value === 1) total *= BigInt(totalCount)
  if (total > maximumFundingAmountCents || total < BigInt(totalCount))
    throw new Error('总金额须保证每份至少一分，且不超过金额上限')
  const receiver = receivers.value[0]
  if (group.value && (!red.value || exclusive.value) && (!receiver || receiver.uid === chat.uid))
    throw new Error('请选择一名其他群成员作为收款人')
  const common = {
    uid: chat.uid,
    requestId: crypto.randomUUID(),
    amount: String(total),
    convId: props.convId,
    convType: props.convType,
    receiverName: receiver?.name,
    remark: remark.value,
  }
  return red.value
    ? {
        ...common,
        mode: 'envelope',
        receiverUids: exclusive.value && receiver ? [receiver.uid] : undefined,
        envelopeType: group.value && !exclusive.value ? envelopeType.value : 1,
        totalCount,
      }
    : { ...common, mode: 'transfer', receiverUid: receiver?.uid }
}

async function loadWallet() {
  const session = api.sessions.read()
  walletLoading.value = true
  error.value = ''
  try {
    const data = await api.call('api/wallet/detail')
    if (sameSession(session, api.sessions.read())) wallet.value = data
  } catch (e) {
    if (sameSession(session, api.sessions.read())) error.value = (e as Error).message
  } finally {
    walletLoading.value = false
  }
}
watch(
  () => [props.kind, props.convId, props.convType],
  () => {
    const session = api.sessions.read()
    const key = session ? `${session.uid}:${session.session_id}` : ''
    if (fundingActionSession.value !== key) {
      fundingActionSession.value = key
      busy.value = false
    }
    currentFundingRequest.value = readFundingRequest(chat.uid)
    amount.value = matches.value && pending.value ? formatCny(pending.value.amount) : ''
    remark.value = matches.value && pending.value ? pending.value.remark : ''
    password.value = ''
    prepared.value = null
    const item = matches.value ? chatPending.value : null
    const packet = item?.mode === 'envelope' ? item : null
    count.value = String(packet ? packet.totalCount : 1)
    envelopeType.value = packet ? packet.envelopeType : 2
    packetStyle.value = packet?.receiverUids?.length ? 3 : envelopeType.value
    const receiver = item?.mode === 'transfer' ? item.receiverUid : packet?.receiverUids?.[0]
    receivers.value = receiver ? [{ uid: receiver, name: item?.receiverName || '原收款人' }] : []
    if (packet && group.value && packet.envelopeType === 1)
      amount.value = formatCny(String(BigInt(packet.amount) / BigInt(packet.totalCount)))
    stage.value = pending.value && matches.value ? 'pay' : 'edit'
    error.value = ''
    notice.value = ''
    void loadWallet()
  },
  { immediate: true },
)
// 原窗口仍可能在关闭后完成网络提交；新窗口不能把旧确认页当成新的付款。
watch(pending, (item, previous) => {
  if (
    item ||
    !previous ||
    previous.mode !== props.kind ||
    (previous.mode !== 'transfer' && previous.mode !== 'envelope') ||
    previous.convId !== props.convId ||
    previous.requestId === handledRequestID
  )
    return
  stage.value = 'edit'
  prepared.value = null
  amount.value = ''
  remark.value = ''
  password.value = ''
  resultID.value = ''
  notice.value = '原交易状态已由其他窗口更新，请查看交易记录后再发起新的操作。'
  void loadWallet()
})
onUnmounted(() => {
  password.value = ''
})
function prepare() {
  error.value = ''
  try {
    if (!matches.value) return
    prepared.value = draft()
    if (!wallet.value?.has_pay_password) {
      emit('wallet')
      return
    }
    stage.value = 'pay'
  } catch (e) {
    error.value = (e as Error).message
  }
}
function completed(id: string) {
  resultID.value = id
  saveFundingRequest(null, chat.uid)
  fundingChanged.value++
  notice.value = ''
  stage.value = 'done'
}
async function pay() {
  if (busy.value || !matches.value) return
  const session = api.sessions.read(),
    first = !pending.value
  error.value = ''
  notice.value = ''
  try {
    if (!isPayPassword(password.value)) throw new Error('请输入6位数字支付密码')
    const item: FundingRequest = pending.value || prepared.value || draft()
    handledRequestID = item.requestId
    saveFundingRequest(item)
    busy.value = true
    paying.value = true
    const result = await commitFunding(item, password.value)
    if (!sameSession(session, api.sessions.read())) return
    completed('envelope_id' in result ? result.envelope_id : result.biz_id)
  } catch (e) {
    if (!sameSession(session, api.sessions.read())) return
    error.value = (e as Error).message
    if (first && isFundingRejection(e)) saveFundingRequest(null, chat.uid)
    if (pending.value) notice.value = '已保留原交易，请先查询结果；再次付款会复用原请求。'
  } finally {
    if (sameSession(session, api.sessions.read())) {
      password.value = ''
      paying.value = false
      busy.value = false
    }
  }
}
async function checkResult() {
  const item = pending.value,
    session = api.sessions.read()
  if (!item || busy.value) return
  handledRequestID = item.requestId
  busy.value = true
  error.value = ''
  try {
    const result = await queryFunding(item)
    if (!sameSession(session, api.sessions.read())) return
    if (result.request_state === FundingRequestState.Committed) {
      if (
        (item.mode === 'transfer' || item.mode === 'envelope') &&
        item.mode === props.kind &&
        item.convId === props.convId
      )
        completed('envelope_id' in result ? result.envelope_id : result.biz_id)
      else {
        saveFundingRequest(null, chat.uid)
        fundingChanged.value++
        notice.value = '上一笔交易已确认提交，现在可以填写当前交易。'
        stage.value = 'edit'
      }
    } else notice.value = '暂未确认交易结果。请继续查询，或按原请求重试。'
  } catch (e) {
    if (sameSession(session, api.sessions.read())) error.value = (e as Error).message
  } finally {
    if (sameSession(session, api.sessions.read())) busy.value = false
  }
}
function inspect() {
  emit('close')
  openFunding(props.kind, resultID.value)
}
</script>
<template>
  <n-modal :show="true" @update:show="!$event && emit('close')">
    <div
      class="funding-compose ui-dialog"
      :class="{ 'is-red': red }"
      role="dialog"
      :aria-label="title"
    >
      <header class="funding-compose-header ui-dialog-header">
        <button
          v-if="stage === 'pay' && !pending"
          class="funding-icon-button"
          aria-label="返回填写金额"
          :disabled="busy"
          @click="stage = 'edit'"
        >
          <ArrowLeft :size="20" />
        </button>
        <span v-else class="funding-brand">
          <Gift v-if="red" :size="20" />
          <ArrowLeftRight v-else :size="20" />
        </span>
        <b>{{ stage === 'pay' ? '确认付款' : title }}</b>
        <button
          class="funding-icon-button ui-dialog-close"
          aria-label="关闭资金操作"
          @click="emit('close')"
        >
          <X :size="20" />
        </button>
      </header>
      <div class="funding-compose-body">
        <n-alert v-if="error" type="error" :bordered="false">{{ error }}</n-alert>
        <n-button v-if="!wallet && !walletLoading" text @click="loadWallet">重试读取钱包</n-button>
        <n-alert v-if="notice" type="info" :bordered="false">{{ notice }}</n-alert>
        <template v-if="!matches && pending">
          <div class="funding-recipient">
            <ShieldCheck :size="36" />
            <h2>先确认上一笔交易</h2>
            <p>
              还有一笔 ¥{{ formatCny(pending.amount) }} 的操作待确认。原交易不会发送给当前聊天对象。
            </p>
          </div>
          <n-button block :disabled="busy" @click="checkResult">查询原交易结果</n-button>
          <n-button
            v-if="pending.mode === 'transfer' || pending.mode === 'envelope'"
            block
            secondary
            :disabled="busy"
            @click="emit('resume', pending)"
          >
            继续处理原交易
          </n-button>
          <n-button v-else block text @click="emit('wallet')">前往钱包处理</n-button>
        </template>
        <template v-else-if="stage === 'done'">
          <div class="funding-recipient funding-success">
            <span class="funding-success-icon"><Check :size="30" /></span>
            <h2>交易已确认提交</h2>
            <p>收款状态请查看交易详情</p>
          </div>
          <div class="funding-confirm-amount">
            <small>人民币</small>
            <strong>¥{{ money }}</strong>
          </div>
          <n-button block class="funding-submit" @click="emit('close')">完成</n-button>
          <n-button block text @click="inspect">查看交易详情</n-button>
        </template>
        <template v-else>
          <div class="funding-recipient funding-recipient-summary">
            <Avatar :name="group && red ? peerName : payeeName" :src="peerAvatar" :size="42" />
            <div>
              <span>{{ group && red ? '发送到群聊' : red ? '发红包给' : '转账给' }}</span>
              <h2>{{ group && red ? peerName : payeeName }}</h2>
            </div>
          </div>
          <template v-if="stage === 'edit'">
            <div class="funding-edit-fields">
              <div v-if="group && red" class="funding-field">
                <label>红包类型</label>
                <n-select
                  v-model:value="packetStyle"
                  @update:value="
                    (value) => {
                      if (value !== 3) envelopeType = value
                      else count = '1'
                    }
                  "
                  :options="[
                    { label: '拼手气红包 · 随机金额', value: 2 },
                    { label: '普通红包 · 每份相同', value: 1 },
                    { label: '专属红包 · 指定成员领取', value: 3 },
                  ]"
                  :disabled="paying"
                />
              </div>
              <div v-if="group && (!red || exclusive)" class="funding-field funding-group-picker">
                <label>
                  {{ red ? '专属领取人' : '收款人' }}
                  <small>选择一名群成员</small>
                </label>
                <FundingRecipientSelect v-model="receivers" :conv-id="convId" :disabled="paying" />
              </div>
              <div v-if="group && red && !exclusive" class="funding-field">
                <label>
                  红包数量
                  <small>每人限领一份</small>
                </label>
                <n-input
                  v-model:value="count"
                  :placeholder="`红包个数（1—${maximumEnvelopeShares}）`"
                  :input-props="{ inputmode: 'numeric', 'aria-label': '红包数量' }"
                  :disabled="paying"
                >
                  <template #suffix>个</template>
                </n-input>
              </div>
              <div class="funding-money-input">
                <label for="chat-funding-amount">
                  {{
                    red
                      ? group && !exclusive && envelopeType === 1
                        ? '单个红包金额'
                        : '红包总金额'
                      : '转账金额'
                  }}
                </label>
                <div>
                  <span>¥</span>
                  <n-input
                    id="chat-funding-amount"
                    v-model:value="amount"
                    placeholder="0.00"
                    :bordered="false"
                    :input-props="{ inputmode: 'decimal', 'aria-label': '人民币金额' }"
                    :disabled="paying"
                    @keyup.enter="prepare"
                  />
                </div>
              </div>
              <div class="funding-field">
                <label>
                  {{ red ? '祝福语' : '转账说明' }}
                  <small>选填</small>
                </label>
                <n-input
                  v-model:value="remark"
                  :placeholder="red ? '恭喜发财，大吉大利' : '添加转账说明（选填）'"
                  :maxlength="128"
                  :disabled="paying"
                />
              </div>
            </div>
            <div class="funding-payment-summary">
              <div>
                <span>{{ red ? '红包总金额' : '转账金额' }}</span>
                <strong>
                  <small>¥</small>
                  {{ previewTotal }}
                </strong>
              </div>
              <p>
                {{
                  walletLoading
                    ? '正在读取可用余额…'
                    : wallet
                      ? `可用余额 ¥${formatCny(wallet.wallet.balance)}`
                      : '暂未读取到钱包余额'
                }}
              </p>
            </div>
            <p class="funding-validity">
              {{
                red
                  ? exclusive
                    ? '专属红包，仅指定成员可以领取'
                    : group
                      ? '群红包，每人最多领取一份'
                      : '单人红包'
                  : '指定收款人确认后到账'
              }}
              · 到期未领取将原路退回
            </p>
            <n-button block class="funding-submit" :disabled="busy || !wallet" @click="prepare">
              {{
                walletLoading
                  ? '正在读取钱包…'
                  : !wallet
                    ? '请先重试读取钱包'
                    : !wallet.has_pay_password
                      ? '先设置支付密码'
                      : red
                        ? '塞钱进红包'
                        : '下一步'
              }}
            </n-button>
          </template>
          <template v-else>
            <div class="funding-confirm-amount">
              <small>
                {{ red ? '红包总金额' : '转账金额' }}
              </small>
              <strong>¥{{ money }}</strong>
              <p v-if="remark">{{ remark }}</p>
            </div>
            <div class="funding-payment-source">
              <ShieldCheck :size="19" />
              <div>
                <b>余额支付</b>
                <small>可用余额 ¥{{ formatCny(wallet?.wallet.balance) }}</small>
              </div>
              <ChevronRight :size="16" />
            </div>
            <label class="funding-password-label">支付密码</label>
            <n-input
              v-model:value="password"
              type="password"
              placeholder="请输入6位支付密码"
              :maxlength="6"
              :disabled="busy"
              :input-props="{ inputmode: 'numeric', autocomplete: 'off' }"
              @keyup.enter="pay"
            />
            <n-button block class="funding-submit" :loading="busy" :disabled="!wallet" @click="pay">
              {{ pending ? '按原请求重试' : '确认支付' }}
            </n-button>
            <n-button v-if="pending" block text :disabled="busy" @click="checkResult">
              查询原交易结果
            </n-button>
          </template>
        </template>
        <p class="funding-test-caption">Chatly 测试资金 · 仅用于体验</p>
      </div>
    </div>
  </n-modal>
</template>
<style scoped>
.funding-compose {
  width: min(448px, calc(100vw - 28px));
  --funding-accent: var(--funding-transfer);
  --funding-accent-hover: var(--funding-transfer-hover);
  --funding-soft: var(--funding-transfer-soft);
}
.funding-compose.is-red {
  --funding-accent: var(--funding-red);
  --funding-accent-hover: var(--funding-red-hover);
  --funding-soft: var(--funding-red-soft);
}
.funding-compose-header {
  height: 64px;
  background: linear-gradient(110deg, var(--funding-soft), var(--surface));
  color: var(--funding-accent);
  border-bottom: 1px solid var(--border);
}
.funding-icon-button {
  border: 0;
  background: transparent;
  display: grid;
  place-items: center;
  min-width: 36px;
  min-height: 36px;
  padding: 6px;
  color: inherit;
}
.funding-brand {
  display: grid;
  place-items: center;
  width: 32px;
  height: 32px;
  border-radius: 10px;
  background: #ffffffc9;
}
.funding-compose-body {
  padding: var(--dialog-padding);
  max-height: calc(90dvh - 64px);
  overflow-y: auto;
}
.funding-recipient {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 12px;
  margin: 6px 0 28px;
}
.funding-recipient span {
  font-size: 12px;
  color: var(--text-muted);
}
.funding-recipient h2 {
  font-size: 19px;
  margin: 4px 0;
  font-weight: 650;
}
.funding-recipient-summary {
  justify-content: flex-start;
  margin: 0 0 22px;
  padding: 0 2px;
}
.funding-recipient-summary > div {
  min-width: 0;
}
.funding-recipient-summary h2 {
  font-size: 16px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.funding-recipient p {
  color: var(--text-secondary);
  font-size: 13px;
  line-height: 1.7;
}
.funding-edit-fields {
  display: grid;
  gap: 16px;
}
.funding-field > label {
  display: block;
  margin-bottom: 8px;
  font-size: 12px;
  color: var(--text-secondary);
  font-weight: 550;
}
.funding-field > label small {
  float: right;
  font-weight: 400;
  color: var(--text-muted);
}
.funding-edit-fields :deep(.n-input),
.funding-edit-fields :deep(.n-base-selection) {
  --n-height: 40px;
  --n-border-radius: 10px;
}
.funding-money-input {
  padding: 12px 16px;
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 14px;
  transition:
    border-color 150ms,
    box-shadow 150ms;
}
.funding-money-input:focus-within {
  border-color: var(--funding-accent);
  box-shadow: 0 0 0 3px var(--funding-soft);
}
.funding-money-input label {
  font-size: 13px;
  color: var(--text-secondary);
}
.funding-money-input > div {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 4px;
}
.funding-money-input > div > span {
  font-size: 22px;
  color: var(--text);
}
.funding-money-input :deep(.n-input) {
  background: transparent;
  font-size: 28px;
  font-weight: 650;
  --n-color: transparent !important;
}
.funding-money-input :deep(.n-input__input-el) {
  height: 38px;
  line-height: 38px;
}
.funding-payment-summary {
  padding: 18px 0 0;
  margin-top: 18px;
  border-top: 1px solid var(--border);
}
.funding-payment-summary > div {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
}
.funding-payment-summary span {
  color: var(--text-secondary);
  font-size: 13px;
}
.funding-payment-summary strong {
  font-size: 28px;
  font-weight: 650;
  color: var(--funding-accent);
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.funding-payment-summary strong small {
  font-size: 17px;
  margin-right: 4px;
}
.funding-payment-summary p {
  text-align: right;
  font-size: 12px;
  color: var(--text-muted);
  margin: 4px 0 0;
}
.funding-validity {
  font-size: 12px;
  text-align: center;
  color: var(--text-muted);
  margin: 14px 0 0;
}
.funding-submit {
  margin-top: 18px;
  height: 44px;
  font-weight: 600;
  --n-color: var(--funding-accent) !important;
  --n-color-hover: var(--funding-accent-hover) !important;
  --n-color-pressed: var(--funding-accent-hover) !important;
  --n-text-color: var(--surface) !important;
  --n-text-color-hover: var(--surface) !important;
  --n-text-color-pressed: var(--surface) !important;
  --n-border: none !important;
  --n-border-hover: none !important;
  --n-border-pressed: none !important;
  border-radius: var(--radius-control);
}
.funding-confirm-amount {
  text-align: center;
  margin: 28px 0;
}
.funding-confirm-amount small {
  display: block;
  color: var(--text-muted);
  font-size: 12px;
}
.funding-confirm-amount strong {
  font-size: 42px;
  display: block;
  letter-spacing: -1.5px;
  margin-top: 8px;
  font-weight: 650;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.funding-confirm-amount p {
  font-size: 13px;
  color: var(--text-muted);
  margin-top: 12px;
}
.funding-payment-source {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 16px 0;
  border-top: 1px solid var(--border);
  border-bottom: 1px solid var(--border);
  margin-bottom: 20px;
  color: var(--text-secondary);
}
.funding-payment-source > div {
  flex: 1;
}
.funding-payment-source b,
.funding-payment-source small {
  display: block;
}
.funding-payment-source b {
  font-size: 13px;
  color: var(--text);
}
.funding-payment-source small {
  font-size: 12px;
  margin-top: 4px;
}
.funding-password-label {
  display: block;
  font-size: 12px;
  color: var(--text-secondary);
  margin-bottom: 8px;
}
.funding-test-caption {
  font-size: 11px;
  color: var(--text-muted);
  text-align: center;
  margin: 22px 0 0;
}
.funding-success {
  flex-direction: column;
  text-align: center;
}
.funding-success-icon {
  background: var(--funding-soft);
  color: var(--funding-accent) !important;
  border-radius: 50%;
  width: 60px;
  height: 60px;
  display: grid;
  place-items: center;
}
.funding-compose-body :deep(.n-alert) {
  margin-bottom: 18px;
}
.funding-compose-body > .n-button + .n-button {
  margin-top: 12px;
}
</style>
