/**
 * 内滚容器预加载工具（AppShell `.content` 为真正滚动容器，`html`/`body` 为 `overflow: hidden`）。
 *
 * 按 W3C IntersectionObserver 规范：不传 `root`（默认视口）时，浏览器会先用中间裁剪祖先
 * `.content` 把目标裁成空矩形再套 `rootMargin`，导致预加载提前量退化为 `0px`。
 * 因此触底加载与卡片封面提前拉取必须显式以最近的纵向滚动祖先作为 `root`。
 */

/** 卡片封面提前区：上 600px / 下 1600px（约 1.5–2 屏），进入后由 lazy 切为 eager。 */
export const COVER_PRELOAD_ROOT_MARGIN = '600px 0px 1600px 0px'

/** 触底自动加载提前量夹逼边界（px）：兼顾小屏不提前打第 2 页与高分屏充分预拉。 */
const AUTO_MORE_MARGIN_MIN_PX = 1200
const AUTO_MORE_MARGIN_MAX_PX = 2000
const AUTO_MORE_MARGIN_RATIO = 1.8

const SCROLLABLE_OVERFLOW_Y = new Set(['auto', 'scroll', 'overlay'])

/**
 * 向上查找首个纵向可滚动祖先（不含 `document.body` / `document.documentElement`）。
 * 找不到或环境无 `getComputedStyle` 时回落 `null`（视口 root）。
 */
export function findVerticalScrollRoot(node: HTMLElement | null): HTMLElement | null {
  if (!node || typeof getComputedStyle === 'undefined') return null
  const doc = node.ownerDocument
  let current = node.parentElement
  while (current && current !== doc?.body && current !== doc?.documentElement) {
    const overflowY = getComputedStyle(current).overflowY
    if (SCROLLABLE_OVERFLOW_Y.has(overflowY)) return current
    current = current.parentElement
  }
  return null
}

/** 根据滚动容器可视高度计算触底自动加载提前量（夹逼于 [1200, 2000] px）。 */
export function computeAutoMoreMarginPx(viewportHeight: number): number {
  const height = Number.isFinite(viewportHeight) && viewportHeight > 0 ? viewportHeight : 0
  return Math.round(
    Math.min(
      AUTO_MORE_MARGIN_MAX_PX,
      Math.max(AUTO_MORE_MARGIN_MIN_PX, height * AUTO_MORE_MARGIN_RATIO),
    ),
  )
}

interface ObserverBucket {
  observer: IntersectionObserver
  listeners: Map<Element, () => void>
}

const rootBuckets = new WeakMap<Element, ObserverBucket>()
let nullRootBucket: ObserverBucket | null = null

function getOrCreateBucket(root: HTMLElement | null): ObserverBucket {
  const existing = root ? rootBuckets.get(root) : nullRootBucket
  if (existing) return existing

  const listeners = new Map<Element, () => void>()
  const observer = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue
        const listener = listeners.get(entry.target)
        if (!listener) continue
        listeners.delete(entry.target)
        observer.unobserve(entry.target)
        listener()
      }
      if (listeners.size === 0) {
        observer.disconnect()
        if (root) {
          if (rootBuckets.get(root) === bucket) rootBuckets.delete(root)
        } else if (nullRootBucket === bucket) {
          nullRootBucket = null
        }
      }
    },
    { root, rootMargin: COVER_PRELOAD_ROOT_MARGIN },
  )

  const bucket: ObserverBucket = { observer, listeners }
  if (root) rootBuckets.set(root, bucket)
  else nullRootBucket = bucket
  return bucket
}

/**
 * 按 `scrollRoot` 分桶复用单一 `IntersectionObserver` 监听元素接近视口。
 * 进入提前区后自动 `unobserve` 并单次触发 `onEnter`（单向锁存）；无 IO 环境返回空清理。
 */
export function observeNearViewport(el: HTMLElement, onEnter: () => void): () => void {
  if (typeof IntersectionObserver === 'undefined') return () => {}
  const root = findVerticalScrollRoot(el)
  const bucket = getOrCreateBucket(root)
  bucket.listeners.set(el, onEnter)
  bucket.observer.observe(el)

  return () => {
    if (!bucket.listeners.delete(el)) return
    bucket.observer.unobserve(el)
    if (bucket.listeners.size === 0) {
      bucket.observer.disconnect()
      if (root) {
        if (rootBuckets.get(root) === bucket) rootBuckets.delete(root)
      } else if (nullRootBucket === bucket) {
        nullRootBucket = null
      }
    }
  }
}
