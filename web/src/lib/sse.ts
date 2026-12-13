/**
 * SSE（Server-Sent Events）纯逻辑层：帧解析、fetch 流式订阅与多标签页 BroadcastChannel 共享。
 *
 * 为什么不用 EventSource：服务端 SSE 端点要求 Bearer 鉴权（见业务事实），
 * EventSource 无法带自定义 Header，必须用 fetch 流式 + 手动解析帧。
 *
 * 为什么跨标签页共享单条 SSE（Phase 6.5 D-22）：HTTP/1.1 同源通常仅 6 个并发连接槽，
 * 多开标签页各自长连 /api/v1/events 会挤占原图与列表请求通道；支持 BroadcastChannel 的
 * 浏览器环境由单个 Leader 标签页维持一条 SSE 并向 Follower 广播帧，Leader 关闭/崩溃或
 * 登出/401-403 鉴权失效时自动接棒或同步清理，不支持或异常时平滑回落直连。
 */

import { emitAuthFailed, getAuthHeaders, getToken, subscribeToken } from './api-client'
import {
  EVENTS_PATH,
  SSE_MAX_RECONNECT_DELAY_MS,
  SSE_MIN_RECONNECT_DELAY_MS,
  SSE_RECONNECT_DELAY_MS,
  TOKEN_STORAGE_KEY,
} from './constants'
import { randomUUID } from './uuid'

/** 同源 BroadcastChannel 频道前缀（按事件流 URL 隔离） */
const SSE_CHANNEL_PREFIX = 'qimeng_sse_channel:'
/** 同源 Web Locks 锁名前缀（可用时实现 0ms 原子选主与崩溃交棒） */
const SSE_LOCK_PREFIX = 'qimeng_sse_leader:'
/** 心跳选主（无 navigator.locks 的纯局域网 HTTP 降级路径）：Leader 心跳间隔（ms） */
export const SSE_LEADER_HEARTBEAT_MS = 3000
/** 心跳选主：Follower 判定 Leader 失联的看门狗超时（ms，需 > 2 倍心跳间隔） */
export const SSE_LEADER_TIMEOUT_MS = 8000
/** 心跳选主：启动或故障转移时等待现有 Leader 应答的选举窗口（ms） */
export const SSE_ELECTION_WAIT_MS = 120

/** 一个解析完成的 SSE 帧（WHATWG：event/data 多行 data 拼接，id/retry 可选） */
export interface SSEMessage {
  /** 事件名（服务端用协议主题：scan.progress / library.changed / upload.done / thumbnail.progress） */
  event: string
  /** data 载荷原文（多行 data: 按 \n 拼接还原；JSON 解析由消费方负责） */
  data: string
  /** 服务端事件游标（server/internal/events/sse.go 输出 id: 字段） */
  id?: string
  /** retry: 帧指定的重连延迟（ms），只对下一次断线生效（WHATWG 规范） */
  retry?: number
}

/** 增量 SSE 帧解析器：每个 chunk 喂入，产出完整帧。
 * 为什么做成有状态解析器而非一次 parse：fetch 流式分块边界与帧边界无关——
 * 一个帧可能被拆进两个 chunk，或一个 chunk 含多个帧。
 */
export function createSSEParser(): (chunk: string) => SSEMessage[] {
  let pendingLine = '' // 上一个 chunk 末尾未结束的行
  let frame: { event?: string; dataLines: string[]; id?: string; retry?: number } | null = null

  return (chunk: string): SSEMessage[] => {
    const messages: SSEMessage[] = []
    const lines = (pendingLine + chunk).split('\n')
    // 最后一个"行"可能不完整（没有换行符），留给下一个 chunk 拼接
    pendingLine = lines.pop() ?? ''

    for (const rawLine of lines) {
      // \r 防御：网络层可能带 CRLF（fetch 不保证剥掉，W3C 规范要求按 \r\n 处理）
      const line = rawLine.endsWith('\r') ? rawLine.slice(0, -1) : rawLine

      if (line === '') {
        // 空行 = 帧结束；只有 event/data 都为空才丢弃（纯心跳帧）
        if (frame && (frame.event !== undefined || frame.dataLines.length > 0)) {
          messages.push({
            event: frame.event ?? 'message', // WHATWG：无 event 字段事件名为 message
            data: frame.dataLines.join('\n'),
            ...(frame.id !== undefined ? { id: frame.id } : {}),
            ...(frame.retry !== undefined ? { retry: frame.retry } : {}),
          })
        }
        frame = null
        continue
      }

      // 注释行（服务端未来可能发 ": keepalive" 心跳注释，必须容忍）
      if (line.startsWith(':')) continue

      // WHATWG 字段语法：`field: value`；无冒号按全字段处理（value 为 ''）
      const colon = line.indexOf(':')
      const field = colon === -1 ? line : line.slice(0, colon)
      let value = colon === -1 ? '' : line.slice(colon + 1)
      if (value.startsWith(' ')) value = value.slice(1)

      if (!frame) frame = { dataLines: [] }
      switch (field) {
        case 'event':
          frame.event = value
          break
        case 'data':
          frame.dataLines.push(value)
          break
        case 'id':
          frame.id = value
          break
        case 'retry': {
          const n = Number(value)
          if (Number.isFinite(n) && n > 0) frame.retry = n
          break
        }
        default:
          // 未知字段忽略（WHATWG 要求，向前兼容）
          break
      }
    }
    return messages
  }
}

