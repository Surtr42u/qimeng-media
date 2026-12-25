/**
 * 应用壳层：侧栏 + 顶栏 + 内容区（路由出口）+ 右下角悬浮刷新（详情叠加期
 * 隐藏，见下方 overlayOpen 注释）。
 * 真导航（非同一叠加对内切换）时内容区滚回顶部（原型 showPage 的 scrollTop=0
 * 语义 → 路由 pathname 驱动；叠加组门见下方 F5 注释）。
 */

import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Outlet, useLocation, useNavigate, useNavigationType } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { isEditableTarget } from '@/lib/desktop-window'
import {
  MAX_BACK_ENTRIES,
  handleAppEscape,
  performAppBack,
  performAppForward,
  syncNavigationHistory,
} from '@/lib/navigation-back'
import { HOME_PATH, isAssetDetailPath, listKeyFromPath, readBackdropKey } from '@/lib/route-keys'
import { CommandPalette } from './CommandPalette'
import { ShellRefreshContext } from './refresh-context'
import { Sidebar } from './Sidebar'
import { TopBar } from './TopBar'
import { RefreshIcon, BackTopIcon } from './icons'

declare global {
  interface Window {
    __QIMENG_NAV_BACK__?: () => boolean
    __QIMENG_NAV_FORWARD__?: () => boolean
  }
}

/** 内容区滚动超过该值（布局像素）显示「回到顶部」按钮（阈值用户授权实现自定） */
const BACK_TOP_THRESHOLD = 400

function rememberScrollPosition(store: Map<string, number>, key: string, top: number): void {
  store.delete(key)
  store.set(key, top)
  while (store.size > MAX_BACK_ENTRIES) {
    const oldest = store.keys().next().value
    if (oldest === undefined) break
    store.delete(oldest)
  }
}

