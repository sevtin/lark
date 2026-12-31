<script setup lang="ts">
import { computed } from 'vue'
import type { dto_red } from '../api/contracts'
import { formatCny } from '../models/funding'
import { timeLabel } from '../models/chat'
import { chat } from '../stores/chat'
import Avatar from './Avatar.vue'
const props = defineProps<{ envelope: dto_red.EnvelopeView; claims: dto_red.ClaimView[] }>()
const claimedCount = computed(
  () => props.envelope.total_count - props.envelope.remaining_count - props.envelope.refunded_count,
)
const claimedAmount = computed(() =>
  String(
    BigInt(props.envelope.total_amount) -
      BigInt(props.envelope.remaining_amount) -
      BigInt(props.envelope.refunded_amount),
  ),
)
</script>
<template>
  <section class="packet-claims" aria-label="红包领取明细">
    <header>
      <b>已领取 {{ claimedCount }}/{{ envelope.total_count }} 个</b>
      <span>共 {{ formatCny(claimedAmount) }}/{{ formatCny(envelope.total_amount) }} 元</span>
    </header>
    <div class="packet-claim-list">
      <div v-for="claim in claims" :key="claim.claim_id" class="packet-claim-row">
        <Avatar
          :name="claim.receiver_name || claim.receiver_uid"
          :src="claim.receiver_avatar"
          :size="40"
        />
        <div class="packet-claim-person">
          <b>
            {{ claim.receiver_name || claim.receiver_uid }}
            <small v-if="claim.receiver_uid === chat.uid">我</small>
          </b>
          <time :datetime="new Date(claim.claimed_ts).toISOString()">
            {{ timeLabel(claim.claimed_ts, true) }}
          </time>
        </div>
        <strong>
          {{ formatCny(claim.amount) }}
          <small>元</small>
        </strong>
      </div>
      <p v-if="!claims.length" class="packet-claims-empty">还没有人领取红包</p>
    </div>
    <p v-if="claims.length < claimedCount" class="packet-claims-scope">
      仅展示你有权查看的领取明细
    </p>
  </section>
</template>
<style scoped>
.packet-claims {
  margin: 18px calc(-1 * var(--dialog-padding)) 0;
  background: var(--surface);
  border-top: 8px solid var(--surface-muted);
  text-align: left;
  color: var(--text);
}
.packet-claims > header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  padding: 17px 22px 15px;
  border-bottom: 1px solid var(--border);
}
.packet-claims > header b {
  font-size: 12px;
  font-weight: 500;
  color: var(--text-secondary);
}
.packet-claims > header span {
  font-size: 11px;
  color: var(--text-muted);
  text-align: right;
}
.packet-claim-list {
  max-height: 280px;
  overflow-y: auto;
}
.packet-claim-row {
  display: flex;
  align-items: center;
  gap: 11px;
  padding: 15px 22px;
}
.packet-claim-row + .packet-claim-row {
  border-top: 1px solid var(--border);
}
.packet-claim-person {
  min-width: 0;
  flex: 1;
}
.packet-claim-person > b {
  display: block;
  font-size: 14px;
  font-weight: 500;
  overflow-wrap: anywhere;
}
.packet-claim-person > b small {
  margin-left: 6px;
  color: var(--accent);
  font-size: 10px;
  font-weight: 400;
}
.packet-claim-person time {
  display: block;
  font-size: 11px;
  color: var(--text-muted);
  margin-top: 5px;
}
.packet-claim-row > strong {
  font-size: 17px;
  font-weight: 550;
  font-variant-numeric: tabular-nums;
  text-align: right;
  max-width: 45%;
  overflow-wrap: anywhere;
}
.packet-claim-row > strong small {
  font-size: 11px;
  font-weight: 400;
  margin-left: 3px;
}
.packet-claims-empty {
  font-size: 12px;
  color: var(--text-muted);
  text-align: center;
  margin: 0;
  padding: 35px 16px;
}
.packet-claims-scope {
  color: var(--text-muted);
  font-size: 10px;
  text-align: center;
  padding: 10px 16px;
  margin: 0;
}
</style>
