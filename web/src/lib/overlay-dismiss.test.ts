import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  dismissTopOverlay,
  hasDismissableOverlay,
  registerDismissHandler,
} from './overlay-dismiss'

const cleanups: Array<() => void> = []

function track(handler: () => boolean | void): () => void {
  const dispose = registerDismissHandler(handler)
  cleanups.push(dispose)
  return dispose
}

afterEach(() => {
  while (cleanups.length > 0) {
    cleanups.pop()?.()
  }
})

describe('overlay-dismiss LIFO 关闭栈（BL-NAV-1）', () => {
  it('空栈返回 false 且 hasDismissableOverlay 为 false', () => {
    expect(hasDismissableOverlay()).toBe(false)
    expect(dismissTopOverlay()).toBe(false)
  })

  it('严格按 LIFO 顺序仅关闭最顶层弹层，不穿透到下层', () => {
    const events: string[] = []
    const disposeViewer = track(() => {
      events.push('viewer')
    })
    const disposeCompare = track(() => {
      events.push('compare')
    })
    const disposeConfirm = track(() => {
      events.push('confirm')
    })

    expect(hasDismissableOverlay()).toBe(true)
    expect(dismissTopOverlay()).toBe(true)
    expect(events).toEqual(['confirm'])

    disposeConfirm()
    expect(dismissTopOverlay()).toBe(true)
    expect(events).toEqual(['confirm', 'compare'])

    disposeCompare()
    expect(dismissTopOverlay()).toBe(true)
    expect(events).toEqual(['confirm', 'compare', 'viewer'])

    disposeViewer()
    expect(hasDismissableOverlay()).toBe(false)
    expect(dismissTopOverlay()).toBe(false)
  })

  it('乱序卸载下层弹层与重复注销不会破坏其余栈项', () => {
    const calls: string[] = []
    const disposeBottom = track(() => {
      calls.push('bottom')
    })
    const disposeTop = track(() => {
      calls.push('top')
    })

    disposeBottom()
    disposeBottom()
    expect(dismissTopOverlay()).toBe(true)
    expect(calls).toEqual(['top'])

    disposeTop()
    expect(hasDismissableOverlay()).toBe(false)
  })

  it('顶层返回 true（如 busy 确认框）时拦截事件且不向下穿透；返回 false 时继续向下尝试', () => {
    const lower = vi.fn()
    const declined = vi.fn(() => false)
    const blockingBusy = vi.fn(() => true)

    track(lower)
    const disposeDeclined = track(declined)
    const disposeBusy = track(blockingBusy)

    expect(dismissTopOverlay()).toBe(true)
    expect(blockingBusy).toHaveBeenCalledTimes(1)
    expect(declined).not.toHaveBeenCalled()
    expect(lower).not.toHaveBeenCalled()

    disposeBusy()
    expect(dismissTopOverlay()).toBe(true)
    expect(declined).toHaveBeenCalledTimes(1)
    expect(lower).toHaveBeenCalledTimes(1)

    disposeDeclined()
  })
})
