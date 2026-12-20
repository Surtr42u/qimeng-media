/**
 * 统一应用内历史深度追踪与返回/前进调度（BL-NAV-1）。
 *
 * 为什么用模块级单源而非各组件各自 useRef：
 * Sidebar、ManagePageHeader、AssetEditPage、RanksPage 与桌面壳全局契约
 * window.__QIMENG_NAV_BACK__ / __QIMENG_NAV_FORWARD__ 必须共享同一份壳内历史栈，
 * 否则子页挂载时各自从 index=0 起算，会错误判定 canGoBack=false。
 *
 * 仅保存壳内可确认的历史键（上限 64 条），绝不依赖不可信的 window.history.length。
 */
import { manageReturn } from './manage-origin'
import { dismissTopOverlay, hasDismissableOverlay } from './overlay-dismiss'
import {
  AUTHORS_PATH,
  BROWSING_REVIEW_PATH,
  DATA_PATH,
  HOME_PATH,
  MAINTENANCE_DUPLICATES_PATH,
  MAINTENANCE_FILES_PATH,
  MAINTENANCE_LOGS_PATH,
  MAINTENANCE_PATH,
  MAINTENANCE_STORAGE_PATH,
  assetDetail,
  isAssetDetailPath,
  readBackdropKey,
} from './route-keys'

/** 最多记录的壳内历史键数量（限制长会话内存） */
export const MAX_BACK_ENTRIES = 64

export type NavActionType = 'PUSH' | 'REPLACE' | 'POP'

export interface HistoryStackState {
  keys: string[]
  index: number
}

export interface NavigateLike {
  (delta: number): void | Promise<void>
  (to: string, options?: { replace?: boolean }): void | Promise<void>
}

export interface BackRequest {
  navigate: NavigateLike
  pathname: string
  search?: string
  state?: unknown
  /** 显式回落路由（如侧栏返回回首页、RanksPage 回 DataPage?range=...） */
  fallbackPath?: string
}

const VALID_DATA_RANGES = new Set(['7d', '30d', '90d', 'all'])
const ASSET_EDIT_ROUTE_PREFIX = '/app/asset/'
const ASSET_EDIT_ROUTE_SUFFIX = '/edit'
const RANKS_ROUTE_PREFIX = '/app/ranks/'
const AUTHOR_PROFILE_SUFFIX = '/profile'

/** 纯状态迁移：根据导航类型推进壳内历史栈。 */
export function advanceHistoryStack(
  current: HistoryStackState,
  locationKey: string,
  navigationType: NavActionType,
  maxEntries = MAX_BACK_ENTRIES,
): HistoryStackState {
  if (current.keys.length === 0) {
    return { keys: [locationKey], index: 0 }
  }
  if (current.keys[current.index] === locationKey) {
    return current
  }
  if (navigationType === 'PUSH') {
    const keys = [...current.keys.slice(0, current.index + 1), locationKey].slice(-maxEntries)
    return { keys, index: keys.length - 1 }
  }
  if (navigationType === 'REPLACE') {
    const keys = [...current.keys]
    keys[current.index] = locationKey
    return { keys, index: current.index }
  }
  const existing = current.keys.indexOf(locationKey)
  if (existing < 0) {
    return { keys: [locationKey], index: 0 }
  }
  return { keys: current.keys, index: existing }
}

