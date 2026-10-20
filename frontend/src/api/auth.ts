import { http } from './client'
import type { AuthResult, AuthUser, LoginPayload, RegisterPayload } from '@/types'

export const authApi = {
  register: (payload: RegisterPayload) => http.post<AuthResult>('/auth/register', payload),
  login: (payload: LoginPayload) => http.post<AuthResult>('/auth/login', payload),
  me: () => http.get<AuthUser>('/auth/me'),
}
