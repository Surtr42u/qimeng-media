/**
 * 通用纯 CSS 滑动小胶囊组件（零新增 npm 依赖）：
 * - 通过 ResizeObserver + offsetLeft/offsetWidth + transform: translate3d(...) 驱动滑块；
 * - 动画曲线 220ms cubic-bezier(0.22, 1, 0.36, 1)（遵守 prefers-reduced-motion 自动归零）；
 * - 支持可选 badge 计数、disabled 锁定态、icon 插槽、allowReselect 及完整键盘/ARIA 语义。
 */

import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from 'react'
import { cn } from '@/lib/utils'
import {
  resolveSegmentedItemAria,
  resolveSegmentedKeyIndex,
} from '@/lib/segmented-control'

export interface SegmentedOption<T extends string = string> {
  value: T
  label: string
  /** 可选数字或短文本角标（建议配合 ariaLabel 保住精确按钮名） */
  badge?: number | string
  disabled?: boolean
  ariaLabel?: string
  ariaControls?: string
  title?: string
  icon?: ReactNode
}

export interface SegmentedControlProps<T extends string = string> {
  options: readonly SegmentedOption<T>[]
  value: T
  onChange: (value: T) => void
  ariaLabel: string
  role?: 'tablist' | 'group' | 'radiogroup'
  as?: 'div' | 'nav'
  size?: 'sm' | 'md'
  className?: string
  disabled?: boolean
  /** 为 true 时，允许再次点击当前选中项触发 onChange（如折叠筛选面板） */
  allowReselect?: boolean
  /** 为 false 时隐藏滑动高亮（如所有子面板已收起态） */
  showIndicator?: boolean
  idPrefix?: string
}

interface ThumbRect {
  left: number
  width: number
  ready: boolean
}

export function SegmentedControl<T extends string = string>({
  options,
  value,
  onChange,
  ariaLabel,
  role = 'group',
  as = 'div',
  size = 'md',
  className,
  disabled = false,
  allowReselect = false,
  showIndicator = true,
  idPrefix,
}: SegmentedControlProps<T>) {
  const trackRef = useRef<HTMLElement | null>(null)
  const setTrackRef = useCallback((el: HTMLElement | null) => {
    trackRef.current = el
  }, [])
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([])
  const [thumb, setThumb] = useState<ThumbRect>({ left: 0, width: 0, ready: false })
  const activeIndex = options.findIndex((opt) => opt.value === value)

  const measure = useCallback(
    (allowAnimate: boolean) => {
      const btn = activeIndex >= 0 ? itemRefs.current[activeIndex] : null
      if (!btn || btn.offsetWidth === 0) {
        setThumb((prev) => (prev.width === 0 ? prev : { left: prev.left, width: 0, ready: false }))
        return
      }
      const nextLeft = btn.offsetLeft
      const nextWidth = btn.offsetWidth
      setThumb((prev) => {
        if (prev.left === nextLeft && prev.width === nextWidth && prev.ready === (allowAnimate && prev.width > 0)) {
          return prev
        }
        return {
          left: nextLeft,
          width: nextWidth,
          // 首次测量直接落位不滑入；后续尺寸/激活变化平滑位移
          ready: allowAnimate && prev.width > 0,
        }
      })
    },
    [activeIndex],
  )

  useLayoutEffect(() => {
    measure(true)
  }, [measure, options.length, size, showIndicator])

  useEffect(() => {
    const track = trackRef.current
    if (!track) return
    if (typeof ResizeObserver === 'undefined') {
      const onResize = () => measure(false)
      window.addEventListener('resize', onResize)
      return () => window.removeEventListener('resize', onResize)
    }
    const observer = new ResizeObserver(() => measure(true))
    observer.observe(track)
    for (const btn of itemRefs.current) {
      if (btn) observer.observe(btn)
    }
    return () => observer.disconnect()
  }, [measure, options.length])

  const handleKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const nextIdx = resolveSegmentedKeyIndex(
      options.map((opt) => ({ value: opt.value, disabled: disabled || opt.disabled })),
      index,
      event.key,
    )
    if (nextIdx === null) return
    event.preventDefault()
    const target = options[nextIdx]
    if (!target) return
    itemRefs.current[nextIdx]?.focus()
    if (role !== 'group' && target.value !== value) {
      onChange(target.value)
    }
  }

  const content = (
    <>
      {showIndicator && thumb.width > 0 ? (
        <span
          className="seg-ctrl__thumb"
          aria-hidden="true"
          data-ready={thumb.ready ? 'true' : 'false'}
          style={{
            width: `${thumb.width}px`,
            transform: `translate3d(${thumb.left}px, 0, 0)`,
          }}
        />
      ) : null}
      {options.map((opt, index) => {
        const isActive = opt.value === value
        const isItemDisabled = disabled || Boolean(opt.disabled)
        const aria = resolveSegmentedItemAria(role, isActive)
        return (
          <button
            key={opt.value}
            ref={(el) => {
              itemRefs.current[index] = el
            }}
            id={idPrefix ? `${idPrefix}-${opt.value}` : undefined}
            type="button"
            className={cn(
              'seg-ctrl__item',
              isActive && showIndicator && 'is-active',
              isItemDisabled && 'is-disabled',
            )}
            role={aria.itemRole}
            aria-selected={aria.ariaSelected}
            aria-checked={aria.ariaChecked}
            aria-pressed={aria.ariaPressed}
            aria-controls={opt.ariaControls}
            aria-label={opt.ariaLabel}
            tabIndex={aria.tabIndex}
            disabled={isItemDisabled}
            title={opt.title}
            onClick={() => {
              if (isItemDisabled) return
              if (isActive && !allowReselect) return
              onChange(opt.value)
            }}
            onKeyDown={(e) => handleKeyDown(e, index)}
          >
            {opt.icon}
            <span className="seg-ctrl__label">{opt.label}</span>
            {opt.badge !== undefined ? (
              <span className="seg-ctrl__badge" aria-hidden="true">
                {opt.badge}
              </span>
            ) : null}
          </button>
        )
      })}
    </>
  )

  const sharedClass = cn('seg-ctrl', `seg-ctrl--${size}`, className)

  if (as === 'nav') {
    return (
      <nav ref={setTrackRef} className={sharedClass} aria-label={ariaLabel} role={role === 'group' ? undefined : role}>
        {content}
      </nav>
    )
  }

  return (
    <div ref={setTrackRef} className={sharedClass} role={role} aria-label={ariaLabel}>
      {content}
    </div>
  )
}
