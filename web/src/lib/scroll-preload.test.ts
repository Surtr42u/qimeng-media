/**
 * 内滚容器预加载纯函数与分桶观察器单测（node 环境，fake 不 mock）。
 */
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  COVER_PRELOAD_ROOT_MARGIN,
  computeAutoMoreMarginPx,
  findVerticalScrollRoot,
  observeNearViewport,
} from './scroll-preload'

interface FakeElement {
  parentElement: FakeElement | null
  ownerDocument: { body: FakeElement; documentElement: FakeElement }
  overflowY?: string
}

function makeChain(overflows: string[]): { leaf: HTMLElement; ancestors: HTMLElement[] } {
  const html = { parentElement: null } as unknown as FakeElement
  const body = { parentElement: html } as unknown as FakeElement
  const doc = { body, documentElement: html }
  html.ownerDocument = doc
  body.ownerDocument = doc

  let parent: FakeElement = body
  const ancestors: FakeElement[] = []
  for (const overflowY of overflows) {
    const node: FakeElement = { parentElement: parent, ownerDocument: doc, overflowY }
    ancestors.push(node)
    parent = node
  }
  const leaf: FakeElement = { parentElement: parent, ownerDocument: doc, overflowY: 'visible' }
  return {
    leaf: leaf as unknown as HTMLElement,
    ancestors: ancestors as unknown as HTMLElement[],
  }
}

class FakeIntersectionObserver {
  static instances: FakeIntersectionObserver[] = []
  readonly callback: IntersectionObserverCallback
  readonly options?: IntersectionObserverInit
  readonly observed = new Set<Element>()
  disconnected = false

  constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
    this.callback = callback
    this.options = options
    FakeIntersectionObserver.instances.push(this)
  }

  observe(target: Element): void {
    this.observed.add(target)
  }

  unobserve(target: Element): void {
    this.observed.delete(target)
  }

  disconnect(): void {
    this.disconnected = true
    this.observed.clear()
  }

  emit(target: Element, isIntersecting: boolean): void {
    this.callback(
      [{ target, isIntersecting } as IntersectionObserverEntry],
      this as unknown as IntersectionObserver,
    )
  }
}

afterEach(() => {
  FakeIntersectionObserver.instances = []
  vi.unstubAllGlobals()
})

describe('computeAutoMoreMarginPx', () => {
  it('按视口高度 1.8x 计算并夹逼于 [1200, 2000]', () => {
    expect(computeAutoMoreMarginPx(0)).toBe(1200)
    expect(computeAutoMoreMarginPx(Number.NaN)).toBe(1200)
    expect(computeAutoMoreMarginPx(500)).toBe(1200)
    expect(computeAutoMoreMarginPx(720)).toBe(1296)
    expect(computeAutoMoreMarginPx(980)).toBe(1764)
    expect(computeAutoMoreMarginPx(1440)).toBe(2000)
  })
})

describe('findVerticalScrollRoot', () => {
  it('返回最近的纵向滚动祖先并排除 body/documentElement', () => {
    vi.stubGlobal('getComputedStyle', (el: FakeElement) => ({ overflowY: el.overflowY ?? 'hidden' }))

    const { leaf, ancestors } = makeChain(['auto', 'visible', 'scroll'])
    expect(findVerticalScrollRoot(leaf)).toBe(ancestors[2])

    const overlayChain = makeChain(['overlay', 'visible'])
    expect(findVerticalScrollRoot(overlayChain.leaf)).toBe(overlayChain.ancestors[0])

    const noneChain = makeChain(['hidden', 'visible'])
    expect(findVerticalScrollRoot(noneChain.leaf)).toBeNull()
    expect(findVerticalScrollRoot(null)).toBeNull()
  })

  it('无 getComputedStyle 时回落 null', () => {
    vi.stubGlobal('getComputedStyle', undefined)
    const { leaf } = makeChain(['auto'])
    expect(findVerticalScrollRoot(leaf)).toBeNull()
  })
})

describe('observeNearViewport', () => {
  it('按 scrollRoot 分桶复用观察器，单次触发后自动退订并在清空后 disconnect', () => {
    vi.stubGlobal('getComputedStyle', (el: FakeElement) => ({ overflowY: el.overflowY ?? 'visible' }))
    vi.stubGlobal('IntersectionObserver', FakeIntersectionObserver)

    const rootA = {
      parentElement: null,
      ownerDocument: null,
      overflowY: 'auto',
    } as unknown as FakeElement
    const html = { parentElement: null } as unknown as FakeElement
    const body = { parentElement: html } as unknown as FakeElement
    const doc = { body, documentElement: html }
    html.ownerDocument = doc
    body.ownerDocument = doc
    rootA.parentElement = body
    rootA.ownerDocument = doc

    const card1 = { parentElement: rootA, ownerDocument: doc } as unknown as HTMLElement
    const card2 = { parentElement: rootA, ownerDocument: doc } as unknown as HTMLElement
    const nullChain = makeChain(['visible'])

    const hits: string[] = []
    const off1 = observeNearViewport(card1, () => hits.push('card1'))
    const off2 = observeNearViewport(card2, () => hits.push('card2'))
    const off3 = observeNearViewport(nullChain.leaf, () => hits.push('card3'))

    // rootA 复用一个观察器，null root 使用独立观察器
    expect(FakeIntersectionObserver.instances).toHaveLength(2)
    const ioA = FakeIntersectionObserver.instances[0]
    const ioNull = FakeIntersectionObserver.instances[1]
    expect(ioA.options).toEqual({
      root: rootA as unknown as HTMLElement,
      rootMargin: COVER_PRELOAD_ROOT_MARGIN,
    })
    expect(ioNull.options).toEqual({
      root: null,
      rootMargin: COVER_PRELOAD_ROOT_MARGIN,
    })

    // 非相交事件不触发
    ioA.emit(card1, false)
    expect(hits).toEqual([])

    // 进入提前区后触发一次并自动 unobserve
    ioA.emit(card1, true)
    ioA.emit(card1, true)
    expect(hits).toEqual(['card1'])
    expect(ioA.observed.has(card1)).toBe(false)
    expect(ioA.disconnected).toBe(false)

    // 重复清理安全，最后一个成员移除后 disconnect
    off1()
    off2()
    expect(ioA.disconnected).toBe(true)

    off3()
    expect(ioNull.disconnected).toBe(true)
  })

  it('无 IntersectionObserver 时返回空清理函数', () => {
    vi.stubGlobal('IntersectionObserver', undefined)
    const { leaf } = makeChain(['auto'])
    const cleanup = observeNearViewport(leaf, () => {
      throw new Error('不应触发')
    })
    expect(() => cleanup()).not.toThrow()
  })
})
