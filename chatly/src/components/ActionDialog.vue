<script setup lang="ts">
import { contactCardOptions, contactName, type ContactCardCategory } from '../models/contact'
import { computed, onUnmounted, ref, watch } from 'vue'
import {
  NModal,
  NForm,
  NFormItem,
  NInput,
  NInputNumber,
  NSwitch,
  NSelect,
  NRadioGroup,
  NRadioButton,
  NButton,
  NAlert,
  useMessage,
} from 'naive-ui'
import { actionDialog as state, closeAction, submitAction } from '../composables/actions'
import AvatarPicker from './AvatarPicker.vue'
import GroupMemberSelect from './GroupMemberSelect.vue'
import { chat } from '../stores/chat'
const toast = useMessage()
const friendOptions = computed(() =>
  chat.friends.map((friend) => ({
    label: contactName(friend, chat.profiles[friend.friend_uid]),
    value: friend.friend_uid,
  })),
)
const cardCategory = ref<ContactCardCategory>('friend')
const cardOptions = computed(() =>
  contactCardOptions(cardCategory.value, chat.friends, chat.groups, chat.profiles),
)
const cardCategoryTheme = {
  buttonBorderColorActive: 'var(--n-button-border-color)',
  buttonTextColorHover: 'var(--n-button-text-color)',
  buttonBoxShadowFocus: 'inset 0 0 0 1px var(--n-button-border-color)',
}
const cardSelectTheme = {
  peers: {
    InternalSelectMenu: {
      optionColorPending: 'transparent',
      optionColorActive: 'transparent',
      optionColorActivePending: 'transparent',
      optionTextColorPressed: 'var(--n-option-text-color)',
    },
  },
}
watch(
  () => state.action,
  () => {
    cardCategory.value = 'friend'
  },
)
function selectCardCategory(category: ContactCardCategory, key: string) {
  if (cardCategory.value === category) return
  cardCategory.value = category
  state.values[key] = null
}
async function submit() {
  if (await submitAction()) toast.success('操作成功')
}
onUnmounted(() => closeAction())
</script>
<template>
  <n-modal
    :show="state.show"
    @update:show="!$event && closeAction()"
    preset="card"
    :title="state.action?.title"
    style="width: 480px; max-width: calc(100vw - 32px)"
    :mask-closable="!state.busy"
    :close-on-esc="!state.busy"
    :closable="!state.busy"
  >
    <p v-if="state.action?.description" class="muted dialog-description">
      {{ state.action.description }}
    </p>
    <n-alert v-if="state.error" type="error" style="margin-bottom: 16px">{{ state.error }}</n-alert>
    <n-form
      label-placement="top"
      @submit.prevent="submit"
      :show-feedback="false"
      :aria-busy="state.busy"
    >
      <n-form-item
        v-for="f in state.action?.fields"
        :key="f.key"
        :label="f.label"
        :required="f.required"
      >
        <n-switch
          v-if="f.type === 'switch'"
          :disabled="state.busy"
          :value="!!state.values[f.key]"
          @update:value="state.values[f.key] = $event"
        />
        <AvatarPicker
          v-else-if="f.type === 'avatar'"
          v-model="state.values[f.key]"
          :disabled="state.busy"
        />
        <n-input-number
          v-else-if="f.type === 'number'"
          :disabled="state.busy"
          v-model:value="state.values[f.key]"
          style="width: 100%"
        />
        <n-select
          v-else-if="f.type === 'select'"
          :disabled="state.busy"
          v-model:value="state.values[f.key]"
          :options="f.options"
        />
        <div v-else-if="f.type === 'contact_card'" class="contact-card-picker">
          <n-radio-group
            :value="cardCategory"
            :disabled="state.busy"
            :theme-overrides="cardCategoryTheme"
            @update:value="selectCardCategory($event, f.key)"
          >
            <n-radio-button value="friend">好友</n-radio-button>
            <n-radio-button value="group">群聊</n-radio-button>
          </n-radio-group>
          <n-select
            v-model:value="state.values[f.key]"
            :options="cardOptions"
            :disabled="state.busy"
            :theme-overrides="cardSelectTheme"
            filterable
            clearable
            :placeholder="cardCategory === 'friend' ? '搜索并选择好友' : '搜索并选择群聊'"
          />
        </div>
        <GroupMemberSelect
          v-else-if="f.type === 'group_members' && f.convId"
          v-model="state.values[f.key]"
          :conv-id="f.convId"
          :max="f.max"
          :disabled="state.busy"
        />
        <div v-else-if="f.type === 'members'" class="member-field">
          <n-button
            v-if="f.selectAll"
            text
            type="primary"
            class="member-select-all"
            :disabled="state.busy || !friendOptions.length"
            @click="state.values[f.key] = friendOptions.map((friend) => friend.value)"
          >
            全选
          </n-button>
          <n-select
            v-model:value="state.values[f.key]"
            multiple
            filterable
            :disabled="state.busy"
            :options="friendOptions"
            virtual-scroll
            :max-tag-count="3"
            placeholder="搜索并选择好友"
          />
        </div>
        <n-input
          v-else
          v-model:value="state.values[f.key]"
          :type="f.type === 'password' ? 'password' : f.type === 'textarea' ? 'textarea' : 'text'"
          :maxlength="f.max"
          :disabled="state.busy || f.disabled"
          :placeholder="f.placeholder || `输入${f.label}`"
          show-password-on="click"
        />
      </n-form-item>
      <div class="dialog-footer">
        <n-button :disabled="state.busy" @click="closeAction()">取消</n-button>
        <n-button
          :type="state.action?.danger ? 'error' : 'primary'"
          attr-type="submit"
          :loading="state.busy"
        >
          {{ state.action?.submitLabel || '保存' }}
        </n-button>
      </div>
    </n-form>
  </n-modal>
</template>
<style scoped>
.contact-card-picker {
  width: 100%;
  display: grid;
  gap: 12px;
}
</style>
