/**
 * 桌面壳（titlebar.js）与键盘焦点守卫工具（纯浏览器窗口交互，不含业务规则）。
 */

const WINDOW_MAXIMIZE_COOLDOWN_MS = 400

/**
 * 通知桌面壳重置双击最大化状态机并开启短暂冷却，避免全屏层点击关闭卸载后
 * 物理第二击穿透到底层顶栏误触发窗口最大化。
 */
export function blockWindowMaximize(ms = WINDOW_MAXIMIZE_COOLDOWN_MS): void {
  if (typeof window !== 'undefined') {
    const win = window as unknown as { __QIMENG_BLOCK_WINDOW_MAXIMIZE__?: (cooldown?: number) => void }
    win.__QIMENG_BLOCK_WINDOW_MAXIMIZE__?.(ms)
  }
}

/** 当前事件目标或焦点元素是否处于文本/表单输入控件（禁止全屏快捷键劫持）。 */
export function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false
  if (target.isContentEditable) return true
  return target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT'
}
