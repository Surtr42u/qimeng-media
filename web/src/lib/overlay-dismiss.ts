/**
 * 统一 LIFO 弹层关闭栈（BL-NAV-1）：
 * 全屏图片/视频查看器、过渡层、并排对比弹层与确认弹窗共享同一关闭优先级栈。
 * 每次按下 Esc、侧栏返回或桌面壳返回键时，始终只关闭当前最顶层弹层，避免各自抢听
 * 键盘事件引发连环退页或关不掉。
 */

export type DismissHandler = () => boolean | void

interface DismissEntry {
  readonly id: symbol
  readonly handler: DismissHandler
}

const stack: DismissEntry[] = []

/** 注册一个可关闭弹层处理器到栈顶；返回的注销函数幂等且支持乱序卸载。 */
export function registerDismissHandler(handler: DismissHandler): () => void {
  const entry: DismissEntry = { id: Symbol('overlay-dismiss'), handler }
  stack.push(entry)
  let removed = false
  return () => {
    if (removed) return
    removed = true
    const idx = stack.findIndex((item) => item.id === entry.id)
    if (idx >= 0) stack.splice(idx, 1)
  }
}

/**
 * 尝试关闭最顶层弹层：
 * - 返回 true 表示已被某个弹层消费（即使该弹层处于 busy 不可关闭态，也会拦住事件防穿透）；
 * - 若处理器显式返回 false，则视为未拦截并继续向下层尝试；
 * - 栈为空或全部拒绝时返回 false，调用方可安全回落至页面返回。
 */
export function dismissTopOverlay(): boolean {
  for (let i = stack.length - 1; i >= 0; i -= 1) {
    const result = stack[i].handler()
    if (result !== false) return true
  }
  return false
}

/** 当前关闭栈内是否存在已注册弹层（供前进快捷键避免穿透）。 */
export function hasDismissableOverlay(): boolean {
  return stack.length > 0
}