/** 订阅选项 */
export interface SubscribeSSEOptions {
  url: string
  /** 消息帧回调（topic 分发由调用方做） */
  onMessage: (msg: SSEMessage) => void
  /** 连接建立（HTTP 200 且已开始读取）时回调 */
  onOpen?: () => void
  /** 错误回调（非致命：重连逻辑不受影响；鉴权失败除外） */
  onError?: (error: unknown) => void
}

interface DirectSSEHooks {
  /** 鉴权失败（401/403）前回调，供共享 Leader 在停连同时向 Follower 广播失效 */
  onAuthFailed?: (status: number) => void
}

/** 直连单条 SSE 流（fetch 流式 + 自动重连）；不涉及跨标签协调。 */
function subscribeDirectSSE(options: SubscribeSSEOptions, hooks?: DirectSSEHooks): () => void {
  let cancelled = false
  let controller: AbortController | null = null
  let retryTimer: ReturnType<typeof setTimeout> | null = null
  let reconnectDelay = SSE_RECONNECT_DELAY_MS
  let lastRetry: number | null = null

  const cancel = (): void => {
    cancelled = true
    controller?.abort()
    if (retryTimer !== null) {
      clearTimeout(retryTimer)
      retryTimer = null
    }
  }

  const connect = async (): Promise<void> => {
    controller = new AbortController()
    try {
      // Accept 必须显式声明：不加时防火墙/代理可能缓冲响应而非流式返回
      const response = await fetch(options.url, {
        headers: { ...getAuthHeaders(), Accept: 'text/event-stream' },
        signal: controller.signal,
      })

      if (!response.ok) {
        const status = response.status
        if (status === 401 || status === 403) {
          // SSE 是裸 fetch，不走 api-client 拦截器，交由共享宿主广播或本页直接触发鉴权失效并停止重连
          if (hooks?.onAuthFailed) {
            hooks.onAuthFailed(status)
            return
          }
          emitAuthFailed()
          options.onError?.(new Error(`SSE 鉴权失败（HTTP ${status}）`))
          return
        }
        throw new Error(`SSE HTTP ${status}`)
      }
      if (!response.body) throw new Error('SSE 响应无 body')

      options.onOpen?.()
      const reader = response.body.getReader()
      const decoder = new TextDecoder()
      const parse = createSSEParser()

      for (;;) {
        const { done, value } = await reader.read()
        if (done) break // 服务端主动关流：走重连
        const messages = parse(decoder.decode(value, { stream: true }))
        for (const message of messages) {
          if (message.retry !== undefined && message.retry !== lastRetry) {
            lastRetry = message.retry
            reconnectDelay = Math.min(
              Math.max(message.retry, SSE_MIN_RECONNECT_DELAY_MS),
              SSE_MAX_RECONNECT_DELAY_MS,
            )
          }
          options.onMessage(message)
        }
      }
    } catch (error) {
      if (cancelled) return // 主动取消（AbortError）不算错误
      options.onError?.(error)
    }

    if (cancelled) return
    retryTimer = setTimeout(() => void connect(), reconnectDelay)
  }

  void connect()
  return cancel
}

type SharedSSEPacket =
  | { type: 'hello'; from: string }
  | { type: 'leader'; from: string; open: boolean }
  | { type: 'open'; from: string }
  | { type: 'event'; from: string; msg: SSEMessage }
  | { type: 'resign'; from: string }
  | { type: 'auth_failed'; from: string; status?: number }

/**
 * 跨标签页共享单条 SSE 连接（BroadcastChannel + Web Locks / 心跳选主降级）。
 * 构造 BroadcastChannel 抛错时直接抛出，由调用方平滑回落直连模式。
 */
