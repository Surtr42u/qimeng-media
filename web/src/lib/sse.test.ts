import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  SSE_MAX_RECONNECT_DELAY_MS,
  SSE_MIN_RECONNECT_DELAY_MS,
  SSE_RECONNECT_DELAY_MS,
} from './constants'

// api-client.ts 在模块顶层读 localStorage（token 缓存，浏览器专用全局），
// node 测试环境无此全局，静态 import ./sse 会在模块求值期 ReferenceError。
// 故先打桩再动态 import——在 sse.ts（及其 import 链）求值之前生效；
// 测试不改动源码本体（ADR-0017 范围约束）。
vi.stubGlobal('localStorage', {
  getItem: (): string | null => null,
  setItem: () => {},
  removeItem: () => {},
})

const {
  SSE_ELECTION_WAIT_MS,
  SSE_LEADER_HEARTBEAT_MS,
  SSE_LEADER_TIMEOUT_MS,
  createSSEParser,
  subscribeSSE,
} = await import('./sse')
// 与 sse.ts 内部引用同一 api-client 模块实例：用 onAuthFailed 注册监听即可
// 观测 emitAuthFailed 广播，无需模块 mock（本文件禁止 unstubAllGlobals——
// 会连 localStorage 桩一起拆掉，后续 connect 取 headers 时 ReferenceError）
const { onAuthFailed } = await import('./api-client')

describe('createSSEParser', () => {
  it('跨 chunk 帧边界：帧拆进两个 chunk，拼齐后才产出', () => {
    const parse = createSSEParser()
    expect(parse('event: scan.progress\ndata: {"per')).toEqual([])
    expect(parse('cent":50}\n\n')).toEqual([{ event: 'scan.progress', data: '{"percent":50}' }])
  })

  it('跨 chunk 行边界：前 chunk 末尾半行留给下个 chunk 不丢字', () => {
    const parse = createSSEParser()
    expect(parse('data: hel')).toEqual([])
    expect(parse('lo\n\n')).toEqual([{ event: 'message', data: 'hello' }])
  })

  it('一个 chunk 多帧：各帧独立产出', () => {
    const parse = createSSEParser()
    expect(parse('event: a\ndata: 1\n\nevent: b\ndata: 2\n\n')).toEqual([
      { event: 'a', data: '1' },
      { event: 'b', data: '2' },
    ])
  })

  it('缺 event 字段：事件名回退 message（WHATWG 默认）', () => {
    const parse = createSSEParser()
    expect(parse('data: hi\n\n')).toEqual([{ event: 'message', data: 'hi' }])
  })

  it('缺 data 字段：仅 event 的帧 data 为空串，仍产出', () => {
    const parse = createSSEParser()
    expect(parse('event: ping\n\n')).toEqual([{ event: 'ping', data: '' }])
  })

  it('event/data 全缺（纯注释/纯 id 帧）不产出：心跳容错', () => {
    const parse = createSSEParser()
    expect(parse(': keepalive\nid: 3\n\n')).toEqual([])
  })

  it('多行 data 按 \\n 拼接；CRLF 行尾剥离', () => {
    const parse = createSSEParser()
    expect(parse('data: a\r\ndata: b\r\n\r\n')).toEqual([{ event: 'message', data: 'a\nb' }])
  })

  it('id/retry 随帧携带；retry 仅收正有限数；未知字段忽略', () => {
    const parse = createSSEParser()
    expect(parse('id: 7\nretry: 3000\nx-unknown: y\ndata: z\n\n')).toEqual([
      { event: 'message', data: 'z', id: '7', retry: 3000 },
    ])
    expect(parse('retry: 0\nretry: -5\nretry: abc\ndata: w\n\n')).toEqual([
      { event: 'message', data: 'w' },
    ])
  })
})

/** 构造 subscribeSSE 可消费的流式 Response 桩：逐条吐 chunks（UTF-8 编码）后正常关流 */
function streamResponse(chunks: string[]): Response {
  const encoder = new TextEncoder()
  let i = 0
  const reader = {
    read: async (): Promise<{ done: boolean; value?: Uint8Array }> =>
      i < chunks.length ? { done: false, value: encoder.encode(chunks[i++]) } : { done: true },
  }
  return { ok: true, status: 200, body: { getReader: () => reader } } as unknown as Response
}

