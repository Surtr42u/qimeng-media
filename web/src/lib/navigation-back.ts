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
  /** 可选平行路径栈（pathname+search），用于识别 UpNextList 乒乓循环与跳过已删资产 */
  paths?: string[]
}

export type UpNextNavAction =
  | { kind: 'push' }
  | { kind: 'replace' }
  | { kind: 'pop'; delta: number }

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
  /** 跳过 LIFO 弹层消费（如删除确认弹窗同步关闭回调内直接离页，防 effect 清理滞后吞掉返回） */
  skipOverlays?: boolean
  /** 退回时跳过匹配的已删除路径（例如误叠重复已删项时越过它） */
  excludePathname?: string
}

const VALID_DATA_RANGES = new Set(['7d', '30d', '90d', 'all'])
const ASSET_EDIT_ROUTE_PREFIX = '/app/asset/'
const ASSET_EDIT_ROUTE_SUFFIX = '/edit'
const RANKS_ROUTE_PREFIX = '/app/ranks/'
const AUTHOR_PROFILE_SUFFIX = '/profile'

function stripSearch(path: string): string {
  const idx = path.indexOf('?')
  return idx >= 0 ? path.slice(0, idx) : path
}

/** 纯状态迁移：根据导航类型推进壳内历史栈（locationPath 缺省时不扩 paths 字段，保持既有调用兼容）。 */
export function advanceHistoryStack(
  current: HistoryStackState,
  locationKey: string,
  navigationType: NavActionType,
  maxEntries = MAX_BACK_ENTRIES,
  locationPath?: string,
): HistoryStackState {
  const trackPaths = locationPath !== undefined || current.paths !== undefined
  const currentPaths = current.paths
  const nextPath = locationPath ?? ''

  if (current.keys.length === 0) {
    return trackPaths
      ? { keys: [locationKey], index: 0, paths: [nextPath] }
      : { keys: [locationKey], index: 0 }
  }
  if (current.keys[current.index] === locationKey) {
    if (trackPaths && locationPath !== undefined && currentPaths && currentPaths[current.index] !== locationPath) {
      const paths = [...currentPaths]
      paths[current.index] = locationPath
      return { keys: current.keys, index: current.index, paths }
    }
    return current
  }
  if (navigationType === 'PUSH') {
    const keys = [...current.keys.slice(0, current.index + 1), locationKey].slice(-maxEntries)
    if (!trackPaths) return { keys, index: keys.length - 1 }
    const basePaths = currentPaths ?? current.keys.map(() => '')
    const paths = [...basePaths.slice(0, current.index + 1), nextPath].slice(-maxEntries)
    return { keys, index: keys.length - 1, paths }
  }
  if (navigationType === 'REPLACE') {
    const keys = [...current.keys]
    keys[current.index] = locationKey
    if (!trackPaths) return { keys, index: current.index }
    const paths = [...(currentPaths ?? current.keys.map(() => ''))]
    if (locationPath !== undefined) paths[current.index] = locationPath
    return { keys, index: current.index, paths }
  }
  const existing = current.keys.indexOf(locationKey)
  if (existing < 0) {
    return trackPaths
      ? { keys: [locationKey], index: 0, paths: [nextPath] }
      : { keys: [locationKey], index: 0 }
  }
  return trackPaths
    ? { keys: current.keys, index: existing, paths: currentPaths ?? current.keys.map(() => '') }
    : { keys: current.keys, index: existing }
}

/**
 * 「接下来播放」跳转决策（纯函数，T-07）：
 * - 在当前连续详情历史链中已存在同路径（含查询串）时返回 pop(delta)，直接折叠 A→B→A / A→B→C→A 乒乓循环；
 * - 若目标等于当前条目则返回 replace，避免原地重复入栈；
 * - 其余情况保留常规 push 逐步回溯语义。
 */
export function resolveUpNextAction(stack: HistoryStackState, targetPath: string): UpNextNavAction {
  const paths = stack.paths
  if (!paths || paths.length !== stack.keys.length || stack.index < 0 || stack.index >= paths.length) {
    return { kind: 'push' }
  }
  if (paths[stack.index] === targetPath) {
    return { kind: 'replace' }
  }
  for (let i = stack.index - 1; i >= 0; i -= 1) {
    const entryPath = paths[i]
    if (!isAssetDetailPath(stripSearch(entryPath))) break
    if (entryPath === targetPath) {
      return { kind: 'pop', delta: i - stack.index }
    }
  }
  return { kind: 'push' }
}

/** 退回时跳过已删除资产路径，计算安全历史步长；无可用前序条目返回 null。 */
export function resolveBackDeltaExcluding(stack: HistoryStackState, excludePathname: string): number | null {
  if (stack.index <= 0) return null
  const paths = stack.paths
  if (!paths || paths.length !== stack.keys.length) return -1
  for (let i = stack.index - 1; i >= 0; i -= 1) {
    if (stripSearch(paths[i]) !== excludePathname) {
      return i - stack.index
    }
  }
  return null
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
export function syncNavigationHistory(
  locationKey: string,
  navigationType: NavActionType,
  locationPath?: string,
): void {
  sharedStack = advanceHistoryStack(sharedStack, locationKey, navigationType, MAX_BACK_ENTRIES, locationPath)
}

/** 供 UpNextList 查询当前点击是否应折叠连续详情循环。 */
export function resolveUpNextNavigation(targetPath: string): UpNextNavAction {
  return resolveUpNextAction(sharedStack, targetPath)
}

/** 测试或冷启动重置辅助。 */
export function resetNavigationHistory(initialKey?: string, initialPath?: string): void {
  if (!initialKey) {
    sharedStack = { keys: [], index: 0 }
    return
  }
  sharedStack = initialPath !== undefined
    ? { keys: [initialKey], index: 0, paths: [initialPath] }
    : { keys: [initialKey], index: 0 }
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
  excludePathname,
}: BackRequest): boolean {
  if (pathname === HOME_PATH) return false
  if (excludePathname !== undefined) {
    const delta = resolveBackDeltaExcluding(sharedStack, excludePathname)
    if (delta !== null) {
      void navigate(delta)
      return true
    }
    const target = fallbackPath ?? resolveLogicalParentPath(pathname, search, state)
    void navigate(target, { replace: true })
    return true
  }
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
 * 1) 除非 skipOverlays=true，否则若存在打开的弹层/多选态，只关闭最顶层不退页；
 * 2) 首页为终点，不继续后退；
 * 3) 若指定 excludePathname（删后退出详情），跳过匹配路径后真回退或 replace 回逻辑父路由；
 * 4) 有壳内前序历史时走真 navigate(-1)；
 * 5) 无历史时 replace 回显式逻辑父路由，不压入重复历史也不退站外。
 */
export function performAppBack(req: BackRequest): boolean {
  if (!req.skipOverlays && dismissTopOverlay()) return true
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