/** 推导无壳内前序历史时的显式逻辑父路由（首页为最终兜底，绝不退白屏）。 */
export function resolveLogicalParentPath(
  pathname: string,
  search = '',
  state?: unknown,
): string {
  if (pathname === HOME_PATH) return HOME_PATH
  if (isAssetDetailPath(pathname)) {
    return readBackdropKey(state) ?? HOME_PATH
  }
  if (pathname.startsWith(ASSET_EDIT_ROUTE_PREFIX) && pathname.endsWith(ASSET_EDIT_ROUTE_SUFFIX)) {
    const id = pathname.slice(ASSET_EDIT_ROUTE_PREFIX.length, -ASSET_EDIT_ROUTE_SUFFIX.length)
    if (id && !id.includes('/')) {
      return assetDetail(decodeURIComponentSafe(id))
    }
  }
  if (pathname.startsWith(RANKS_ROUTE_PREFIX)) {
    const range = new URLSearchParams(search).get('range')
    if (range && VALID_DATA_RANGES.has(range)) {
      return `${DATA_PATH}?${new URLSearchParams({ range })}`
    }
    return DATA_PATH
  }
  if (pathname === BROWSING_REVIEW_PATH) return DATA_PATH
  if (pathname.startsWith(`${AUTHORS_PATH}/`) && pathname.endsWith(AUTHOR_PROFILE_SUFFIX)) {
    return AUTHORS_PATH
  }
  if (
    pathname === MAINTENANCE_STORAGE_PATH ||
    pathname === MAINTENANCE_LOGS_PATH ||
    pathname === MAINTENANCE_FILES_PATH
  ) {
    return MAINTENANCE_PATH
  }
  if (
    pathname === MAINTENANCE_DUPLICATES_PATH ||
    pathname.startsWith(`${MAINTENANCE_FILES_PATH}/`) ||
    pathname === '/app/maintenance/trash'
  ) {
    return manageReturn(search).path
  }
  return HOME_PATH
}

function decodeURIComponentSafe(value: string): string {
  try {
    return decodeURIComponent(value)
  } catch {
    return value
  }
}

let sharedStack: HistoryStackState = { keys: [], index: 0 }

/** 仅由 AppShell 的 useLayoutEffect 同步更新全局唯一历史栈。 */
export function syncNavigationHistory(locationKey: string, navigationType: NavActionType): void {
  sharedStack = advanceHistoryStack(sharedStack, locationKey, navigationType, MAX_BACK_ENTRIES)
}

/** 测试或冷启动重置辅助。 */
export function resetNavigationHistory(initialKey?: string): void {
  sharedStack = initialKey ? { keys: [initialKey], index: 0 } : { keys: [], index: 0 }
}

/** 当前壳内历史是否存在可确认的前序条目。 */
export function canGoBackInApp(): boolean {
  return sharedStack.index > 0
}

/** 当前壳内历史是否存在可确认的后继条目。 */
export function canGoForwardInApp(): boolean {
  return sharedStack.index < sharedStack.keys.length - 1
}

function backWithoutOverlay({
  navigate,
  pathname,
  search = '',
  state,
  fallbackPath,
}: BackRequest): boolean {
  if (pathname === HOME_PATH) return false
  if (canGoBackInApp()) {
    void navigate(-1)
    return true
  }
  const target = fallbackPath ?? resolveLogicalParentPath(pathname, search, state)
  void navigate(target, { replace: true })
  return true
}

/**
 * 执行统一返回：
 * 1) 若存在打开的弹层/多选态，只关闭最顶层不退页；
 * 2) 首页为终点，不继续后退；
 * 3) 有壳内前序历史时走真 navigate(-1)；
 * 4) 无历史时 replace 回显式逻辑父路由，不压入重复历史也不退站外。
 */
export function performAppBack(req: BackRequest): boolean {
  if (dismissTopOverlay()) return true
  return backWithoutOverlay(req)
}

/**
 * 全局 Escape 键处理策略（供 AppShell 调用）：
 * 1) 优先消费最顶层弹层/多选态（即使处于 busy 锁定也返回 true 拦截穿透）；
 * 2) 未消费时仅在详情叠加层（isAssetDetailPath）退回底衬，普通页面不触发退页。
 */
export function handleAppEscape(req: BackRequest): boolean {
  if (dismissTopOverlay()) return true
  if (!isAssetDetailPath(req.pathname)) return false
  return backWithoutOverlay(req)
}

/** 执行统一前进：存在弹层时忽略以免穿透，否则仅在壳内已知前进历史存在时 navigate(1)。 */
export function performAppForward(navigate: NavigateLike): boolean {
  if (hasDismissableOverlay()) return false
  if (!canGoForwardInApp()) return false
  void navigate(1)
  return true
}
