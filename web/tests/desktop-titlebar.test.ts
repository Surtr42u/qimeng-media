import { readFileSync } from 'node:fs'
import vm from 'node:vm'
import { describe, expect, it } from 'vitest'

const script = readFileSync(new URL('../../desktop/src-tauri/src/titlebar.js', import.meta.url), 'utf8')

function click(action: string | null, title: string) {
  const calls: string[] = []
  const handlers = new Map<string, (event: unknown) => void>()
  const button = { getAttribute: (name: string) => name === 'data-qimeng-window-action' ? action : title }
  const window = { __TAURI__: { window: { getCurrentWindow: () => ({
    minimize: () => calls.push('minimize'), toggleMaximize: () => calls.push('maximize'), close: () => calls.push('close'),
  }) } } }
  vm.runInNewContext(script, { window, document: { addEventListener: (type: string, handler: (event: unknown) => void) => handlers.set(type, handler) } })
  handlers.get('click')?.({
    target: { closest: () => button }, preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {},
  })
  return calls
}

describe('Web 与桌面窗口动作兼容', () => {
  it('新动作独立于文案；未知动作不误用旧 title', () => {
    for (const action of ['minimize', 'maximize', 'close']) expect(click(action, '任意新文案')).toEqual([action])
    expect(click('unknown-action', '关闭')).toEqual([])
  })

  it('新桌面壳继续兼容尚未升级的 Web', () => {
    expect(click(null, '最小化')).toEqual(['minimize'])
    expect(click(null, '最大化')).toEqual(['maximize'])
    expect(click(null, '关闭')).toEqual(['close'])
    expect(click(null, '其他')).toEqual([])
  })

  it('共享 Web 保留旧桌面兼容属性并提供明确动作', () => {
    const source = readFileSync(new URL('../src/components/shell/TopBar.tsx', import.meta.url), 'utf8')
    expect(source).toContain('data-qimeng-titlebar')
    for (const [action, title] of [['minimize', '最小化'], ['maximize', '最大化'], ['close', '关闭']]) {
      expect(source).toContain(`className="win-btn" data-qimeng-window-action="${action}" title="${title}"`)
    }
  })
})

function setupNavSandbox(options: { withAppNav?: boolean; activeTag?: string; contentEditable?: boolean } = {}) {
  const calls: string[] = []
  const handlers = new Map<string, (event: unknown) => void>()
  const windowObj: Record<string, unknown> = {
    history: {
      back: () => calls.push('history.back'),
      forward: () => calls.push('history.forward'),
    },
  }
  if (options.withAppNav) {
    windowObj.__QIMENG_NAV_BACK__ = () => calls.push('app.back')
    windowObj.__QIMENG_NAV_FORWARD__ = () => calls.push('app.forward')
  }
  const activeElement = options.activeTag
    ? { tagName: options.activeTag, isContentEditable: Boolean(options.contentEditable) }
    : undefined
  vm.runInNewContext(script, {
    window: windowObj,
    document: {
      activeElement,
      addEventListener: (type: string, handler: (event: unknown) => void) => handlers.set(type, handler),
    },
  })
  return { calls, handlers }
}

describe('桌面壳鼠标侧键与 Alt+方向键导航（BL-NAV-1）', () => {
  it('优先调用 Web 统一导航契约并阻断默认动作', () => {
    const { calls, handlers } = setupNavSandbox({ withAppNav: true })
    let backPrevented = false
    let fwdPrevented = false
    handlers.get('mouseup')?.({
      button: 3,
      preventDefault: () => { backPrevented = true },
      stopPropagation() {},
    })
    handlers.get('mouseup')?.({
      button: 4,
      preventDefault: () => { fwdPrevented = true },
      stopPropagation() {},
    })
    expect(backPrevented).toBe(true)
    expect(fwdPrevented).toBe(true)
    expect(calls).toEqual(['app.back', 'app.forward'])
  })

  it('老服务端无全局导航钩子时回退 history.back/forward', () => {
    const { calls, handlers } = setupNavSandbox({ withAppNav: false })
    handlers.get('mouseup')?.({ button: 3, preventDefault() {}, stopPropagation() {} })
    handlers.get('keydown')?.({
      key: 'ArrowRight', altKey: true, ctrlKey: false, metaKey: false, shiftKey: false,
      target: { tagName: 'DIV', isContentEditable: false },
      preventDefault() {}, stopPropagation() {},
    })
    expect(calls).toEqual(['history.back', 'history.forward'])
  })

  it('输入框或 contenteditable 内不抢 Alt+方向键', () => {
    for (const target of [
      { tagName: 'INPUT', isContentEditable: false },
      { tagName: 'TEXTAREA', isContentEditable: false },
      { tagName: 'DIV', isContentEditable: true },
    ]) {
      const { calls, handlers } = setupNavSandbox({ withAppNav: true })
      handlers.get('keydown')?.({
        key: 'ArrowLeft', altKey: true, ctrlKey: false, metaKey: false, shiftKey: false,
        target, preventDefault() {}, stopPropagation() {},
      })
      expect(calls).toEqual([])
    }
  })
})
