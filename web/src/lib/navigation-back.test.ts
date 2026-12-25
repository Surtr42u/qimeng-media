import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  advanceHistoryStack,
  canGoBackInApp,
  canGoForwardInApp,
  handleAppEscape,
  performAppBack,
  performAppForward,
  resetNavigationHistory,
  resolveBackDeltaExcluding,
  resolveLogicalParentPath,
  resolveUpNextAction,
  resolveUpNextNavigation,
  syncNavigationHistory,
  type NavigateLike,
} from './navigation-back'
import { registerDismissHandler } from './overlay-dismiss'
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
} from './route-keys'

function createNavigateMock() {
  const fn = vi.fn()
  return fn as unknown as NavigateLike & ReturnType<typeof vi.fn>
}

afterEach(() => {
  resetNavigationHistory()
})

describe('navigation-back 统一历史与返回调度（BL-NAV-1）', () => {
  it('advanceHistoryStack 正确处理 PUSH / REPLACE / POP 与容量上限', () => {
    const s0 = advanceHistoryStack({ keys: [], index: 0 }, 'k0', 'POP', 3)
    expect(s0).toEqual({ keys: ['k0'], index: 0 })

    const s1 = advanceHistoryStack(s0, 'k1', 'PUSH', 3)
    const s2 = advanceHistoryStack(s1, 'k2', 'PUSH', 3)
    expect(s2).toEqual({ keys: ['k0', 'k1', 'k2'], index: 2 })

    const sBack = advanceHistoryStack(s2, 'k1', 'POP', 3)
    expect(sBack).toEqual({ keys: ['k0', 'k1', 'k2'], index: 1 })

    const sReplaced = advanceHistoryStack(sBack, 'k1b', 'REPLACE', 3)
    expect(sReplaced).toEqual({ keys: ['k0', 'k1b', 'k2'], index: 1 })

    // 从中间 PUSH 会截断旧前进历史并保持上限
    const sBranch = advanceHistoryStack(sReplaced, 'k3', 'PUSH', 3)
    expect(sBranch).toEqual({ keys: ['k0', 'k1b', 'k3'], index: 2 })

    const sCapped = advanceHistoryStack(sBranch, 'k4', 'PUSH', 3)
    expect(sCapped).toEqual({ keys: ['k1b', 'k3', 'k4'], index: 2 })

    // 未知 POP 键（刷新/外链）重置为单条目
    expect(advanceHistoryStack(sCapped, 'ext', 'POP', 3)).toEqual({ keys: ['ext'], index: 0 })
  })

  it('resolveLogicalParentPath 覆盖主要子页与直达兜底', () => {
    expect(resolveLogicalParentPath(HOME_PATH)).toBe(HOME_PATH)
    expect(resolveLogicalParentPath(assetDetail('a1'), '', { backdrop: MAINTENANCE_DUPLICATES_PATH })).toBe(
      MAINTENANCE_DUPLICATES_PATH,
    )
    expect(resolveLogicalParentPath(assetDetail('a1'))).toBe(HOME_PATH)
    expect(resolveLogicalParentPath('/app/asset/a%201/edit')).toBe('/app/asset/a%201')
    expect(resolveLogicalParentPath('/app/ranks/content', '?range=30d')).toBe(`${DATA_PATH}?range=30d`)
    expect(resolveLogicalParentPath('/app/ranks/content', '?range=invalid')).toBe(DATA_PATH)
    expect(resolveLogicalParentPath(BROWSING_REVIEW_PATH)).toBe(DATA_PATH)
    expect(resolveLogicalParentPath(`${AUTHORS_PATH}/u1/profile`)).toBe(AUTHORS_PATH)
    expect(resolveLogicalParentPath(MAINTENANCE_STORAGE_PATH)).toBe(MAINTENANCE_PATH)
    expect(resolveLogicalParentPath(MAINTENANCE_LOGS_PATH)).toBe(MAINTENANCE_PATH)
    expect(resolveLogicalParentPath(MAINTENANCE_FILES_PATH)).toBe(MAINTENANCE_PATH)
    expect(resolveLogicalParentPath(MAINTENANCE_DUPLICATES_PATH)).toBe(MAINTENANCE_FILES_PATH)
    expect(resolveLogicalParentPath(MAINTENANCE_DUPLICATES_PATH, '?from=service')).toBe(MAINTENANCE_PATH)
    expect(resolveLogicalParentPath('/app/maintenance/trash')).toBe(MAINTENANCE_FILES_PATH)
    expect(resolveLogicalParentPath('/app/maintenance/trash', '?from=service')).toBe(MAINTENANCE_PATH)
    expect(resolveLogicalParentPath('/app/settings')).toBe(HOME_PATH)
  })

  it('弹层优先关闭，不触发页面返回或前进穿透', () => {
    resetNavigationHistory('k0')
    syncNavigationHistory('k1', 'PUSH')
    const navigate = createNavigateMock()
    const dismiss = vi.fn()
    const unregister = registerDismissHandler(dismiss)

    expect(performAppBack({ navigate, pathname: '/app/maintenance/duplicates' })).toBe(true)
    expect(dismiss).toHaveBeenCalledTimes(1)
    expect(navigate).not.toHaveBeenCalled()

    syncNavigationHistory('k0', 'POP')
    expect(canGoForwardInApp()).toBe(true)
    expect(performAppForward(navigate)).toBe(false)
    expect(navigate).not.toHaveBeenCalled()

    unregister()
    expect(performAppForward(navigate)).toBe(true)
    expect(navigate).toHaveBeenCalledWith(1)
  })

  it('有壳内历史走 navigate(-1)，无历史 replace 回落父路由，首页终点不退', () => {
    resetNavigationHistory('k0')
    syncNavigationHistory('k1', 'PUSH')
    const navigate = createNavigateMock()

    expect(canGoBackInApp()).toBe(true)
    expect(performAppBack({ navigate, pathname: '/app/asset/a1/edit', fallbackPath: assetDetail('a1') })).toBe(true)
    expect(navigate).toHaveBeenCalledWith(-1)

    navigate.mockClear()
    resetNavigationHistory('only')
    expect(canGoBackInApp()).toBe(false)
    expect(performAppBack({ navigate, pathname: '/app/ranks/content', search: '?range=7d' })).toBe(true)
    expect(navigate).toHaveBeenCalledWith(`${DATA_PATH}?range=7d`, { replace: true })

    navigate.mockClear()
    expect(performAppBack({ navigate, pathname: HOME_PATH })).toBe(false)
    expect(navigate).not.toHaveBeenCalled()
  })

  it('handleAppEscape 优先消费弹层/多选态（含 busy 锁定），且不重复调用拒绝型处理器', () => {
    resetNavigationHistory('k0')
    syncNavigationHistory('k1', 'PUSH')
    const navigate = createNavigateMock()

    const busyOverlay = vi.fn(() => true)
    const unregisterBusy = registerDismissHandler(busyOverlay)
    try {
      expect(handleAppEscape({ navigate, pathname: '/app/maintenance/files' })).toBe(true)
      expect(busyOverlay).toHaveBeenCalledTimes(1)
      expect(navigate).not.toHaveBeenCalled()

      expect(handleAppEscape({ navigate, pathname: assetDetail('a1') })).toBe(true)
      expect(busyOverlay).toHaveBeenCalledTimes(2)
      expect(navigate).not.toHaveBeenCalled()
    } finally {
      unregisterBusy()
    }

    const declined = vi.fn(() => false)
    const unregisterDeclined = registerDismissHandler(declined)
    try {
      expect(handleAppEscape({ navigate, pathname: assetDetail('a1'), state: { backdrop: MAINTENANCE_DUPLICATES_PATH } })).toBe(true)
      expect(declined).toHaveBeenCalledTimes(1)
      expect(navigate).toHaveBeenCalledWith(-1)
    } finally {
      unregisterDeclined()
    }
  })

  it('handleAppEscape 仅在详情叠加层无弹层时退回底衬，普通页面不触发离页后退', () => {
    resetNavigationHistory('k0')
    syncNavigationHistory('k1', 'PUSH')
    const navigate = createNavigateMock()

    // 普通页面按 Esc：即使有壳内历史也不退页
    expect(handleAppEscape({ navigate, pathname: '/app/albums' })).toBe(false)
    expect(handleAppEscape({ navigate, pathname: MAINTENANCE_FILES_PATH })).toBe(false)
    expect(handleAppEscape({ navigate, pathname: MAINTENANCE_DUPLICATES_PATH })).toBe(false)
    expect(handleAppEscape({ navigate, pathname: '/app/asset/a1/edit' })).toBe(false)
    expect(navigate).not.toHaveBeenCalled()

    // 侧键 / Alt+← 契约（performAppBack）仍可在普通页面退回上一页
    expect(performAppBack({ navigate, pathname: MAINTENANCE_FILES_PATH })).toBe(true)
    expect(navigate).toHaveBeenCalledWith(-1)

    // 详情叠加层按 Esc：有历史走 navigate(-1)，无历史 replace 回底衬
    navigate.mockClear()
    expect(handleAppEscape({ navigate, pathname: assetDetail('a1'), state: { backdrop: MAINTENANCE_DUPLICATES_PATH } })).toBe(true)
    expect(navigate).toHaveBeenCalledWith(-1)

    navigate.mockClear()
    resetNavigationHistory('direct-detail')
    expect(handleAppEscape({ navigate, pathname: assetDetail('a1'), state: { backdrop: MAINTENANCE_DUPLICATES_PATH } })).toBe(true)
    expect(navigate).toHaveBeenCalledWith(MAINTENANCE_DUPLICATES_PATH, { replace: true })
  })

  it('T-07：UpNextList 乒乓循环折叠与 goNeighbor replace 一步直回上级列表', () => {
    resetNavigationHistory('k-dup', MAINTENANCE_DUPLICATES_PATH)
    syncNavigationHistory('k-a1', 'PUSH', assetDetail('a1'))
    // 模拟 goNeighbor 使用 replace 反复 1↔2 对比
    syncNavigationHistory('k-a2', 'REPLACE', assetDetail('a2'))
    syncNavigationHistory('k-a1b', 'REPLACE', assetDetail('a1'))

    const navigate = createNavigateMock()
    expect(performAppBack({ navigate, pathname: assetDetail('a1'), state: { backdrop: MAINTENANCE_DUPLICATES_PATH } })).toBe(true)
    expect(navigate).toHaveBeenCalledWith(-1)

    // 模拟 UpNextList：home → A → B，再点 A 应 pop(-1) 而非重复 push A
    resetNavigationHistory('k-home', HOME_PATH)
    syncNavigationHistory('k-a', 'PUSH', `${assetDetail('a')}?tab=cos`)
    syncNavigationHistory('k-b', 'PUSH', `${assetDetail('b')}?tab=cos`)
    expect(resolveUpNextNavigation(`${assetDetail('a')}?tab=cos`)).toEqual({ kind: 'pop', delta: -1 })
    expect(resolveUpNextNavigation(`${assetDetail('c')}?tab=cos`)).toEqual({ kind: 'push' })
    expect(resolveUpNextNavigation(`${assetDetail('b')}?tab=cos`)).toEqual({ kind: 'replace' })

    // 多跳详情循环 A → B → C → A 直接折叠回 A；跨列表边界不折叠
    const cycleStack = {
      keys: ['k0', 'k1', 'k2', 'k3'],
      index: 3,
      paths: [HOME_PATH, assetDetail('a'), assetDetail('b'), assetDetail('c')],
    }
    expect(resolveUpNextAction(cycleStack, assetDetail('a'))).toEqual({ kind: 'pop', delta: -2 })
    const crossListStack = {
      keys: ['k0', 'k1', 'k2'],
      index: 2,
      paths: [assetDetail('a'), MAINTENANCE_DUPLICATES_PATH, assetDetail('b')],
    }
    expect(resolveUpNextAction(crossListStack, assetDetail('a'))).toEqual({ kind: 'push' })
  })

  it('T-07：删除资产后跳过关闭中的确认弹窗与同路径残余条目', () => {
    resetNavigationHistory('k-dup', MAINTENANCE_DUPLICATES_PATH)
    syncNavigationHistory('k-a1', 'PUSH', assetDetail('a1'))
    syncNavigationHistory('k-a2', 'PUSH', assetDetail('a1'))
    const navigate = createNavigateMock()
    const busyConfirm = vi.fn(() => true)
    const unregister = registerDismissHandler(busyConfirm)
    try {
      expect(resolveBackDeltaExcluding({
        keys: ['k-dup', 'k-a1', 'k-a2'],
        index: 2,
        paths: [MAINTENANCE_DUPLICATES_PATH, assetDetail('a1'), assetDetail('a1')],
      }, assetDetail('a1'))).toBe(-2)

      expect(
        performAppBack({
          navigate,
          pathname: assetDetail('a1'),
          state: { backdrop: MAINTENANCE_DUPLICATES_PATH },
          skipOverlays: true,
          excludePathname: assetDetail('a1'),
        }),
      ).toBe(true)
      expect(busyConfirm).not.toHaveBeenCalled()
      expect(navigate).toHaveBeenCalledWith(-2)
    } finally {
      unregister()
    }

    // 直达冷启动删资产：无前序历史则 replace 回底衬
    navigate.mockClear()
    resetNavigationHistory('direct', assetDetail('a1'))
    expect(
      performAppBack({
        navigate,
        pathname: assetDetail('a1'),
        state: { backdrop: MAINTENANCE_DUPLICATES_PATH },
        skipOverlays: true,
        excludePathname: assetDetail('a1'),
      }),
    ).toBe(true)
    expect(navigate).toHaveBeenCalledWith(MAINTENANCE_DUPLICATES_PATH, { replace: true })
  })
})
