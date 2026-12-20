/**
 * 将组件开关态接入全局 LIFO 关闭栈（BL-NAV-1）。
 * 回调通过 ref 保持最新值，仅依赖 active 布尔值，避免父组件重渲染产生新箭头函数时
 * 误触发注销并重新压栈、破坏弹层真实打开顺序。
 */
import { useEffect, useRef } from 'react'
import { registerDismissHandler, type DismissHandler } from '@/lib/overlay-dismiss'

export function useOverlayDismiss(active: boolean, onDismiss: DismissHandler): void {
  const handlerRef = useRef<DismissHandler>(onDismiss)
  useEffect(() => {
    handlerRef.current = onDismiss
  })

  useEffect(() => {
    if (!active) return
    return registerDismissHandler(() => handlerRef.current())
  }, [active])
}
