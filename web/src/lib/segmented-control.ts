/**
 * SegmentedControl 纯逻辑 helper（无 DOM/React 依赖，供组件与 Node Vitest 单测共用）。
 * 负责键盘方向键导航、禁用项跳过及可访问索引计算。
 */

export interface SegmentedNavItem {
  value: string
  disabled?: boolean
}

/** 根据按键计算下一个可用选项下标；未命中导航键或无可用项时返回 null。 */
export function resolveSegmentedKeyIndex(
  items: readonly SegmentedNavItem[],
  currentIndex: number,
  key: string,
): number | null {
  const len = items.length
  if (len === 0) return null

  const findNext = (start: number, step: 1 | -1): number | null => {
    for (let offset = 1; offset <= len; offset += 1) {
      const idx = (start + step * offset + len) % len
      if (!items[idx]?.disabled) return idx
    }
    return null
  }

  switch (key) {
    case 'ArrowRight':
    case 'ArrowDown':
      return findNext(currentIndex < 0 ? -1 : currentIndex, 1)
    case 'ArrowLeft':
    case 'ArrowUp':
      return findNext(currentIndex < 0 ? len : currentIndex, -1)
    case 'Home': {
      const idx = items.findIndex((item) => !item.disabled)
      return idx >= 0 ? idx : null
    }
    case 'End': {
      for (let i = len - 1; i >= 0; i -= 1) {
        if (!items[i]?.disabled) return i
      }
      return null
    }
    default:
      return null
  }
}

/** 计算 ARIA 属性集合：tablist → tab/aria-selected，radiogroup → radio/aria-checked，其余 group → aria-pressed。 */
export function resolveSegmentedItemAria(
  role: 'tablist' | 'group' | 'radiogroup',
  active: boolean,
): {
  itemRole?: 'tab' | 'radio'
  ariaSelected?: boolean
  ariaChecked?: boolean
  ariaPressed?: boolean
  tabIndex?: number
} {
  if (role === 'tablist') {
    return { itemRole: 'tab', ariaSelected: active, tabIndex: active ? 0 : -1 }
  }
  if (role === 'radiogroup') {
    return { itemRole: 'radio', ariaChecked: active, tabIndex: active ? 0 : -1 }
  }
  return { ariaPressed: active }
}