/** 构造挂起不关流的 SSE Response 桩，可按需手动推送 chunk */
function controlledStreamResponse(): {
  response: Response
  push: (chunk: string) => void
  close: () => void
} {
  const encoder = new TextEncoder()
  const queue: string[] = []
  let closed = false
  let waiter: ((res: { done: boolean; value?: Uint8Array }) => void) | null = null
  const reader = {
    read: (): Promise<{ done: boolean; value?: Uint8Array }> => {
      if (queue.length > 0) {
        return Promise.resolve({ done: false, value: encoder.encode(queue.shift()!) })
      }
      if (closed) return Promise.resolve({ done: true })
      return new Promise((resolve) => {
        waiter = resolve
      })
    },
  }
  return {
    response: { ok: true, status: 200, body: { getReader: () => reader } } as unknown as Response,
    push: (chunk: string) => {
      if (waiter) {
        const resolve = waiter
        waiter = null
        resolve({ done: false, value: encoder.encode(chunk) })
      } else {
        queue.push(chunk)
      }
    },
    close: () => {
      closed = true
      if (waiter) {
        const resolve = waiter
        waiter = null
        resolve({ done: true })
      }
    },
  }
}

/** 内存同源 BroadcastChannel 桩，用于模拟多标签页同源消息广播 */
function installMockBroadcastHub() {
  const channelsByName = new Map<string, Set<MockChannel>>()

  class MockChannel {
    readonly name: string
    onmessage: ((event: MessageEvent<unknown>) => void) | null = null
    closed = false

    constructor(name: string) {
      this.name = name
      let set = channelsByName.get(name)
      if (!set) {
        set = new Set()
        channelsByName.set(name, set)
      }
      set.add(this)
    }

    postMessage(data: unknown): void {
      if (this.closed) return
      const peers = Array.from(channelsByName.get(this.name) ?? [])
      for (const peer of peers) {
        if (peer !== this && !peer.closed) {
          peer.onmessage?.({ data } as MessageEvent<unknown>)
        }
      }
    }

    close(): void {
      this.closed = true
      channelsByName.get(this.name)?.delete(this)
    }
  }

  return MockChannel
}

/** 内存同源 Web Locks 桩，模拟独占锁获取与 AbortSignal 退出 */
function installMockWebLocks() {
  type Waiter = {
    cb: () => Promise<void>
    reject: (err: unknown) => void
  }
  const held = new Map<string, boolean>()
  const queues = new Map<string, Waiter[]>()

  const pump = (name: string) => {
    if (held.get(name)) return
    const q = queues.get(name)
    if (!q || q.length === 0) return
    const next = q.shift()!
    held.set(name, true)
    void next.cb().finally(() => {
      held.delete(name)
      pump(name)
    })
  }

  return {
    request: (
      name: string,
      options: { signal?: AbortSignal },
      cb: () => Promise<void>,
    ): Promise<void> =>
      new Promise<void>((resolve, reject) => {
        if (options.signal?.aborted) {
          reject(new Error('AbortError'))
          return
        }
        const entry: Waiter = {
          cb: async () => {
            try {
              await cb()
              resolve()
            } catch (err) {
              reject(err)
            }
          },
          reject,
        }
        const q = queues.get(name) ?? []
        q.push(entry)
        queues.set(name, q)
        options.signal?.addEventListener(
          'abort',
          () => {
            const list = queues.get(name)
            if (!list) return
            const idx = list.indexOf(entry)
            if (idx >= 0) {
              list.splice(idx, 1)
              reject(new Error('AbortError'))
            }
          },
          { once: true },
        )
        pump(name)
      }),
  }
}

