import { baseURL } from './client'
import { getToken } from '@/utils/auth'
import type { AskPayload, TokenUsage } from '@/types'

export interface StreamToolCall {
  id: string
  name: string
}

export interface StreamToolResult extends StreamToolCall {
  result: string
}

/** 后端推送的报告处理事件 */
export interface ReportEvent {
  type: string
  reportId?: string
  jobId?: string
  jobKind?: string
  status?: string
  error?: string
}

export interface ReportEventHandlers {
  onOpen?: () => void
  onEvent?: (e: ReportEvent) => void
  onError?: (msg: string) => void
}

export interface ReportEventController {
  close: () => void
}

/**
 * 订阅报告处理事件（SSE），用于替代列表/详情页的定时轮询。
 *
 * 与 askStream 一样用 fetch 手工解析：EventSource 无法携带 Authorization 头。
 * 连接意外断开时自动重连（3 秒），调用 close() 后彻底停止。
 */
export function subscribeReportEvents(handlers: ReportEventHandlers): ReportEventController {
  let closed = false
  let controller: AbortController | null = null
  let retryTimer: number | undefined

  const scheduleRetry = () => {
    if (closed || retryTimer) return
    retryTimer = window.setTimeout(() => {
      retryTimer = undefined
      void connect()
    }, 3000)
  }

  async function connect(): Promise<void> {
    if (closed) return
    controller = new AbortController()
    const headers: Record<string, string> = { Accept: 'text/event-stream' }
    const token = getToken()
    if (token) headers.Authorization = `Bearer ${token}`

    try {
      const response = await fetch(`${baseURL}/report-events`, {
        method: 'GET',
        headers,
        signal: controller.signal,
      })
      if (!response.ok || !response.body) {
        handlers.onError?.(`事件流连接失败：HTTP ${response.status}`)
        scheduleRetry()
        return
      }
      handlers.onOpen?.()

      const reader = response.body.getReader()
      const decoder = new TextDecoder()
      let buffer = ''
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        let sep = buffer.indexOf('\n\n')
        while (sep >= 0) {
          const frame = buffer.slice(0, sep)
          buffer = buffer.slice(sep + 2)
          dispatchReportFrame(frame, handlers)
          sep = buffer.indexOf('\n\n')
        }
      }
      // 服务端关闭连接，重连
      if (!closed) scheduleRetry()
    } catch (e) {
      if (closed || isAbort(e)) return
      handlers.onError?.(errorText(e))
      scheduleRetry()
    }
  }

  void connect()

  return {
    close: () => {
      closed = true
      if (retryTimer) {
        window.clearTimeout(retryTimer)
        retryTimer = undefined
      }
      controller?.abort()
    },
  }
}

/** 解析一帧报告事件，心跳注释（: 开头）忽略。 */
function dispatchReportFrame(frame: string, handlers: ReportEventHandlers): void {
  let event = 'message'
  const dataLines: string[] = []
  for (const line of frame.split('\n')) {
    if (line.startsWith(':')) return // 心跳
    if (line.startsWith('event:')) {
      event = line.slice(6).trim()
    } else if (line.startsWith('data:')) {
      dataLines.push(line.slice(5).replace(/^ /, ''))
    }
  }
  if (event !== 'report') return
  const payload = safeParse<ReportEvent>(dataLines.join('\n'))
  if (payload) handlers.onEvent?.(payload)
}

export interface StreamSource {
  index: number
  kbId: string
  documentId: string
  content: string
  score: number
  metadata?: Record<string, string>
}

export interface StreamDone {
  answer: string
  usage?: TokenUsage
  sources?: StreamSource[]
}

export interface StreamHandlers {
  onDelta?: (delta: string) => void
  onToolCall?: (e: StreamToolCall) => void
  onToolResult?: (e: StreamToolResult) => void
  onError?: (msg: string) => void
  onDone?: (e: StreamDone) => void
}

export interface StreamController {
  abort: () => void
}

/**
 * 订阅问答流式接口。
 *
 * 后端 SSE 仅支持 GET（EventSource 无法自定义中止/自定义事件，故用 fetch 手工解析）。
 */
export function askStream(payload: AskPayload, handlers: StreamHandlers): StreamController {
  const controller = new AbortController()
  const params = new URLSearchParams({
    conversationId: payload.conversationId,
    question: payload.question,
  })
  const url = `${baseURL}/qa/ask/stream?${params.toString()}`

  void run(url, controller.signal, handlers)
  return { abort: () => controller.abort() }
}

async function run(url: string, signal: AbortSignal, handlers: StreamHandlers): Promise<void> {
  const headers: Record<string, string> = { Accept: 'text/event-stream' }
  const token = getToken()
  if (token) headers.Authorization = `Bearer ${token}`

  let response: Response
  try {
    response = await fetch(url, {
      method: 'GET',
      headers,
      signal,
    })
  } catch (e) {
    if (!isAbort(e)) handlers.onError?.(errorText(e))
    return
  }

  if (!response.ok || !response.body) {
    handlers.onError?.(`流式请求失败：HTTP ${response.status}`)
    return
  }

  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''

  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })

      let sep = buffer.indexOf('\n\n')
      while (sep >= 0) {
        const frame = buffer.slice(0, sep)
        buffer = buffer.slice(sep + 2)
        if (dispatch(frame, handlers)) {
          await reader.cancel()
          return
        }
        sep = buffer.indexOf('\n\n')
      }
    }
  } catch (e) {
    if (!isAbort(e)) handlers.onError?.(errorText(e))
  }
}

/** 解析一帧 SSE，返回 true 表示流应结束。 */
function dispatch(frame: string, handlers: StreamHandlers): boolean {
  let event = 'message'
  const dataLines: string[] = []
  for (const line of frame.split('\n')) {
    if (line.startsWith(':')) continue // 心跳注释
    if (line.startsWith('event:')) {
      event = line.slice(6).trim()
    } else if (line.startsWith('data:')) {
      dataLines.push(line.slice(5).replace(/^ /, ''))
    }
  }
  const data = dataLines.join('\n')
  if (data === '') return false

  switch (event) {
    case 'message': {
      const payload = safeParse<{ delta?: string }>(data)
      if (payload) handlers.onDelta?.(payload.delta ?? '')
      return false
    }
    case 'tool_call': {
      const payload = safeParse<StreamToolCall>(data)
      if (payload) handlers.onToolCall?.({ id: payload.id, name: payload.name })
      return false
    }
    case 'tool_result': {
      const payload = safeParse<StreamToolResult>(data)
      if (payload) handlers.onToolResult?.({ id: payload.id, name: payload.name, result: payload.result })
      return false
    }
    case 'error': {
      const payload = safeParse<{ error?: string }>(data)
      handlers.onError?.(payload?.error ?? '未知错误')
      return false
    }
    case 'done': {
      if (data === '[DONE]') {
        handlers.onDone?.({ answer: '' })
        return true
      }
      const payload = safeParse<StreamDone>(data)
      handlers.onDone?.({ answer: payload?.answer ?? '', usage: payload?.usage, sources: payload?.sources ?? [] })
      return true
    }
    default:
      return false
  }
}

function safeParse<T>(raw: string): T | null {
  try {
    return JSON.parse(raw) as T
  } catch {
    return null
  }
}

function isAbort(e: unknown): boolean {
  return e instanceof DOMException && e.name === 'AbortError'
}

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e)
}
