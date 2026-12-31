<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { NModal, NAlert, NButton, NPopconfirm } from 'naive-ui'
import { api } from '../api/client'
import Avatar from './Avatar.vue'
import RedEnvelopeClaims from './RedEnvelopeClaims.vue'
import type { dto_wallet, pb_red } from '../api/contracts'
import { chat } from '../stores/chat'
import { X, Gift, ArrowLeftRight, Check, RotateCcw, Clock, ChevronRight } from '@lucide/vue'
import { timeLabel } from '../models/chat'
import {
  fundingDetail,
  fundingChanged,
  formatCny,
  transferStatuses,
  envelopeStatuses,
} from '../models/funding'
const popoverHost = ref<HTMLElement | null>(null)
const transfer = ref<dto_wallet.TransferView | null>(null),
  envelope = ref<pb_red.EnvelopeData | null>(null),
  error = ref(''),
  busy = ref(false)
const emit = defineEmits<{ wallet: [] }>()
const red = computed(() => fundingDetail.kind === 'envelope')
const envelopeMine = computed(() => envelope.value?.envelope.sender_uid === chat.uid)
const claimDetailsOpen = ref(false)
watch(
  () => [fundingDetail.open, fundingDetail.id, fundingDetail.kind],
  () => {
    claimDetailsOpen.value = false
  },
)
const canOpen = computed(() => !!envelope.value?.can_claim)
const envelopeExpired = computed(
  () =>
    !!envelope.value &&
    envelope.value.envelope.status === 1 &&
    envelope.value.server_ts >= envelope.value.envelope.expires_ts,
)
const senderName = computed(() => {
  const row = envelope.value?.envelope || transfer.value
  if (!row) return '好友'
  if (envelope.value?.sender_name) return envelope.value.sender_name
  if (row.sender_uid === chat.uid) return chat.profile?.nickname || '我'
  const conversation = chat.conversations.find((item) => item.conversation.conv_id === row.conv_id)
  if (conversation?.conversation.conv_type === 1 && conversation.title) return conversation.title
  return chat.profiles[row.sender_uid]?.nickname || row.sender_uid
})
function showWallet() {
  fundingDetail.open = false
  emit('wallet')
}
let generation = 0
async function load() {
  const token = ++generation,
    owner = chat.uid,
    id = fundingDetail.id,
    kind = fundingDetail.kind
  transfer.value = null
  envelope.value = null
  error.value = ''
  if (!fundingDetail.open || !owner) return
  busy.value = true
  try {
    if (kind === 'transfer') {
      const result = await api.call('api/wallet/transfer_detail', { transfer_id: id })
      if (token === generation && owner === chat.uid) transfer.value = result
    } else {
      const result = await api.call('api/red/detail', { envelope_id: id })
      if (token === generation && owner === chat.uid) envelope.value = result
    }
  } catch (e) {
    if (token === generation && owner === chat.uid) error.value = (e as Error).message
  } finally {
    if (token === generation && owner === chat.uid) busy.value = false
  }
}
watch(
  () => [fundingDetail.open, fundingDetail.id, fundingDetail.kind, fundingChanged.value],
  () => {
    void load()
  },
)
watch(
  () => chat.uid,
  () => {
    generation++
    fundingDetail.open = false
    transfer.value = null
    envelope.value = null
    error.value = ''
    busy.value = false
  },
  { immediate: true },
)
async function act(action: 'receive' | 'return' | 'claim') {
  if (busy.value) return
  const owner = chat.uid,
    id = fundingDetail.id,
    token = generation
  busy.value = true
  error.value = ''
  try {
    if (action === 'claim') await api.call('api/red/claim', { envelope_id: id })
    else if (action === 'receive')
      await api.call('api/wallet/receive_transfer', { transfer_id: id })
    else await api.call('api/wallet/return_transfer', { transfer_id: id })
    if (owner === chat.uid && token === generation) fundingChanged.value++
  } catch (e) {
    if (owner === chat.uid && token === generation)
      error.value = `${(e as Error).message}。请刷新原业务确认结果。`
  } finally {
    if (owner === chat.uid && token === generation) busy.value = false
  }
}
</script>
<template>
  <n-modal :show="fundingDetail.open" @update:show="fundingDetail.open = $event">
    <div ref="popoverHost" class="ui-dialog-host">
      <div
        class="funding-detail ui-dialog"
        :class="{ 'is-red': red, 'is-opening': canOpen && !claimDetailsOpen }"
        role="dialog"
        :aria-label="red ? '红包详情' : '转账详情'"
      >
        <header class="ui-dialog-header">
          <span>
            <Gift v-if="red" :size="18" />
            <ArrowLeftRight v-else :size="18" />
            {{ red ? '红包详情' : '转账详情' }}
          </span>
          <button
            class="ui-dialog-close"
            aria-label="关闭资金详情"
            @click="fundingDetail.open = false"
          >
            <X :size="20" />
          </button>
        </header>
        <div class="funding-detail-body">
          <n-alert v-if="error" type="warning" :bordered="false">{{ error }}</n-alert>
          <template v-if="red && envelope">
            <div class="packet-sender">
              <div class="packet-sender-identity">
                <Avatar :name="senderName" :src="envelope.sender_avatar" :size="36" />
                <p>{{ senderName }}{{ envelopeMine ? '发出的' : '的' }}红包</p>
              </div>
              <h2>{{ envelope.envelope.wishing || '恭喜发财，大吉大利' }}</h2>
            </div>
            <template v-if="canOpen && !claimDetailsOpen">
              <button
                class="packet-open"
                :disabled="busy"
                aria-label="拆开红包"
                @click="act('claim')"
              >
                {{ busy ? '…' : '開' }}
              </button>
              <p class="packet-open-note">一份心意，点开收下</p>
              <button
                v-if="envelope.conv_type === 2"
                class="packet-peek"
                @click="claimDetailsOpen = true"
              >
                看看大家的手气
                <ChevronRight :size="13" />
              </button>
            </template>
            <template v-else-if="envelope.my_claim">
              <div class="detail-money">
                <strong>{{ formatCny(envelope.my_claim.amount) }}</strong>
                <span>元</span>
              </div>
              <button class="detail-wallet-link" @click="showWallet">
                已存入余额
                <ChevronRight :size="14" />
              </button>
            </template>
            <template v-else>
              <div class="detail-money">
                <small>红包金额</small>
                <strong>{{ formatCny(envelope.envelope.total_amount) }}</strong>
                <span>元</span>
              </div>
              <p class="detail-status">
                {{
                  envelopeExpired
                    ? '红包已过期，退回处理中'
                    : envelopeStatuses[envelope.envelope.status]
                }}
              </p>
            </template>
            <p v-if="envelope.envelope.status === 4" class="detail-status">
              ¥{{ formatCny(envelope.envelope.refunded_amount) }} 已原路退回
            </p>
            <p v-else-if="envelope.envelope.status === 3 || envelopeExpired" class="detail-subtle">
              未领取金额将在退回完成后存入原付款人余额
            </p>
            <p v-else-if="envelopeMine && envelope.envelope.status === 1" class="detail-subtle">
              {{
                envelope.conv_type === 2
                  ? '等待群成员领取，到期未领取将原路退回'
                  : '等待对方领取，到期未领取将原路退回'
              }}
            </p>
            <RedEnvelopeClaims
              v-if="envelope.conv_type === 2 && (!canOpen || claimDetailsOpen)"
              :envelope="envelope.envelope"
              :claims="envelope.claims || []"
            />
            <n-button
              v-if="canOpen && claimDetailsOpen"
              block
              class="packet-claim-action"
              :loading="busy"
              @click="act('claim')"
            >
              领取红包
            </n-button>
          </template>
          <template v-else-if="transfer">
            <div class="transfer-state-symbol">
              <Check v-if="transfer.transfer_status === 2" :size="34" />
              <RotateCcw v-else-if="transfer.transfer_status === 4" :size="32" />
              <Clock v-else-if="transfer.return_processing" :size="32" />
              <ArrowLeftRight v-else :size="32" />
            </div>
            <p class="transfer-state-title">
              {{
                transfer.return_processing ? '退回处理中' : transferStatuses[transfer.transfer_status]
              }}
            </p>
            <div class="detail-money">
              <strong>{{ formatCny(transfer.amount) }}</strong>
              <span>元</span>
            </div>
            <p class="detail-subtle">
              {{ transfer.sender_uid === chat.uid ? '你发起的转账' : `来自 ${senderName} 的转账` }}
            </p>
            <p v-if="transfer.remark" class="transfer-remark">{{ transfer.remark }}</p>
            <n-button
              v-if="transfer.can_receive"
              block
              class="detail-primary"
              :loading="busy"
              @click="act('receive')"
            >
              确认收款
            </n-button>
            <n-popconfirm
              v-if="transfer.can_return"
              :to="popoverHost || undefined"
              class="ui-confirm-popover"
              positive-text="确认退还"
              negative-text="取消"
              @positive-click="act('return')"
            >
              <template #trigger>
                <n-button text :disabled="busy" class="transfer-return">退还给原付款人</n-button>
              </template>
              确认将 ¥{{ formatCny(transfer.amount) }} 退回原付款人？
            </n-popconfirm>
            <p v-if="transfer.transfer_status === 2" class="detail-subtle">款项已存入收款人余额</p>
            <p v-else-if="transfer.transfer_status === 4" class="detail-subtle">
              款项已原路退回付款人余额
            </p>
            <p v-else class="detail-subtle">到期未领取将原路退回，请以当前交易结果为准</p>
          </template>
          <p v-else class="detail-subtle">{{ busy ? '正在查询交易…' : '暂无交易详情' }}</p>
          <details class="funding-metadata">
            <summary>交易信息</summary>
            <p>单号：{{ fundingDetail.id }}</p>
            <p v-if="transfer?.created_ts">发起时间：{{ timeLabel(transfer.created_ts, true) }}</p>
            <p v-if="envelope?.envelope.paid_ts">
              发起时间：{{ timeLabel(envelope.envelope.paid_ts, true) }}
            </p>
          </details>
          <n-button text :disabled="busy" class="detail-refresh" @click="load">刷新当前结果</n-button>
        </div>
      </div>
    </div>
  </n-modal>