function subscribeSharedSSE(options: SubscribeSSEOptions): () => void {
  const channel = new BroadcastChannel(`${SSE_CHANNEL_PREFIX}${options.url}`)
  const tabId = randomUUID()

  let cancelled = false
  let role: 'electing' | 'leader' | 'follower' = 'electing'
  let leaderId: string | null = null
  let streamOpen = false
  let followerNotifiedOpen = false

  let directCancel: (() => void) | null = null
  let releaseLock: (() => void) | null = null
  let lockAbort: AbortController | null = null
  let electionTimer: ReturnType<typeof setTimeout> | null = null
  let heartbeatTimer: ReturnType<typeof setInterval> | null = null
  let watchdogTimer: ReturnType<typeof setTimeout> | null = null

  const post = (packet: SharedSSEPacket): void => {
    try {
      channel.postMessage(packet)
    } catch {
      // 频道已关闭等瞬态异常静默忽略，不打断连接清理
    }
  }

  const clearTimers = (): void => {
    if (electionTimer !== null) {
      clearTimeout(electionTimer)
      electionTimer = null
    }
    if (heartbeatTimer !== null) {
      clearInterval(heartbeatTimer)
      heartbeatTimer = null
    }
    if (watchdogTimer !== null) {
      clearTimeout(watchdogTimer)
      watchdogTimer = null
    }
  }

  const stopDirect = (): void => {
    streamOpen = false
    if (directCancel) {
      directCancel()
      directCancel = null
    }
    if (heartbeatTimer !== null) {
      clearInterval(heartbeatTimer)
      heartbeatTimer = null
    }
  }

  const teardown = (reason: 'cancel' | 'auth_failed'): void => {
    if (cancelled) return
    cancelled = true
    const wasLeader = role === 'leader'
    clearTimers()
    lockAbort?.abort()
    lockAbort = null
    stopDirect()
    if (releaseLock) {
      const release = releaseLock
      releaseLock = null
      release()
    }
    if (reason === 'cancel' && wasLeader) {
      post({ type: 'resign', from: tabId })
    }
    offToken()
    if (typeof window.removeEventListener === 'function') {
      window.removeEventListener('storage', onStorage)
      window.removeEventListener('pagehide', onPageHide)
    }
    channel.close()
  }

  const handleAuthTerminated = (broadcast: boolean, status?: number): void => {
    if (cancelled) return
    if (broadcast) post({ type: 'auth_failed', from: tabId, status })
    teardown('auth_failed')
    emitAuthFailed()
    options.onError?.(
      new Error(status ? `SSE 鉴权失败（HTTP ${status}）` : 'SSE 鉴权已失效（跨标签同步）'),
    )
  }

  const resetWatchdog = (): void => {
    if (lockAbort !== null) return
    if (watchdogTimer !== null) clearTimeout(watchdogTimer)
    watchdogTimer = setTimeout(() => {
      if (cancelled || role !== 'follower') return
      leaderId = null
      followerNotifiedOpen = false
      startHeartbeatElection()
    }, SSE_LEADER_TIMEOUT_MS)
  }

  const startLeaderStream = (withHeartbeat: boolean): void => {
    if (cancelled) return
    clearTimers()
    role = 'leader'
    leaderId = tabId
    streamOpen = false
    followerNotifiedOpen = false
    post({ type: 'leader', from: tabId, open: false })
    if (withHeartbeat) {
      heartbeatTimer = setInterval(() => {
        if (!cancelled && role === 'leader') {
          post({ type: 'leader', from: tabId, open: streamOpen })
        }
      }, SSE_LEADER_HEARTBEAT_MS)
    }
    directCancel = subscribeDirectSSE(
      {
        url: options.url,
        onOpen: () => {
          if (cancelled || role !== 'leader') return
          streamOpen = true
          post({ type: 'leader', from: tabId, open: true })
          post({ type: 'open', from: tabId })
          options.onOpen?.()
        },
        onMessage: (msg) => {
          if (cancelled || role !== 'leader') return
          post({ type: 'event', from: tabId, msg })
          options.onMessage(msg)
        },
        onError: (err) => {
          if (!cancelled && role === 'leader') options.onError?.(err)
        },
      },
      {
        onAuthFailed: (status) => handleAuthTerminated(true, status),
      },
    )
  }

  function startHeartbeatElection(): void {
    if (cancelled) return
    clearTimers()
    role = 'electing'
    leaderId = null
    post({ type: 'hello', from: tabId })
    electionTimer = setTimeout(() => {
      electionTimer = null
      if (!cancelled && role === 'electing') startLeaderStream(true)
    }, SSE_ELECTION_WAIT_MS)
  }

  const onPacket = (raw: unknown): void => {
    if (cancelled || typeof raw !== 'object' || raw === null) return
    const pkt = raw as SharedSSEPacket
    if (pkt.from === tabId) return

    switch (pkt.type) {
      case 'hello':
        if (role === 'leader') post({ type: 'leader', from: tabId, open: streamOpen })
        break
      case 'leader':
        if (role === 'leader') {
          // 并发双主竞态按 tabId 字典序确定让位，确保全同源仅保留单连接
          if (pkt.from < tabId) {
            stopDirect()
            role = 'follower'
            leaderId = pkt.from
            resetWatchdog()
          } else {
            post({ type: 'leader', from: tabId, open: streamOpen })
          }
          break
        }
        if (electionTimer !== null) {
          clearTimeout(electionTimer)
          electionTimer = null
        }
        role = 'follower'
        leaderId = pkt.from
        resetWatchdog()
        if (pkt.open && !followerNotifiedOpen) {
          followerNotifiedOpen = true
          options.onOpen?.()
        }
        break
      case 'open':
        if (role === 'leader') break
        if (electionTimer !== null) {
          clearTimeout(electionTimer)
          electionTimer = null
        }
        role = 'follower'
        leaderId = pkt.from
        followerNotifiedOpen = true
        resetWatchdog()
        options.onOpen?.()
        break
      case 'event':
        if (role === 'leader') break
        if (electionTimer !== null) {
          clearTimeout(electionTimer)
          electionTimer = null
        }
        role = 'follower'
        leaderId = pkt.from
        resetWatchdog()
        options.onMessage(pkt.msg)
        break
      case 'resign':
        if (role === 'follower' && pkt.from === leaderId) {
          leaderId = null
          followerNotifiedOpen = false
          if (watchdogTimer !== null) {
            clearTimeout(watchdogTimer)
            watchdogTimer = null
          }
          if (lockAbort === null) startHeartbeatElection()
        }
        break
      case 'auth_failed':
        handleAuthTerminated(false, pkt.status)
        break
    }
  }

  channel.onmessage = (event: MessageEvent<unknown>) => onPacket(event.data)

  const offToken = subscribeToken(() => {
    if (!getToken() && !cancelled) handleAuthTerminated(true)
  })
  const onStorage = (event: StorageEvent): void => {
    if (event.key === TOKEN_STORAGE_KEY && !event.newValue && !cancelled) {
      handleAuthTerminated(false)
    }
  }
  const onPageHide = (): void => {
    if (role === 'leader' && !cancelled) teardown('cancel')
  }
  if (typeof window.addEventListener === 'function') {
    window.addEventListener('storage', onStorage)
    window.addEventListener('pagehide', onPageHide)
  }

  const locks = typeof navigator !== 'undefined' ? navigator.locks : undefined
  if (locks && typeof locks.request === 'function') {
    role = 'follower'
    post({ type: 'hello', from: tabId })
    lockAbort = new AbortController()
    void locks
      .request(
        `${SSE_LOCK_PREFIX}${options.url}`,
        { signal: lockAbort.signal },
        () =>
          new Promise<void>((resolve) => {
            if (cancelled) {
              resolve()
              return
            }
            releaseLock = resolve
            startLeaderStream(false)
          }),
      )
      .catch(() => {
        // 锁被取消属于正常退订；非取消异常（如受限沙箱拒绝锁）清空锁标记并降级心跳选主
        lockAbort = null
        if (!cancelled && role !== 'leader') startHeartbeatElection()
      })
  } else {
    startHeartbeatElection()
  }

  return () => teardown('cancel')
}

/**
 * 订阅 SSE 流（支持 BroadcastChannel 时跨标签页共享单连接 + 故障转移；否则直连）。
 * @returns 取消函数：调用后中止连接/定时器并清理跨标签通道（组件卸载时必须调用）。
 */
export function subscribeSSE(options: SubscribeSSEOptions): () => void {
  if (typeof window !== 'undefined' && typeof BroadcastChannel === 'function') {
    try {
      return subscribeSharedSSE(options)
    } catch {
      // BroadcastChannel 构造失败（隐私受限上下文等）平滑回落既有直连模式
    }
  }
  return subscribeDirectSSE(options)
}

/** 事件流端点常量导出：use-sse-events 默认订阅路径（协议 GET /api/v1/events） */
export const DEFAULT_EVENTS_URL = EVENTS_PATH
