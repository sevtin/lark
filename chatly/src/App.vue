<script setup lang="ts">
import { ref } from 'vue'
import { loadAppConfig } from './api/app-config'
import {
  NButton,
  NSpin,
  NConfigProvider,
  NMessageProvider,
  NDialogProvider,
  zhCN,
  dateZhCN,
} from 'naive-ui'
import { theme } from './styles/theme'
import Shell from './views/Shell.vue'
import AuthView from './views/AuthView.vue'
import { chat } from './stores/chat'
const ready = ref(false)
const failed = ref(false)
async function start() {
  failed.value = false
  try {
    await loadAppConfig()
    ready.value = true
  } catch {
    failed.value = true
  }
}
void start()
</script>
<template>
  <n-config-provider :theme-overrides="theme" :locale="zhCN" :date-locale="dateZhCN">
    <n-message-provider>
      <n-dialog-provider>
        <div v-if="!ready" class="startup" role="status">
          <template v-if="failed">
            <span>无法获取应用配置，请检查网络连接。</span>
            <n-button type="primary" @click="start">重试</n-button>
          </template>
          <n-spin v-else description="正在连接服务…" />
        </div>
        <Shell v-else-if="chat.authenticated" />
        <AuthView v-else />
      </n-dialog-provider>
    </n-message-provider>
  </n-config-provider>
</template>
<style scoped>
.startup {
  min-height: 100dvh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 16px;
}
</style>
