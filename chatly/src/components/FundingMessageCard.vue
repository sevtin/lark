<script setup lang="ts">
import { computed } from 'vue'
import { Gift, ArrowLeftRight, Check, RotateCcw, ChevronRight } from '@lucide/vue'
import { bodyOf, type Message } from '../models/chat'
import { formatCny, openFunding } from '../models/funding'
import { chat } from '../stores/chat'
const props = defineProps<{ message: Message }>()
const body = computed(() => bodyOf(props.message))
const red = computed(() => props.message.msg_type <= 14)
const paid = computed(() => props.message.msg_type === 12 || props.message.msg_type === 15)
const returned = computed(() => props.message.msg_type === 14 || props.message.msg_type === 17)
const exclusive = computed(() => red.value && body.value.receiver_type === 3)
const mine = computed(() => body.value.sender_uid === chat.uid)
const money = computed(() => body.value.amount || body.value.refunded_amount)
const heading = computed(() => {
  if (props.message.msg_type === 12) return body.value.wishing || '恭喜发财，大吉大利'
  if (props.message.msg_type === 15) return `¥${formatCny(String(money.value))}`
  if (returned.value) return red.value ? '红包已退回' : '转账已退回'
  return red.value ? '红包已领取' : '转账已收款'
})
const subtitle = computed(() => {
  if (!paid.value)
    return returned.value
      ? '款项已原路退回余额'
      : `¥${formatCny(String(money.value))} · 已存入收款人余额`
  if (red.value)
    return exclusive.value
      ? props.message.receiver_uid === chat.uid
        ? '给你的专属红包'
        : '专属红包 · 仅指定成员可领取'
      : mine.value
        ? '你发出的红包'
        : '领取红包，送来一份心意'
  return body.value.remark || (mine.value ? '你发起了一笔转账' : '请确认收款')
})
function inspect() {
  const id = red.value ? body.value.envelope_id : body.value.transfer_id
  if (id) openFunding(red.value ? 'envelope' : 'transfer', String(id))
}
</script>
<template>
  <button
    class="funding-message-card"
    :class="{ 'is-red': red, 'is-transfer': !red, 'is-settled': !paid }"
    :aria-label="`${heading}，查看${red ? '红包' : '转账'}详情`"
    @click="inspect"
  >
    <div class="funding-message-main">
      <span class="funding-message-symbol">
        <RotateCcw v-if="returned" :size="27" :stroke-width="1.5" />
        <Check v-else-if="!paid" :size="28" :stroke-width="1.5" />
        <Gift v-else-if="red" :size="31" :stroke-width="1.4" />
        <ArrowLeftRight v-else :size="30" :stroke-width="1.4" />
      </span>
      <span class="funding-message-copy">
        <b>{{ heading }}</b>
        <span>{{ subtitle }}</span>
      </span>
    </div>
    <span class="funding-message-footer">
      <span>{{ red ? (exclusive ? 'Chatly 专属红包' : 'Chatly 红包') : 'Chatly 转账' }}</span>
      <span>
        查看详情
        <ChevronRight :size="12" />
      </span>
    </span>
  </button>
</template>
<style scoped>
.funding-message-card {
  display: block;
  width: 280px;
  max-width: 100%;
  border: 0;
  border-radius: 11px;
  text-align: left;
  padding: 0;
  overflow: hidden;
  background: var(--funding-transfer);
  color: var(--inverse-text);
  box-shadow: 0 3px 10px #8f5b1410;
  font: inherit;
  cursor: pointer;
}
.funding-message-main {
  display: flex;
  align-items: center;
  gap: 13px;
  min-height: 104px;
  padding: 21px 18px;
  background: var(--funding-transfer);
}
.funding-message-card.is-red .funding-message-main {
  background: var(--funding-red);
}
.funding-message-symbol {
  display: grid;
  place-items: center;
  flex-shrink: 0;
  width: 45px;
  height: 48px;
  border: 1px solid #ffffff6b;
  border-radius: 13px;
  color: var(--inverse-text);
}
.funding-message-copy {
  display: block;
  min-width: 0;
}
.funding-message-copy > b {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  font-size: 16px;
  font-weight: 550;
  line-height: 1.5;
  overflow-wrap: anywhere;
}
.is-transfer:not(.is-settled) .funding-message-copy > b {
  font-size: 27px;
  line-height: 1.2;
  letter-spacing: -0.5px;
  font-variant-numeric: tabular-nums;
}
.funding-message-copy > span {
  display: block;
  margin-top: 7px;
  font-size: 11px;
  line-height: 1.6;
  color: var(--inverse-text);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.funding-message-footer {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 7px 12px;
  background: var(--surface-subtle);
  color: var(--text-secondary);
  font-size: 10px;
  line-height: 1.4;
}
.is-red .funding-message-footer {
  background: var(--surface-subtle);
  color: var(--text-secondary);
}
.funding-message-footer > span:last-child {
  display: flex;
  align-items: center;
  gap: 3px;
  font-size: 9px;
}
.is-settled .funding-message-main {
  background: var(--funding-transfer-soft);
  color: var(--funding-transfer-hover);
}
.is-settled.is-red .funding-message-main {
  background: var(--funding-red-soft);
  color: var(--funding-red-hover);
}
.is-settled .funding-message-symbol {
  border-color: currentColor;
  color: inherit;
  opacity: 0.7;
}
.is-settled .funding-message-copy > span {
  color: inherit;
  opacity: 0.8;
}
.funding-message-card:hover {
  filter: brightness(1.025);
}
.funding-message-card:focus-visible {
  outline: 3px solid var(--focus-ring);
  outline-offset: 3px;
}
</style>
