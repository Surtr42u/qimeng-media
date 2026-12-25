import { describe, expect, it } from 'vitest'
import {
  resolveSegmentedItemAria,
  resolveSegmentedKeyIndex,
} from '@/lib/segmented-control'

describe('SegmentedControl 键盘与 ARIA 纯规则', () => {
  const items = [
    { value: 'a' },
    { value: 'b', disabled: true },
    { value: 'c' },
    { value: 'd' },
  ]

  it('方向键跳过禁用项并在两端循环', () => {
    expect(resolveSegmentedKeyIndex(items, 0, 'ArrowRight')).toBe(2)
    expect(resolveSegmentedKeyIndex(items, 2, 'ArrowLeft')).toBe(0)
    expect(resolveSegmentedKeyIndex(items, 3, 'ArrowRight')).toBe(0)
    expect(resolveSegmentedKeyIndex(items, 0, 'ArrowLeft')).toBe(3)
    expect(resolveSegmentedKeyIndex(items, 0, 'Home')).toBe(0)
    expect(resolveSegmentedKeyIndex(items, 0, 'End')).toBe(3)
  })

  it('全部禁用或非导航键返回 null', () => {
    expect(resolveSegmentedKeyIndex(items, 0, 'Enter')).toBeNull()
    expect(resolveSegmentedKeyIndex([{ value: 'x', disabled: true }], 0, 'ArrowRight')).toBeNull()
    expect(resolveSegmentedKeyIndex([], 0, 'Home')).toBeNull()
  })

  it('Home/End 自动跳过首尾禁用项', () => {
    const wrapped = [
      { value: 'a', disabled: true },
      { value: 'b' },
      { value: 'c' },
      { value: 'd', disabled: true },
    ]
    expect(resolveSegmentedKeyIndex(wrapped, 1, 'Home')).toBe(1)
    expect(resolveSegmentedKeyIndex(wrapped, 1, 'End')).toBe(2)
  })

  it('ARIA 语义按 role 正确映射', () => {
    expect(resolveSegmentedItemAria('group', true)).toEqual({ ariaPressed: true })
    expect(resolveSegmentedItemAria('group', false)).toEqual({ ariaPressed: false })
    expect(resolveSegmentedItemAria('tablist', true)).toEqual({
      itemRole: 'tab',
      ariaSelected: true,
      tabIndex: 0,
    })
    expect(resolveSegmentedItemAria('tablist', false)).toEqual({
      itemRole: 'tab',
      ariaSelected: false,
      tabIndex: -1,
    })
    expect(resolveSegmentedItemAria('radiogroup', true)).toEqual({
      itemRole: 'radio',
      ariaChecked: true,
      tabIndex: 0,
    })
  })
})
