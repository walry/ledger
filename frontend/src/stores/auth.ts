import { defineStore } from 'pinia'
import { computed, ref } from 'vue'

import { authApi } from '@/api/auth'
import type { AuthResult, AuthUser, LoginPayload, RegisterPayload } from '@/types'
import { clearAuth, getStoredUser, getToken, saveAuth, saveUser } from '@/utils/auth'

/** 登录态：令牌持久化到 localStorage，刷新页面后保持登录。 */
export const useAuthStore = defineStore('auth', () => {
  const token = ref(getToken())
  const user = ref<AuthUser | null>(getStoredUser())

  const isAuthenticated = computed(() => token.value !== '')
  const displayName = computed(() => user.value?.DisplayName || user.value?.Username || '用户')

  function apply(res: AuthResult) {
    token.value = res.token
    user.value = res.user
    saveAuth(res.token, res.user)
  }

  async function login(payload: LoginPayload): Promise<void> {
    apply(await authApi.login(payload))
  }

  async function register(payload: RegisterPayload): Promise<void> {
    apply(await authApi.register(payload))
  }

  async function fetchMe(): Promise<void> {
    const me = await authApi.me()
    user.value = me
    saveUser(me)
  }

  function logout(): void {
    token.value = ''
    user.value = null
    clearAuth()
  }

  return { token, user, isAuthenticated, displayName, login, register, fetchMe, logout }
})
