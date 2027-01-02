import { useEffect, useRef } from 'react'
import { createPortal } from 'react-dom'
import { ChevronLeft, ChevronRight, X } from 'lucide-react'
import { LoadingHint } from '@/components/ui/loading-hint'
import { useOverlayDismiss } from '@/hooks/use-overlay-dismiss'
import { blockWindowMaximize, isEditableTarget } from '@/lib/desktop-window'

export interface FullscreenTransitionProps {
  onClose: () => void
  onPrev?: () => void
  onNext?: () => void
  position?: { index: number; total: number }
  /** 缺省展示 LoadingHint；也可展示无法加载提示，避免用户被困在全屏态 */
  message?: string
  /** 连续视频切换停稳前的缓存封面预览（不阻塞键盘/按钮换件） */
  posterUrl?: string
}

/**
 * 统一窗口全屏过渡舞台（D-20 #5）：
 * 换件切到视频时，在 useTimelineTags 处于 tagsPending || tagsPlaceholder 的短暂窗口
 * （或原件缺失态、连续视频切换停稳前）保持全屏深色遮罩与退出/换件控件，避免舞台闪烁跳回详情小窗。
 */
export function FullscreenTransition({
  onClose,
  onPrev,
  onNext,
  position,
  message,
  posterUrl,
}: FullscreenTransitionProps) {
  const closeBtnRef = useRef<HTMLButtonElement>(null)

  useEffect(() => {
    closeBtnRef.current?.focus({ preventScroll: true })
  }, [])

  // BL-NAV-1：Esc 与桌面壳返回键统一走 LIFO 关闭栈
  useOverlayDismiss(true, () => {
    blockWindowMaximize()
    onClose()
    return true
  })

  useEffect(() => {
    const onKey = (e: KeyboardEvent): void => {
      if (isEditableTarget(e.target) || isEditableTarget(document.activeElement)) return
      if (e.altKey || e.ctrlKey || e.metaKey) return
      if (!e.shiftKey && (e.key === 'ArrowLeft' || e.key === 'PageUp') && onPrev) {
        e.preventDefault()
        onPrev()
        return
      }
      if (!e.shiftKey && (e.key === 'ArrowRight' || e.key === 'PageDown') && onNext) {
        e.preventDefault()
        onNext()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onPrev, onNext])

  return createPortal(
    <div
      className="img-viewer img-viewer--transition"
      role="dialog"
      aria-modal="true"
      aria-label="全屏加载"
    >
      <div className="img-viewer__canvas">
        {message ? (
          <p className="grid-empty">{message}</p>
        ) : posterUrl ? (
          <img className="img-viewer__img" src={posterUrl} alt="" decoding="async" />
        ) : (
          <LoadingHint />
        )}
      </div>
      <div className="img-viewer__chrome">
        {position ? (
          <span className="img-viewer__counter">
            {position.index} / {position.total}
          </span>
        ) : null}
        <button
          ref={closeBtnRef}
          type="button"
          className="img-viewer__btn img-viewer__close"
          data-no-maximize="true"
          onMouseDown={(e) => {
            e.stopPropagation()
            blockWindowMaximize()
          }}
          onClick={(e) => {
            e.stopPropagation()
            blockWindowMaximize()
            onClose()
          }}
          aria-label="退出全屏"
        >
          <X size={18} />
        </button>
        {onPrev ? (
          <button
            type="button"
            className="img-viewer__btn img-viewer__nav img-viewer__nav--prev"
            onClick={onPrev}
            aria-label="上一件"
          >
            <ChevronLeft size={22} />
          </button>
        ) : null}
        {onNext ? (
          <button
            type="button"
            className="img-viewer__btn img-viewer__nav img-viewer__nav--next"
            onClick={onNext}
            aria-label="下一件"
          >
            <ChevronRight size={22} />
          </button>
        ) : null}
      </div>
    </div>,
    document.body,
  )
}
