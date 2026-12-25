/**
 * 顶栏（75px）：左侧分类 tabs（推荐/cos/排行榜）+ 居中搜索框（含下拉面板）+
 * 右侧窗口控件（浏览器环境纯装饰）。
 * - tabs 与榜单周期行只在首页显示（原型拍板）：由当前路由推导，非 JS 手动显隐；
 * - tab/周期收敛到 URL 参数（?tab=/period=）：TopBar 只写、HomePage 只读，
 *   刷新/直达不丢态；排行榜 tab 激活时在顶栏下方渲染日/月/周/年榜周期行；
 * - 搜索框回车/点面板项进入搜索结果页（/app/search?q=）；
 * - 搜索历史 = localStorage（最多 20 条去重最新在前，打开面板显示前 8 条）；
 * - 下拉面板双形态（对齐旧版语义）：输入非空 = 补全列表（服务端六维候选，
 *   一行 = 搜索图标 + 名称 + 类型徽标，tag 子标签渲染「父名 · 子集」，点行即以 q 跨类搜）；
 *   输入为空 = 搜索历史 + 推荐搜索（recommend=1 加权+探索六维词，每次打开换一批）。
 */

import { useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import type { SearchSuggestion, SearchSuggestionType } from '@/api/generated'
import { SUGGEST_DEBOUNCE_MS, useDebouncedValue } from '@/hooks/use-debounced-value'
import { useRecommendSearchWords, useSearchSuggestions } from '@/hooks/use-suggestions'
import { HOME_TABS, RANK_PERIODS, parseRankPeriod } from '@/lib/home-tabs'
import { HOME_PATH, SEARCH_PATH } from '@/lib/route-keys'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { ChevronDownIcon, ClearIcon, SearchIcon, WinCloseIcon, WinMaxIcon, WinMinIcon } from './icons'

/** 搜索历史 localStorage 键名（本次接真引入，无协议联动） */
const HISTORY_STORAGE_KEY = 'qimeng_search_history'
/** 历史条数上限（超出淘汰最旧） */
const HISTORY_MAX_ENTRIES = 20
/** 面板默认展示条数（超出收进「展开更多」；MOCK 常量 SEARCH_HISTORY_VISIBLE_COUNT 已废弃） */
const HISTORY_VISIBLE_COUNT = 8

/** 补全候选维度 → 徽标文案（协议 SearchSuggestionType 六个法值，缺一不可） */
const SUGGEST_TYPE_LABELS: Record<SearchSuggestionType, string> = {
  source: '出处',
  character: '角色',
  cosAuthor: 'COS作者',
  cosWork: 'COS作品',
  author: '作者',
  tag: '标签',
}

/** 补全徽标：子/孙标签展示「{parentName} · 子集」，顶级标签展示「标签」 */
function formatSuggestionBadge(item: SearchSuggestion): string {
  if (item.type === 'tag' && item.parentName) {
    return `${item.parentName} · 子集`
  }
  return SUGGEST_TYPE_LABELS[item.type]
}

/** 读取搜索历史（localStorage 损坏/类型不对时回退空数组，不抛中断渲染） */
function loadHistory(): string[] {
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(HISTORY_STORAGE_KEY) ?? '[]')
    return Array.isArray(parsed) ? parsed.filter((w): w is string => typeof w === 'string') : []
  } catch {
    return []
  }
}

/** 写回搜索历史（去重最新在前 + 上限截断） */
function saveHistory(list: string[]): void {
  localStorage.setItem(HISTORY_STORAGE_KEY, JSON.stringify(list.slice(0, HISTORY_MAX_ENTRIES)))
}

/** 推荐词去重：跨维同名（作者与角色同名等）在 chip 流里只保留一个词 */
function uniqueNames(items: SearchSuggestion[]): string[] {
  const seen = new Set<string>()
  const names: string[] = []
  for (const item of items) {
    if (!seen.has(item.name)) {
      seen.add(item.name)
      names.push(item.name)
    }
  }
  return names
}