</template>
<style scoped>
.funding-detail {
  width: min(420px, calc(100vw - 28px));
  --detail-accent: var(--funding-transfer);
}
.funding-detail > header {
  border-bottom: 1px solid var(--border);
  color: var(--text-secondary);
}
.funding-detail > header > span {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
}
.funding-detail-body {
  padding: var(--dialog-padding);
  text-align: center;
  max-height: calc(90dvh - 64px);
  overflow-y: auto;
}
.funding-detail-body > .n-alert {
  margin-bottom: 20px;
  text-align: left;
}
.packet-sender {
  margin: 0 0 12px;
}
.packet-sender p {
  font-size: 12px;
  color: var(--text-secondary);
  margin: 0;
  overflow-wrap: anywhere;
}
.packet-sender h2 {
  font-size: 18px;
  font-weight: 550;
  color: var(--accent-strong);
  line-height: 1.5;
  margin: 12px 0 0;
  overflow-wrap: anywhere;
}
.is-red {
  background: var(--surface-subtle);
  --detail-accent: var(--funding-red);
}
.is-red > header {
  border-bottom-color: var(--border);
  color: var(--text-secondary);
}
.is-opening {
  background: linear-gradient(145deg, #c75449, #b6423e);
}
.is-opening > header {
  color: #f4d8bc;
  border-color: #ffffff17;
}
.is-opening .packet-sender p,
.is-opening .packet-sender h2 {
  color: #f2d3aa;
}
.packet-open {
  border: 1px solid #e1bb84;
  width: 88px;
  height: 88px;
  border-radius: 50%;
  background: #edcea0;
  color: #9f5834;
  box-shadow:
    0 0 0 6px #edcea013,
    0 5px 18px #7d2d1c22;
  margin: 5px auto 20px;
  display: block;
  font-size: 35px;
  font-family: 'Songti SC', serif;
}
.packet-open:disabled {
  opacity: 0.65;
  cursor: wait;
}
.packet-open-note {
  font-size: 12px;
  color: #e7bda3;
  margin-bottom: 36px;
}
.detail-money {
  margin: 20px 0 14px;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.detail-money small {
  display: block;
  font-size: 12px;
  color: var(--text-muted);
  margin-bottom: 14px;
}
.detail-money strong {
  font-size: 45px;
  font-weight: 550;
  letter-spacing: -1.5px;
  color: var(--text);
}
.detail-money > span {
  font-size: 13px;
  margin-left: 8px;
  color: var(--text-muted);
}
.is-red .detail-money strong {
  color: var(--funding-transfer-hover);
}
.detail-wallet-link {
  background: none;
  border: 0;
  color: var(--text-secondary);
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 12px;
  margin-bottom: 6px;
}
.detail-status {
  font-size: 13px;
  color: var(--text-secondary);
}
.detail-subtle {
  font-size: 12px;
  color: var(--text-muted);
  line-height: 1.8;
}
.transfer-state-symbol {
  width: 72px;
  height: 72px;
  border-radius: 50%;
  display: grid;
  place-items: center;
  background: var(--funding-transfer-soft);
  color: var(--funding-transfer);
  margin: 6px auto 18px;
}
.transfer-state-title {
  font-size: 16px;
  color: var(--text-secondary);
}
.transfer-remark {
  padding: 12px;
  border-radius: 8px;
  background: var(--surface-muted);
  color: var(--text-muted);
  font-size: 13px;
  overflow-wrap: anywhere;
}
.detail-primary {
  margin-top: 24px;
  height: 44px;
  border-radius: 9px;
  --n-color: var(--funding-transfer) !important;
  --n-color-hover: var(--funding-transfer-hover) !important;
  --n-text-color: #fff !important;
  --n-text-color-hover: #fff !important;
  --n-border: none !important;
  --n-border-hover: none !important;
}
.transfer-return {
  margin: 17px 0;
}
.funding-metadata {
  border-top: 1px solid var(--border);
  margin-top: 28px;
  padding-top: 16px;
  font-size: 11px;
  color: var(--text-muted);
  text-align: left;
}
.funding-metadata summary {
  cursor: pointer;
}
.funding-metadata p {
  margin: 10px 0;
  overflow-wrap: anywhere;
}
.detail-refresh {
  font-size: 11px !important;
  margin-top: 16px;
  color: var(--text-muted) !important;
}
.is-opening .funding-metadata {
  color: #dfb6a0;
  border-color: #ffffff1a;
}
.is-opening .detail-refresh {
  color: #e1bba5 !important;
}
</style>

<style scoped>
.packet-sender-identity {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 9px;
}
.is-red .funding-detail-body {
  padding-top: 18px;
}
.is-red .detail-money {
  margin: 8px 0;
}
.is-red .detail-money strong {
  font-size: 40px;
}
.is-red .detail-subtle {
  margin: 10px 0 0;
}
.is-red .funding-metadata {
  margin-top: 18px;
}
.packet-peek {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 3px;
  margin-top: 12px;
  color: #e8c8a1;
  background: transparent;
  border: 0;
  font-size: 12px;
  cursor: pointer;
}
.packet-claim-action {
  margin-top: 20px;
  height: 44px;
  --n-color: var(--funding-red) !important;
  --n-color-hover: var(--funding-red-hover) !important;
  --n-text-color: #fff !important;
  --n-text-color-hover: #fff !important;
  --n-border: none !important;
  --n-border-hover: none !important;
}
</style>