describe('subscribeSSE', () => {
  const originalWindow = globalThis.window
  const originalBroadcastChannel = globalThis.BroadcastChannel
  const originalNavigator = globalThis.navigator

  afterEach(() => {
    vi.useRealTimers()
    vi.stubGlobal('window', originalWindow)
    vi.stubGlobal('BroadcastChannel', originalBroadcastChannel)
    vi.stubGlobal('navigator', originalNavigator)
  })

  it('retry 帧低于下限：重连延迟夹到 SSE_MIN_RECONNECT_DELAY_MS', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn(async () => streamResponse(['retry: 500\ndata: x\n\n']))
    vi.stubGlobal('fetch', fetchMock)
    const cancel = subscribeSSE({ url: '/api/v1/events', onMessage: () => {} })
    await vi.advanceTimersByTimeAsync(0) // 冲微任务：首轮读完流即断，按夹取值安排重连定时器
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(SSE_MIN_RECONNECT_DELAY_MS - 1)
    expect(fetchMock).toHaveBeenCalledTimes(1) // 下限之内不提前重连
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchMock).toHaveBeenCalledTimes(2) // 恰在 1000ms 重连
    cancel()
  })

  it('retry 帧超上限：重连延迟夹到 SSE_MAX_RECONNECT_DELAY_MS', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn(async () => streamResponse(['retry: 60000\ndata: x\n\n']))
    vi.stubGlobal('fetch', fetchMock)
    const cancel = subscribeSSE({ url: '/api/v1/events', onMessage: () => {} })
    await vi.advanceTimersByTimeAsync(0)
    await vi.advanceTimersByTimeAsync(SSE_MAX_RECONNECT_DELAY_MS - 1)
    expect(fetchMock).toHaveBeenCalledTimes(1) // 上限之内不提前重连
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchMock).toHaveBeenCalledTimes(2) // 恰在 30000ms 重连
    cancel()
  })

  it('retry 帧为区间内正常值：直用不夹取', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn(async () => streamResponse(['retry: 5000\ndata: x\n\n']))
    vi.stubGlobal('fetch', fetchMock)
    const cancel = subscribeSSE({ url: '/api/v1/events', onMessage: () => {} })
    await vi.advanceTimersByTimeAsync(0)
    await vi.advanceTimersByTimeAsync(4999)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchMock).toHaveBeenCalledTimes(2) // 恰在帧指定的 5000ms 重连
    cancel()
  })

  it('断流无 retry 帧：用默认 SSE_RECONNECT_DELAY_MS', async () => {
    vi.useFakeTimers()
    const fetchMock = vi.fn(async () => streamResponse(['data: x\n\n']))
    vi.stubGlobal('fetch', fetchMock)
    const cancel = subscribeSSE({ url: '/api/v1/events', onMessage: () => {} })
    await vi.advanceTimersByTimeAsync(0)
    await vi.advanceTimersByTimeAsync(SSE_RECONNECT_DELAY_MS - 1)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(fetchMock).toHaveBeenCalledTimes(2) // 恰在默认 3000ms 重连
    cancel()
  })

  it('HTTP 401/403：广播鉴权失败 + onError 报错，连接终止不再重试', async () => {
    vi.useFakeTimers()
    for (const status of [401, 403]) {
      const authFailed = vi.fn()
      const off = onAuthFailed(authFailed)
      const fetchMock = vi.fn(async () => ({ ok: false, status }) as unknown as Response)
      vi.stubGlobal('fetch', fetchMock)
      const onError = vi.fn()
      const cancel = subscribeSSE({ url: '/api/v1/events', onMessage: () => {}, onError })
      await vi.advanceTimersByTimeAsync(0)
      expect(authFailed).toHaveBeenCalledTimes(1) // emitAuthFailed 广播（AuthGate 接管入口）
      expect(onError).toHaveBeenCalledTimes(1)
      expect((onError.mock.calls[0][0] as Error).message).toContain(`HTTP ${status}`)
      await vi.advanceTimersByTimeAsync(SSE_MAX_RECONNECT_DELAY_MS * 2)
      expect(fetchMock).toHaveBeenCalledTimes(1) // token 已失效：停止重连不空转
      off()
      cancel()
    }
  })

  it('多标签页 Web Locks + BroadcastChannel：单 Leader 持连接并广播事件，关闭即秒级接棒', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('window', new EventTarget())
    vi.stubGlobal('BroadcastChannel', installMockBroadcastHub())
    vi.stubGlobal('navigator', { locks: installMockWebLocks() })

    const stream1 = controlledStreamResponse()
    const stream2 = controlledStreamResponse()
    const streams = [stream1.response, stream2.response]
    const fetchMock = vi.fn(async () => streams.shift()!)
    vi.stubGlobal('fetch', fetchMock)

    const tab1Msgs: string[] = []
    const tab2Msgs: string[] = []
    const tab2Open = vi.fn()

    const cancel1 = subscribeSSE({
      url: '/api/v1/events',
      onMessage: (m) => tab1Msgs.push(`${m.event}:${m.data}`),
    })
    await vi.advanceTimersByTimeAsync(0)
    expect(fetchMock).toHaveBeenCalledTimes(1) // 标签1成为 Leader

    const cancel2 = subscribeSSE({
      url: '/api/v1/events',
      onOpen: tab2Open,
      onMessage: (m) => tab2Msgs.push(`${m.event}:${m.data}`),
    })
    await vi.advanceTimersByTimeAsync(0)
    expect(fetchMock).toHaveBeenCalledTimes(1) // 标签2作为 Follower 不新建 SSE 连接
    expect(tab2Open).toHaveBeenCalledTimes(1)

    stream1.push('event: library.changed\ndata: {"libraryId":"lib1"}\n\n')
    await vi.advanceTimersByTimeAsync(0)
    expect(tab1Msgs).toEqual(['library.changed:{"libraryId":"lib1"}'])
    expect(tab2Msgs).toEqual(['library.changed:{"libraryId":"lib1"}'])

    // Leader 关闭，释放 Web Lock，Follower 自动接棒新开 SSE
    cancel1()
    stream1.close()
    await vi.advanceTimersByTimeAsync(0)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(tab2Open).toHaveBeenCalledTimes(2)

    stream2.push('event: upload.done\ndata: {"assetId":"a2"}\n\n')
    await vi.advanceTimersByTimeAsync(0)
    expect(tab2Msgs).toEqual([
      'library.changed:{"libraryId":"lib1"}',
      'upload.done:{"assetId":"a2"}',
    ])

    cancel2()
    stream2.close()
  })

  it('纯局域网 HTTP 无 navigator.locks 时降级心跳选主，超时与 401 同步清理', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('window', new EventTarget())
    vi.stubGlobal('BroadcastChannel', installMockBroadcastHub())
    vi.stubGlobal('navigator', {})

    const stream1 = controlledStreamResponse()
    const stream2 = controlledStreamResponse()
    let callIdx = 0
    const fetchMock = vi.fn(async () => {
      callIdx++
      if (callIdx === 1) return stream1.response
      if (callIdx === 2) return stream2.response
      return { ok: false, status: 401 } as unknown as Response
    })
    vi.stubGlobal('fetch', fetchMock)

    const tab2Msgs: string[] = []
    const cancel1 = subscribeSSE({ url: '/api/v1/events', onMessage: () => {} })
    await vi.advanceTimersByTimeAsync(SSE_ELECTION_WAIT_MS)
    expect(fetchMock).toHaveBeenCalledTimes(1)

    const tab2Error = vi.fn()
    const cancel2 = subscribeSSE({
      url: '/api/v1/events',
      onMessage: (m) => tab2Msgs.push(m.event),
      onError: tab2Error,
    })
    await vi.advanceTimersByTimeAsync(SSE_ELECTION_WAIT_MS)
    expect(fetchMock).toHaveBeenCalledTimes(1) // 心跳响应使标签2保持 Follower

    // Leader 心跳持续期间不触发篡位
    await vi.advanceTimersByTimeAsync(SSE_LEADER_HEARTBEAT_MS * 2)
    expect(fetchMock).toHaveBeenCalledTimes(1)

    stream1.push('event: like.changed\ndata: {"assetId":"a1"}\n\n')
    await vi.advanceTimersByTimeAsync(0)
    expect(tab2Msgs).toEqual(['like.changed'])

    // Leader 主动关闭发 resign → 标签2经过选举窗接棒
    cancel1()
    stream1.close()
    await vi.advanceTimersByTimeAsync(SSE_ELECTION_WAIT_MS)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(SSE_LEADER_TIMEOUT_MS).toBeGreaterThan(SSE_LEADER_HEARTBEAT_MS * 2)

    // 再新增标签3，测试新 Leader（标签2）在断流重连命中 401 时，向 Follower（标签3）同步广播鉴权失败
    const tab3Error = vi.fn()
    const authFailed = vi.fn()
    const off = onAuthFailed(authFailed)
    const cancel3 = subscribeSSE({
      url: '/api/v1/events',
      onMessage: () => {},
      onError: tab3Error,
    })
    await vi.advanceTimersByTimeAsync(SSE_ELECTION_WAIT_MS)
    // 标签2断流后重连（callIdx === 3）返回 401：Leader 与 Follower 同步清理并触发 emitAuthFailed
    stream2.close()
    await vi.advanceTimersByTimeAsync(SSE_RECONNECT_DELAY_MS)
    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(authFailed).toHaveBeenCalledTimes(2)
    expect(tab2Error).toHaveBeenCalledTimes(1)
    expect(tab3Error).toHaveBeenCalledTimes(1)
    off()
    cancel2()
    cancel3()
  })

  it('纯局域网心跳模式：Leader 静默崩溃停止心跳后，Follower 看门狗超时自动接棒', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('window', new EventTarget())
    const MockChannel = installMockBroadcastHub()
    const channels: InstanceType<typeof MockChannel>[] = []
    class TrackedChannel extends MockChannel {
      constructor(name: string) {
        super(name)
        channels.push(this)
      }
    }
    vi.stubGlobal('BroadcastChannel', TrackedChannel)
    vi.stubGlobal('navigator', {})

    const stream1 = controlledStreamResponse()
    const stream2 = controlledStreamResponse()
    const streams = [stream1.response, stream2.response]
    const fetchMock = vi.fn(async () => streams.shift()!)
    vi.stubGlobal('fetch', fetchMock)

    const cancel1 = subscribeSSE({ url: '/api/v1/events', onMessage: () => {} })
    await vi.advanceTimersByTimeAsync(SSE_ELECTION_WAIT_MS)
    expect(fetchMock).toHaveBeenCalledTimes(1)

    const cancel2 = subscribeSSE({ url: '/api/v1/events', onMessage: () => {} })
    await vi.advanceTimersByTimeAsync(SSE_ELECTION_WAIT_MS)
    expect(fetchMock).toHaveBeenCalledTimes(1)

    // 模拟标签1崩溃失联（不发 resign，直接切断其 BroadcastChannel）
    channels[0].close()
    await vi.advanceTimersByTimeAsync(SSE_LEADER_TIMEOUT_MS + SSE_ELECTION_WAIT_MS)
    expect(fetchMock).toHaveBeenCalledTimes(2) // 标签2看门狗超时并完成接棒

    cancel1()
    cancel2()
    stream1.close()
    stream2.close()
  })

  it('BroadcastChannel 构造异常时平滑回落既有直连模式', async () => {
    vi.useFakeTimers()
    vi.stubGlobal('window', new EventTarget())
    class BrokenChannel {
      constructor() {
        throw new Error('blocked')
      }
    }
    vi.stubGlobal('BroadcastChannel', BrokenChannel)

    const fetchMock = vi.fn(async () => streamResponse(['event: ping\ndata: ok\n\n']))
    vi.stubGlobal('fetch', fetchMock)

    const events: string[] = []
    const cancel = subscribeSSE({
      url: '/api/v1/events',
      onMessage: (m) => events.push(m.event),
    })
    await vi.advanceTimersByTimeAsync(0)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(events).toEqual(['ping'])
    cancel()
  })
})