export function TopBar() {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = searchParams.get('tab') ?? 'recommend'

  // F2：首页判定走 route-keys HOME_PATH（路由键唯一来源，字面量已收敛）
  const isHome = pathname === HOME_PATH
  const showRankPanel = isHome && activeTab === 'hot'
  // 周期行当前值 = URL ?period=（URL 驱动，刷新/直达不丢态；缺省日榜）
  const rankPeriod = parseRankPeriod(searchParams.get('period'))

  // 搜索框状态：输入值 / 面板开关 / 历史块 / 历史展开
  const [query, setQuery] = useState('')
  const [popOpen, setPopOpen] = useState(false)
  const [history, setHistory] = useState<string[]>(loadHistory)
  const [historyExpanded, setHistoryExpanded] = useState(false)
  const searchBoxRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  // 下拉双形态开关：输入非空（trim 后）= 补全列表态；空 = 历史 + 推荐词态
  const suggestMode = popOpen && query.trim() !== ''

  // 补全数据：防抖后取数。响应按 queryKey 隔离，慢响应不会污染新词的结果
  // （TanStack 逐键缓存天然免乱序竞争，无需手动 AbortController）
  const debouncedQuery = useDebouncedValue(query, SUGGEST_DEBOUNCE_MS)
  const {
    data: suggestions,
    isPending: suggestionsPending,
  } = useSearchSuggestions(debouncedQuery, popOpen)
  // 推荐词只在空态面板需要（输入态切走即停取）
  const { data: recoSuggestion } = useRecommendSearchWords(popOpen && !suggestMode)
  const recoWords = uniqueNames(recoSuggestion?.items ?? [])

  // 点外/ESC 关闭由 radix Popover 接管（onOpenChange 受控）——原手写 document
  // click 委托监听已删；.search 包裹层内点击不关面板的语义见 PopoverContent
  // 的 onInteractOutside 守卫

  const enterSearch = (raw: string): void => {
    const q = raw.trim()
    if (!q) return
    setQuery(q) // 原型语义：点历史词进入结果页后词回写搜索框（并显示清除按钮）
    setPopOpen(false)
    inputRef.current?.blur()
    // 新词写入历史（去重置顶，最新在前），localStorage 同步
    const next = [q, ...history.filter((h) => h !== q)].slice(0, HISTORY_MAX_ENTRIES)
    saveHistory(next)
    setHistory(next)
    navigate(`${SEARCH_PATH}?q=${encodeURIComponent(q)}`)
  }

  const clearHistory = (): void => {
    localStorage.removeItem(HISTORY_STORAGE_KEY)
    setHistory([])
    setHistoryExpanded(false)
  }

  const switchTab = (key: string): void => {
    const next = new URLSearchParams(searchParams)
    if (key === 'recommend') next.delete('tab')
    else next.set('tab', key)
    // 周期只在排行榜态有意义：离开 hot 时清掉（原型：每次重新进入重置日榜，
    // 即不带 period 参数 = 日榜）
    if (key !== 'hot') next.delete('period')
    setSearchParams(next, { replace: true })
  }

  const visibleHistory = historyExpanded
    ? history
    : history.slice(0, HISTORY_VISIBLE_COUNT)

  // radix PopoverContent 公共参数 = 原手写 .search-pop 绝对定位的等价物：
  // anchor 是输入框本身（不是 .search 包裹层——后者含图标区域，居中会把面板
  // 带偏），面板与输入框左对齐且同宽（.search-pop--popper 取 anchor 宽度），
  // 下方 8px，不做碰撞翻转（原绝对定位从不翻转，窗口居中场景也到不了边）
  const popContentProps = {
    className: 'search-pop search-pop--popper',
    side: 'bottom' as const,
    align: 'start' as const,
    sideOffset: 8,
    avoidCollisions: false,
    // 打开不抢焦点：焦点留在输入框继续打字（radix 默认会把焦点移进面板）
    onOpenAutoFocus: (e: Event) => e.preventDefault(),
    // .search 包裹层内点击（定位光标/清空按钮）不关面板——对齐原手写
    // document click 委托只排除搜索框区域的语义；其余点外/ESC 交给 radix 关闭
    onInteractOutside: (e: Event) => {
      if (searchBoxRef.current?.contains(e.target as Node)) e.preventDefault()
    },
  }

  return (
    <>
      <header className="header" data-qimeng-titlebar data-home={isHome ? '' : undefined}>
        <div className="header--left">
          <nav className="tabs" aria-label="首页内容" hidden={!isHome}>
            {HOME_TABS.map((t) => (
              <button
                key={t.key}
                className={`tab${activeTab === t.key ? ' active' : ''}`}
                type="button"
                aria-pressed={activeTab === t.key}
                onClick={() => switchTab(t.key)}
              >
                {t.label}
              </button>
            ))}
          </nav>
        </div>
        <Popover open={popOpen} onOpenChange={setPopOpen}>
          <div className="search" ref={searchBoxRef}>
            <PopoverAnchor asChild>
              <input
                ref={inputRef}
                type="text"
                placeholder="搜索你感兴趣的视频"
                autoComplete="off"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                onFocus={() => setPopOpen(true)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') enterSearch(query)
                }}
              />
            </PopoverAnchor>
            <button
                className="search-clear"
                type="button"
                aria-label="清空搜索词"
                hidden={query.length === 0}
                onClick={() => {
                  setQuery('')
                  inputRef.current?.focus()
                }}
              >
                <ClearIcon />
              </button>
              <SearchIcon className="search-icon" />
              {popOpen ? (
                suggestMode ? (
                  <PopoverContent {...popContentProps}>
                    {suggestionsPending ? (
                      <p className="pop-suggest-hint">正在获取补全…</p>
                    ) : suggestions && suggestions.items.length > 0 ? (
                      <div className="pop-suggest-list">
                        {suggestions.items.map((item) => (
                          <button
                            key={`${item.type}|${item.parentName ?? ''}|${item.name}`}
                            className="pop-suggest-item"
                            type="button"
                            onClick={() => enterSearch(item.name)}
                          >
                            <SearchIcon className="pop-suggest-icon" />
                            <span className="pop-suggest-name">{item.name}</span>
                            <span className="pop-suggest-badge">{formatSuggestionBadge(item)}</span>
                          </button>
                        ))}
                      </div>
                    ) : (
                      <p className="pop-suggest-hint">没有匹配的补全</p>
                    )}
                  </PopoverContent>
                ) : (
                  <PopoverContent {...popContentProps}>
                    {history.length > 0 ? (
                      <div className="pop-block">
                        <div className="pop-head">
                          <h3 className="pop-title">搜索历史</h3>
                          <button
                            className="pop-clear"
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation()
                              clearHistory()
                            }}
                          >
                            清空
                          </button>
                        </div>
                        <div className="pop-history">
                          {visibleHistory.map((word) => (
                            <button
                              key={word}
                              className="pop-chip"
                              type="button"
                              onClick={() => enterSearch(word)}
                            >
                              {word}
                            </button>
                          ))}
                        </div>
                        {history.length > HISTORY_VISIBLE_COUNT ? (
                          <button
                            className="pop-more"
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation()
                              setHistoryExpanded((v) => !v)
                            }}
                          >
                            <span className="pop-more-text">{historyExpanded ? '收起' : '展开更多'}</span>
                            <ChevronDownIcon />
                          </button>
                        ) : null}
                      </div>
                    ) : null}
                    <div className="pop-block">
                      <h3 className="pop-title">推荐搜索</h3>
                      {recoWords.length > 0 ? (
                        <div className="pop-history">
                          {recoWords.map((word) => (
                            <button
                              key={word}
                              className="pop-chip"
                              type="button"
                              onClick={() => enterSearch(word)}
                            >
                              {word}
                            </button>
                          ))}
                        </div>
                      ) : (
                        <p className="pop-reco-hint">暂无推荐词——先扫描媒体库生成补全索引</p>
                      )}
                    </div>
                  </PopoverContent>
                )
              ) : null}
            </div>
        </Popover>
        <div className="header--right">
          <div className="win-controls">
            {/* 动作属性是 desktop/src-tauri/src/titlebar.js 的稳定契约；保留旧 title/class
                兼容尚未更新的桌面壳。兼容期内不改旧文案，样式不参与新壳动作分派。 */}
            <button className="win-btn" data-qimeng-window-action="minimize" title="最小化" type="button"><WinMinIcon /></button>
            <button className="win-btn" data-qimeng-window-action="maximize" title="最大化" type="button"><WinMaxIcon /></button>
            <button className="win-btn" data-qimeng-window-action="close" title="关闭" type="button"><WinCloseIcon /></button>
          </div>
        </div>
      </header>
      {showRankPanel ? (
        <div className="rank-panel">
          <div className="rank-tabs">
            {RANK_PERIODS.map((p) => (
              <button
                key={p.key}
                className={`rank-tab${rankPeriod === p.key ? ' active' : ''}`}
                type="button"
                onClick={() => {
                  const next = new URLSearchParams(searchParams)
                  next.set('tab', 'hot')
                  next.set('period', p.key)
                  setSearchParams(next, { replace: true })
                }}
              >
                {p.label}
              </button>
            ))}
          </div>
        </div>
      ) : null}
    </>
  )
}
