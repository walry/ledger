import axios, { AxiosError, type AxiosRequestConfig, type InternalAxiosRequestConfig } from 'axios'
import { message } from 'ant-design-vue'

import { clearAuth, getToken } from '@/utils/auth'

const baseURL = import.meta.env.VITE_API_BASE || '/api'

const client = axios.create({ baseURL, timeout: 120000 })

client.interceptors.request.use((config: InternalAxiosRequestConfig) => {
  const isForm = config.data instanceof FormData
  if (config.data != null && !isForm && !config.headers['Content-Type']) {
    config.headers['Content-Type'] = 'application/json'
  }
  const token = getToken()
  if (token) {
    config.headers.set('Authorization', `Bearer ${token}`)
  }
  return config
})

// 成功时拆掉 {"data": ...} 外层封装；失败时把 {"error": ...} 转成异常并提示。
client.interceptors.response.use(
  (response) => {
    const body = response.data
    if (body && typeof body === 'object' && 'data' in body) {
      return body.data
    }
    return body
  },
  (error: AxiosError<{ error?: string }>) => {
    const status = error.response?.status
    const hadToken = getToken() !== ''
    // 调用方自行处理错误提示时，跳过拦截器的全局提示，避免重复弹两次
    const skipToast = (error.config as RequestConfig | undefined)?.skipErrorToast === true

    // 令牌失效：清除登录态并回到登录页（登录接口自身的 401 不跳转）。
    if (status === 401 && hadToken) {
      clearAuth()
      if (!window.location.pathname.startsWith('/login')) {
        const redirect = encodeURIComponent(window.location.pathname + window.location.search)
        window.location.assign(`/login?redirect=${redirect}`)
      }
    }

    const text = error.response?.data?.error || error.message || '请求失败'
    if (!(status === 401 && hadToken) && !skipToast) {
      message.error(text)
    }
    return Promise.reject(new Error(text))
  },
)

/** 请求配置：在 axios 配置之外附加「跳过全局错误提示」开关。 */
export interface RequestConfig extends AxiosRequestConfig {
  skipErrorToast?: boolean
}

/** 发起请求：拦截器已拆包，返回值即业务数据。 */
export async function request<T>(config: RequestConfig): Promise<T> {
  const res = await client.request<T>(config)
  return res as unknown as T
}

/** 简化的 HTTP 方法封装，泛型即业务数据类型。 */
export const http = {
  get: <T>(url: string, params?: object) => request<T>({ url, method: 'GET', params }),
  post: <T>(url: string, data?: unknown) => request<T>({ url, method: 'POST', data }),
  put: <T>(url: string, data?: unknown) => request<T>({ url, method: 'PUT', data }),
  del: <T>(url: string, options?: RequestConfig) =>
    request<T>({ ...options, url, method: 'DELETE' }),
  postForm: <T>(url: string, form: FormData) => request<T>({ url, method: 'POST', data: form }),
  /** 下载二进制文件（导出用）。响应拦截器对 Blob 原样返回。 */
  getBlob: (url: string, params?: object) =>
    request<Blob>({ url, method: 'GET', params, responseType: 'blob' }),
}

export { baseURL }
