/**
 * 触底自动加载（首页 / 相册 / 集合 / 搜索 / 我的共用，提前增量加载下一页）。
 *
 * 为什么显式传 `root` 给 IntersectionObserver：
 *   AppShell 的 `html, body` 是 `overflow: hidden`，真正滚动容器是 `.content`（`overflow: auto`）。
 *   按 W3C 规范，缺省 `root`（默认视口 `null`）时，浏览器会先用中间裁剪祖先 `.content`
 *   把哨兵裁成空矩形再套 `rootMargin`，导致底部提前量退化为 `0px`，用户必须滚到底才翻页。
 *   因此这里显式查找最近的纵向滚动祖先作为 `root`，并按容器视口高度动态计算底部提前量。
 */

import { useCallback, useEffect, useRef } from 'react'
import { computeAutoMoreMarginPx, findVerticalScrollRoot } from '@/lib/scroll-preload'

const FALLBACK_VIEWPORT_HEIGHT_PX = 900

/**
 * 触底监听：enabled 且哨兵进入「滚动容器底部 + 提前量」区域时回调 onHit。
 * 返回哨兵的 callback ref（挂到哨兵元素上；元素挂载/更换/卸载都会
 * 重新接线，适合条件渲染——hasNextPage=false 时卸载哨兵即自动停拉）。
 * onHit 通过 ref 转发，调用方传内联箭头函数也不会反复重建观察器。
 */
export function useAutoMore(
  enabled: boolean,
  onHit: () => void,
): (node: HTMLDivElement | null) => void {
  const onHitRef = useRef(onHit)
  useEffect(() => {
    onHitRef.current = onHit
  })

  const observerRef = useRef<IntersectionObserver | null>(null)
  const disconnect = useCallback(() => {
    observerRef.current?.disconnect()
    observerRef.current = null
  }, [])
  useEffect(() => disconnect, [disconnect])

  return useCallback(
    (node: HTMLDivElement | null) => {
      disconnect()
      if (!node || !enabled || typeof IntersectionObserver === 'undefined') return
      const scrollRoot = findVerticalScrollRoot(node)
      const viewportHeight =
        scrollRoot?.clientHeight ||
        (typeof window !== 'undefined' ? window.innerHeight : 0) ||
        FALLBACK_VIEWPORT_HEIGHT_PX
      const marginPx = computeAutoMoreMarginPx(viewportHeight)
      const io = new IntersectionObserver(
        (entries) => {
          if (entries.some((e) => e.isIntersecting)) onHitRef.current()
        },
        { root: scrollRoot, rootMargin: `0px 0px ${marginPx}px 0px` },
      )
      observerRef.current = io
      io.observe(node)
    },
    [enabled, disconnect],
  )
}
