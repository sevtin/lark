<script setup lang="ts">
import { computed, ref, onUnmounted } from 'vue'
import { NButton, NInput, NForm, NFormItem, NSelect, NAlert, useMessage } from 'naive-ui'
import { Smartphone, UserRound, ShieldCheck, ArrowLeft, ArrowRight, LockKeyhole } from '@lucide/vue'
import { api } from '../api/client'
import { chat } from '../stores/chat'
import { passwordDigest } from '../models/password'
import { loginIdentity, phoneIdentity } from '../models/auth'
import BrandMark from '../components/BrandMark.vue'
const toast = useMessage(),
  mode = ref<'sign_in' | 'sign_up' | 'reset_password'>('sign_in'),
  identity = ref('phone'),
  busy = ref(false),
  error = ref(''),
  cooldown = ref(0)
const form = ref({
  account_id: '',
  phone: '',
  country_code: '+86',
  password: '',
  code: '',
  nickname: '',
})
const title = computed(() =>
  mode.value === 'sign_in'
    ? '很高兴，再次见到你'
    : mode.value === 'sign_up'
      ? '从一句你好开始'
      : '找回你的账户',
)
const timer = setInterval(() => {
  if (cooldown.value > 0) cooldown.value--
}, 1000)
onUnmounted(() => clearInterval(timer))
function phoneValid() {
  return phoneIdentity(form.value.country_code, form.value.phone)
}
async function sendCode() {
  try {
    phoneValid()
    const data = await api.call('open/user/send_code', {
      country_code: form.value.country_code,
      phone: form.value.phone,
      purpose: mode.value === 'sign_up' ? 'sign_up' : 'reset_password',
    })
    cooldown.value = data.retry_after || 60
    toast.success('验证码已发送')
  } catch (e) {
    error.value = (e as Error).message
  }
}
async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const f = form.value
    const password = passwordDigest(f.password)
    const signInIdentity =
      mode.value === 'sign_in'
        ? identity.value === 'phone'
          ? phoneValid()
          : loginIdentity(f.account_id, f.country_code)
        : undefined
    if (mode.value !== 'sign_in') phoneValid()
    if (mode.value === 'reset_password') {
      await api.call('open/user/reset_password', {
        country_code: f.country_code,
        phone: f.phone,
        code: f.code,
        password,
      })
      toast.success('密码已重置，请登录')
      mode.value = 'sign_in'
      f.password = ''
      return
    }
    let device = localStorage.getItem('chatly.device')
    if (!device) {
      device = crypto.randomUUID()
      localStorage.setItem('chatly.device', device)
    }
    const common = {
      password,
      device_id: device,
      platform: 5,
      device_name: 'Chatly Web',
      app_ver: '0.1.0',
    }
    const session =
      mode.value === 'sign_up'
        ? await api.call('open/user/sign_up', {
            ...common,
            country_code: f.country_code,
            phone: f.phone,
            code: f.code,
            nickname: f.nickname,
          })
        : await api.call('open/user/sign_in', {
            ...common,
            ...signInIdentity,
          })
    api.sessions.write(session)
    await chat.start()
  } catch (e) {
    error.value = (e as Error).message
  } finally {
    busy.value = false
  }
}
</script>
<template>
  <div class="auth-page">
    <div class="auth-art">
      <div class="brand">
        <BrandMark />
        Chatly
      </div>
      <div class="auth-copy">
        <h1>
          每一句日常，
          <br />
          都值得
          <span>好好聊。</span>
        </h1>
        <p>与朋友分享生活，和团队碰撞灵感。</p>
      </div>
      <footer>© {{ new Date().getFullYear() }} Chatly</footer>
    </div>
    <main class="auth-main">
      <div class="auth-form">
        <div class="brand">
          <BrandMark />
          Chatly
        </div>
        <h2>{{ title }}</h2>
        <p class="muted">
          {{ mode === 'sign_in' ? '登录你的账户，接着聊吧。' : '与重要的人，保持连接。' }}
        </p>
        <div
          v-if="mode === 'sign_in'"
          class="auth-tabs ui-segmented"
          role="group"
          aria-label="登录方式"
        >
          <button type="button" :aria-pressed="identity === 'phone'" @click="identity = 'phone'">
            <Smartphone :size="17" aria-hidden="true" />
            手机号登录
          </button>
          <button
            type="button"
            :aria-pressed="identity === 'account'"
            @click="identity = 'account'"
          >
            <UserRound :size="17" aria-hidden="true" />
            账号登录
          </button>
        </div>
        <n-alert v-if="error" type="error" closable @close="error = ''" style="margin-bottom: 20px">
          {{ error }}
        </n-alert>
        <n-form @submit.prevent="submit" :show-feedback="false">
          <n-form-item v-if="mode === 'sign_in' && identity === 'account'" label="账号登录">
            <n-input
              v-model:value="form.account_id"
              placeholder="输入账号"
              autocomplete="username"
              size="large"
            />
          </n-form-item>
          <div v-else>
            <n-form-item label="手机号">
              <div class="phone-fields">
                <n-select
                  v-model:value="form.country_code"
                  :options="
                    ['+86', '+81', '+1', '+852', '+886'].map((value) => ({ label: value, value }))
                  "
                  size="large"
                />
                <n-input
                  v-model:value="form.phone"
                  placeholder="输入手机号"
                  autocomplete="tel-national"
                  size="large"
                />
              </div>
            </n-form-item>
            <n-form-item v-if="mode !== 'sign_in'" label="验证码">
              <n-input v-model:value="form.code" placeholder="输入短信验证码" size="large">
                <template #suffix>
                  <n-button text type="primary" :disabled="cooldown > 0" @click="sendCode">
                    {{ cooldown ? `${cooldown} 秒` : '获取验证码' }}
                  </n-button>
                </template>
              </n-input>
            </n-form-item>
          </div>
          <n-form-item v-if="mode === 'sign_up'" label="昵称">
            <n-input
              v-model:value="form.nickname"
              placeholder="希望大家怎么称呼你"
              maxlength="64"
              size="large"
            />
          </n-form-item>
          <n-form-item :label="mode === 'reset_password' ? '新密码' : '密码'">
            <n-input
              v-model:value="form.password"
              type="password"
              show-password-on="click"
              :placeholder="mode === 'sign_in' ? '输入密码' : '8～72 字节密码'"
              :autocomplete="mode === 'sign_in' ? 'current-password' : 'new-password'"
              size="large"
            >
              <template #prefix><LockKeyhole :size="17" aria-hidden="true" /></template>
            </n-input>
          </n-form-item>
          <div v-if="mode === 'sign_in'" class="auth-options">
            <span>
              <ShieldCheck :size="15" />
              安全登录
            </span>
            <n-button
              text
              @click="
                () => {
                  mode = 'reset_password'
                  error = ''
                }
              "
            >
              忘记密码？
            </n-button>
          </div>
          <n-button
            class="auth-submit"
            type="primary"
            attr-type="submit"
            block
            size="large"
            :loading="busy"
          >
            {{ mode === 'sign_in' ? '登录' : mode === 'sign_up' ? '创建账户' : '重置密码' }}
            <ArrowRight :size="18" aria-hidden="true" />
          </n-button>
        </n-form>
        <p class="auth-switch" v-if="mode === 'sign_in'">
          还没有账户？
          <n-button
            text
            type="primary"
            @click="
              () => {
                mode = 'sign_up'
                error = ''
              }
            "
          >
            立即注册
          </n-button>
        </p>
        <n-button
          v-else
          text
          class="auth-back"
          @click="
            () => {
              mode = 'sign_in'
              error = ''
            }
          "
        >
          <template #icon><ArrowLeft :size="16" /></template>
          返回登录
        </n-button>
      </div>
    </main>
  </div>
</template>
