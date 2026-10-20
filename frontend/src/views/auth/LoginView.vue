<template>
  <div class="auth-page">
    <div class="auth-card">
      <div class="brand">Ledger</div>
      <div class="subtitle">智能财务报告分析</div>

      <a-tabs v-model:activeKey="mode" centered @change="onModeChange">
        <a-tab-pane key="login" tab="登录" />
        <a-tab-pane key="register" tab="注册" />
      </a-tabs>

      <a-form layout="vertical" @submit.prevent="submit">
        <a-form-item
          label="用户名"
          :validate-status="errors.username ? 'error' : undefined"
          :help="errors.username || undefined"
        >
          <a-input
            v-model:value="form.username"
            size="large"
            placeholder="3-32 位字母、数字或 _ . -"
            autocomplete="username"
          />
        </a-form-item>

        <a-form-item v-if="mode === 'register'" label="显示名称（可选）">
          <a-input v-model:value="form.displayName" size="large" placeholder="默认与用户名相同" />
        </a-form-item>

        <a-form-item
          label="密码"
          :validate-status="errors.password ? 'error' : undefined"
          :help="errors.password || undefined"
        >
          <a-input-password
            v-model:value="form.password"
            size="large"
            :placeholder="mode === 'register' ? '至少 8 个字符' : '请输入密码'"
            :autocomplete="mode === 'register' ? 'new-password' : 'current-password'"
          />
        </a-form-item>

        <a-form-item
          v-if="mode === 'register'"
          label="确认密码"
          :validate-status="errors.confirm ? 'error' : undefined"
          :help="errors.confirm || undefined"
        >
          <a-input-password
            v-model:value="form.confirm"
            size="large"
            placeholder="再次输入密码"
            autocomplete="new-password"
          />
        </a-form-item>

        <a-button type="primary" size="large" block :loading="submitting" html-type="submit">
          {{ mode === 'login' ? '登录' : '注册并登录' }}
        </a-button>
      </a-form>

      <div class="switch-hint">
        <template v-if="mode === 'login'">
          还没有账号？<a @click="onModeChange('register')">立即注册</a>
        </template>
        <template v-else>
          已有账号？<a @click="onModeChange('login')">去登录</a>
        </template>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { message } from 'ant-design-vue'
import { reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'

import { useAuthStore } from '@/stores/auth'

type Mode = 'login' | 'register'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()

const mode = ref<Mode>('login')
const submitting = ref(false)
const form = reactive({ username: '', password: '', confirm: '', displayName: '' })
const errors = reactive({ username: '', password: '', confirm: '' })

function clearErrors() {
  errors.username = ''
  errors.password = ''
  errors.confirm = ''
}

function onModeChange(next: string | number) {
  mode.value = next as Mode
  clearErrors()
  form.password = ''
  form.confirm = ''
}

function validate(): boolean {
  clearErrors()
  const username = form.username.trim()
  if (!/^[a-zA-Z0-9_.-]{3,32}$/.test(username)) {
    errors.username = '用户名需为 3-32 位字母、数字或 _ . -'
  }
  if (mode.value === 'login') {
    if (!form.password) errors.password = '请输入密码'
  } else {
    if (form.password.length < 8) {
      errors.password = '密码至少 8 个字符'
    } else if (form.password.length > 72) {
      errors.password = '密码不能超过 72 个字符'
    }
    if (form.confirm !== form.password) {
      errors.confirm = '两次输入的密码不一致'
    }
  }
  return !errors.username && !errors.password && !errors.confirm
}

async function submit() {
  if (submitting.value || !validate()) return
  submitting.value = true
  try {
    if (mode.value === 'login') {
      await auth.login({ username: form.username.trim(), password: form.password })
      message.success('登录成功')
    } else {
      await auth.register({
        username: form.username.trim(),
        password: form.password,
        displayName: form.displayName.trim() || undefined,
      })
      message.success('注册成功')
    }
    const redirect = typeof route.query.redirect === 'string' ? route.query.redirect : '/'
    await router.replace(redirect.startsWith('/') ? redirect : '/')
  } catch {
    // 请求拦截器已统一提示错误。
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.auth-page {
  display: flex;
  align-items: center;
  justify-content: center;
  min-height: 100vh;
  padding: 24px;
  background: linear-gradient(135deg, #0f172a 0%, #1e3a8a 55%, #2563eb 100%);
}

.auth-card {
  width: 100%;
  max-width: 400px;
  padding: 32px;
  border-radius: 12px;
  background: #fff;
  box-shadow: 0 20px 60px rgba(15, 23, 42, 0.35);
}

.brand {
  font-size: 26px;
  font-weight: 700;
  text-align: center;
  letter-spacing: 1px;
}

.subtitle {
  margin: 4px 0 20px;
  color: rgba(0, 0, 0, 0.45);
  text-align: center;
}

.switch-hint {
  margin-top: 16px;
  color: rgba(0, 0, 0, 0.55);
  font-size: 13px;
  text-align: center;
}
</style>
