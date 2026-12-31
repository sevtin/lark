<script setup lang="ts">
import { ref, watch } from 'vue'
import { NButton, NAlert } from 'naive-ui'
import { resourceUrl } from '../api/app-config'

const props = defineProps<{ modelValue?: string | File; disabled?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [value: string | File] }>()
const maxAvatarBytes = 5 * 1024 * 1024
const input = ref<HTMLInputElement>()
const preview = ref('')
const error = ref('')
watch(
  () => (typeof props.modelValue === 'string' ? resourceUrl(props.modelValue) : props.modelValue),
  (value, _old, onCleanup) => {
    error.value = ''
    if (value instanceof File) {
      const url = URL.createObjectURL(value)
      preview.value = url
      onCleanup(() => URL.revokeObjectURL(url))
    } else preview.value = value || ''
  },
  { immediate: true },
)
function choose(event: Event) {
  const target = event.target as HTMLInputElement
  const file = target.files?.[0]
  target.value = ''
  if (!file || props.disabled) return
  if (file.size > maxAvatarBytes) {
    error.value = '头像不能超过 5 MiB'
    return
  }
  error.value = ''
  emit('update:modelValue', file)
}
</script>
<template>
  <div class="avatar-picker">
    <div class="avatar-picker-controls">
      <img v-if="preview" :src="preview" alt="群头像预览" class="avatar-preview" />
      <div class="avatar-picker-buttons">
        <input
          ref="input"
          type="file"
          accept="image/jpeg,image/png,image/gif"
          aria-label="选择群头像"
          :disabled="disabled"
          hidden
          @change="choose"
        />
        <n-button secondary :disabled="disabled" @click="input?.click()">
          {{ preview ? '更换图片' : '选择图片' }}
        </n-button>
        <n-button
          v-if="modelValue"
          quaternary
          :disabled="disabled"
          @click="emit('update:modelValue', '')"
        >
          移除头像
        </n-button>
        <small class="muted">支持 JPG、PNG、GIF，最大 5 MiB，保存时上传。</small>
      </div>
    </div>
    <n-alert v-if="error" type="error">{{ error }}</n-alert>
  </div>
</template>
<style scoped>
.avatar-picker {
  width: 100%;
}
.avatar-picker-controls {
  display: flex;
  gap: 12px;
  align-items: center;
}
.avatar-preview {
  width: 64px;
  height: 64px;
  border-radius: 14px;
  object-fit: cover;
}
.avatar-picker-buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
.avatar-picker-buttons small {
  flex-basis: 100%;
}
</style>