export function AppShell() {
  const { key: locationKey, pathname, search, state: navState } = useLocation()
  const navigationType = useNavigationType()
  const navigate = useNavigate()
  const contentRef = useRef<HTMLElement>(null)
  const queryClient = useQueryClient()
  const [spinning, setSpinning] = useState(false)
  const [showBackTop, setShowBackTop] = useState(false)
  const [cmdkOpen, setCmdkOpen] = useState(false)
  // 刷新信号（context 版，原 window CustomEvent 'qm:refresh'）：数值递增即
  // 「刷新按钮被按过一次」，经 ShellRefreshContext 下发给叠加组内的首页 tab
  // （消费方 useShellRefresh——HomePage 推荐/cos 换 seed、热榜重置分页）
  const [refreshTick, setRefreshTick] = useState(0)

  // 全局单源历史栈同步（BL-NAV-1）：必须早于子组件点击/返回动作完成更新。
  useLayoutEffect(() => {
    syncNavigationHistory(locationKey, navigationType, `${pathname}${search}`)
  }, [locationKey, navigationType, pathname, search])

  // 持有最新路由信息供全局 Esc 与桌面壳侧键契约读取，避免反复重绑监听器。
  const navContextRef = useRef({ navigate, pathname, search, state: navState })
  useEffect(() => {
    navContextRef.current = { navigate, pathname, search, state: navState }
  })

  useEffect(() => {
    window.__QIMENG_NAV_BACK__ = () => {
      const ctx = navContextRef.current
      return performAppBack({
        navigate: ctx.navigate,
        pathname: ctx.pathname,
        search: ctx.search,
        state: ctx.state,
      })
    }
    window.__QIMENG_NAV_FORWARD__ = () => performAppForward(navContextRef.current.navigate)

    const onKeyDown = (event: KeyboardEvent): void => {
      if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing) return
      if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return
      if (isEditableTarget(event.target) || isEditableTarget(document.activeElement)) return
      const ctx = navContextRef.current
      if (handleAppEscape({ navigate: ctx.navigate, pathname: ctx.pathname, search: ctx.search, state: ctx.state })) {
        event.preventDefault()
        event.stopPropagation()
      }
    }
    window.addEventListener('keydown', onKeyDown)
    return () => {
      window.removeEventListener('keydown', onKeyDown)
      delete window.__QIMENG_NAV_BACK__
      delete window.__QIMENG_NAV_FORWARD__
    }
  }, [])

  // F5 / BL-DUP-1 / BL-NAV-1 滚动恢复门：
  // (1) 进/驻详情（列表→详情、详情→详情）不复位 .content——保留底衬列表 scrollTop；
  // (2) 离开详情返回底衬（含 HOME/ALBUMS/MINE/SEARCH/MAINTENANCE_DUPLICATES）不复位；
  // (3) 普通列表内 POP 返回时按 location.key 恢复离开前滚动位，不误跳回顶部；
  // (4) 真前向导航复位回顶。
  const prevPathnameRef = useRef<string | null>(null)
  const prevKeyRef = useRef<string | null>(null)
  const prevStateRef = useRef<unknown>(null)
  const lastScrollTopRef = useRef(0)
  const scrollPositionsRef = useRef(new Map<string, number>())

  useEffect(() => {
    const prev = prevPathnameRef.current
    const prevKey = prevKeyRef.current
    const prevState = prevStateRef.current
    if (prev !== null && prevKey !== null && !isAssetDetailPath(prev)) {
      rememberScrollPosition(scrollPositionsRef.current, prevKey, lastScrollTopRef.current)
    }
    prevPathnameRef.current = pathname
    prevKeyRef.current = locationKey
    prevStateRef.current = navState

    if (isAssetDetailPath(pathname)) return
    if (prev !== null && isAssetDetailPath(prev)) {
      const backdrop = readBackdropKey(prevState) ?? HOME_PATH
      if (backdrop === listKeyFromPath(pathname)) return
    }
    if (navigationType === 'POP' && scrollPositionsRef.current.has(locationKey)) {
      const savedTop = scrollPositionsRef.current.get(locationKey) ?? 0
      lastScrollTopRef.current = savedTop
      contentRef.current?.scrollTo(0, savedTop)
      return
    }
    lastScrollTopRef.current = 0
    contentRef.current?.scrollTo(0, 0)
  }, [locationKey, navigationType, pathname, navState])

  // 详情叠加打开期间 .content 不再滚动，回顶部按钮失去意义且悬浮在覆盖层上；
  // 刷新 FAB 同门（F7 2026-09-08 用户拍板，推翻 E5「FAB 浮于查看器系有意」
  // 约定）：详情叠加期不渲染——图片查看器只能在详情叠加内打开，叠加期隐藏
  // 即查看器期不可达、不可点
  const overlayOpen = isAssetDetailPath(pathname)
  const showBackTopFab = showBackTop && !overlayOpen

  // 滚动容器是 .content（window 不滚），显隐跟随其 scrollTop；切页 scrollTo(0,0) 会触发
  // scroll 事件使按钮自动隐藏，已在顶部时无事件且状态本就为隐藏，无泄漏路径
  useEffect(() => {
    const el = contentRef.current
    if (!el) return
    const onScroll = (): void => {
      if (!isAssetDetailPath(navContextRef.current.pathname)) {
        lastScrollTopRef.current = el.scrollTop
      }
      setShowBackTop(el.scrollTop > BACK_TOP_THRESHOLD)
    }
    el.addEventListener('scroll', onScroll, { passive: true })
    return () => el.removeEventListener('scroll', onScroll)
  }, [])

  const backToTop = (): void => {
    contentRef.current?.scrollTo({ top: 0, behavior: 'smooth' })
  }

  const refresh = (): void => {
    // 真实刷新，两条通道分工：
    // 1) invalidateQueries：失效全部查询缓存，负责普通页面（媒体/人物/设置等）的数据重拉；
    // 2) ShellRefreshContext tick：HomePage 监听此信号执行旧版 refreshSeed++ 全量重排
    //    语义（首页三 tab 数据多与旧值相同，invalidate 后无可见变化，故需要显式重排
    //    信号——推荐/cos 换 seed 全量重排并回第一页、热榜重置分页重拉；TanStack 的
    //    invalidate/resetQueries 均覆盖不了「同 seed 重取可复现、分页需归零」这两点）。
    void queryClient.invalidateQueries()
    setRefreshTick((n) => n + 1)
    setSpinning(false)
    requestAnimationFrame(() => setSpinning(true))
  }

  return (
    <ShellRefreshContext.Provider value={refreshTick}>
      <div className="layout">
        <Sidebar />
        <div className="main">
          <TopBar onOpenCommandPalette={() => setCmdkOpen(true)} />
          <main className="content" ref={contentRef}>
            <Outlet />
          </main>
        </div>
        <CommandPalette open={cmdkOpen} onOpenChange={setCmdkOpen} onRefresh={refresh} />
        {/* F7：详情叠加期（含其上打开的图片查看器期）条件卸载，不渲染即不可点
            （不用 hidden 属性——.layout .refresh-fab 的 display:flex 会压过
            [hidden] 的 UA display:none，见 prototype.css .page[hidden] 同款坑） */}
        {!overlayOpen && (
          <button
            className={`refresh-fab${spinning ? ' spinning' : ''}`}
            title="刷新"
            type="button"
            onClick={refresh}
            onAnimationEnd={() => setSpinning(false)}
          >
            <RefreshIcon />
          </button>
        )}
        <button
          className={`backtop-fab${showBackTopFab ? ' shown' : ''}`}
          title="回到顶部"
          type="button"
          onClick={backToTop}
          tabIndex={showBackTopFab ? 0 : -1}
        >
          <BackTopIcon />
          <p>顶部</p>
        </button>
      </div>
    </ShellRefreshContext.Provider>
  )
}
