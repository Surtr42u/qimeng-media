/**
 * 顶栏（64px）：非碰撞 3 段式流式 Grid（左=首页滑动胶囊，中=流式搜索框+Ctrl K 命令面板触发，
 * 右=桌面窗口控件）。
 * - 完整保留 data-qimeng-titlebar、data-qimeng-window-action 与 -webkit-app-region 桌面壳契约；
 * - tabs 与榜单周期行只在首页显示，统一走 SegmentedControl 滑动小胶囊；
 * - tab/周期收敛到 URL 参数（?tab=/period=）：TopBar 只写、HomePage 只读；
 * - 搜索框回车/点面板项进入搜索结果页（/app/search?q=），下拉双形态保持既有语义。
 */

import { useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import type { SearchSuggestion, SearchSuggestionType } from '@/api/generated'
import { SUGGEST_DEBOUNCE_MS, useDebouncedValue } from '@/hooks/use-debounced-value'
import { useRecommendSearchWords, useSearchSuggestions } from '@/hooks/use-suggestions'
import { HOME_TABS, RANK_PERIODS, parseHomeTab, parseRankPeriod, type HomeRankPeriod, type HomeTabKey } from '@/lib/home-tabs'
import { HOME_PATH, SEARCH_PATH } from '@/lib/route-keys'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { ChevronDownIcon, ClearIcon, SearchIcon, WinCloseIcon, WinMaxIcon, WinMinIcon } from './icons'

/** 搜索历史 localStorage 键名 */
const HISTORY_STORAGE_KEY = 'qimeng_search_history'
/** 历史条数上限（超出淘汰最旧） */
const HISTORY_MAX_ENTRIES = 20
/** 面板默认展示条数（超出收进「展开更多」） */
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

/** 推荐词去重：跨维同名（大小写不敏感）在 chip 流里只保留一个词 */
function uniqueNames(items: SearchSuggestion[]): string[] {
  const seen = new Set<string>()
  const names: string[] = []
  for (const item of items) {
    const key = item.name.trim().toLowerCase()
    if (!key || seen.has(key)) continue
    seen.add(key)
    names.push(item.name)
  }
  return names
}

export function TopBar({ onOpenCommandPalette }: { onOpenCommandPalette?: () => void }) {
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab = parseHomeTab(searchParams.get('tab'))

  const isHome = pathname === HOME_PATH
  const showRankPanel = isHome && activeTab === 'hot'
  const rankPeriod = parseRankPeriod(searchParams.get('period'))

  const [query, setQuery] = useState('')
  const [popOpen, setPopOpen] = useState(false)
  const [history, setHistory] = useState<string[]>(loadHistory)
  const [historyExpanded, setHistoryExpanded] = useState(false)
  const searchBoxRef = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  const suggestMode = popOpen && query.trim() !== ''

  const debouncedQuery = useDebouncedValue(query, SUGGEST_DEBOUNCE_MS)
  const {
    data: suggestions,
    isPending: suggestionsPending,
  } = useSearchSuggestions(debouncedQuery, popOpen)
  const {
    data: recoSuggestion,
    refetch: refetchRecommend,
    isFetching: recoFetching,
  } = useRecommendSearchWords(popOpen && !suggestMode)
  const recoWords = uniqueNames(recoSuggestion?.items ?? [])

  const homeTabOptions = useMemo(
    () => HOME_TABS.map((t) => ({ value: t.key, label: t.label })),
    [],
  )
  const rankPeriodOptions = useMemo(
    () => RANK_PERIODS.map((p) => ({ value: p.key, label: p.label })),
    [],
  )

  const enterSearch = (raw: string): void => {
    const q = raw.trim()
    if (!q) return
    setQuery(q)
    setPopOpen(false)
    inputRef.current?.blur()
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

  const switchTab = (key: HomeTabKey): void => {
    const next = new URLSearchParams(searchParams)
    if (key === 'recommend') next.delete('tab')
    else next.set('tab', key)
    if (key !== 'hot') next.delete('period')
    setSearchParams(next, { replace: true })
  }

  const visibleHistory = historyExpanded
    ? history
    : history.slice(0, HISTORY_VISIBLE_COUNT)

  const popContentProps = {
    className: 'search-pop search-pop--popper',
    side: 'bottom' as const,
    align: 'start' as const,
    sideOffset: 8,
    avoidCollisions: false,
    onOpenAutoFocus: (e: Event) => e.preventDefault(),
    onInteractOutside: (e: Event) => {
      if (searchBoxRef.current?.contains(e.target as Node)) e.preventDefault()
    },
  }

  return (
    <>
      <header className="header" data-qimeng-titlebar data-home={isHome ? '' : undefined}>
        <div className="header--left">
          {isHome ? (
            <SegmentedControl
              as="nav"
              role="group"
              size="md"
              ariaLabel="首页内容"
              className="header-tabs"
              options={homeTabOptions}
              value={activeTab}
              onChange={switchTab}
            />
          ) : null}
        </div>
        <div className="header--center">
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
                      <div className="pop-head">
                        <h3 className="pop-title">推荐搜索</h3>
                        {recoWords.length > 0 ? (
                          <button
                            className="pop-clear"
                            type="button"
                            disabled={recoFetching}
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={(e) => {
                              e.stopPropagation()
                              void refetchRecommend()
                            }}
                          >
                            {recoFetching ? '刷新中…' : '换一批'}
                          </button>
                        ) : null}
                      </div>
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
          {onOpenCommandPalette ? (
            <button
              type="button"
              className="cmdk-trigger"
              aria-label="打开命令面板"
              title="快速跳转与操作 (Ctrl+K)"
              onClick={onOpenCommandPalette}
            >
              <kbd>Ctrl K</kbd>
            </button>
          ) : null}
        </div>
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
          <SegmentedControl
            size="sm"
            role="group"
            ariaLabel="排行榜周期"
            className="rank-seg"
            options={rankPeriodOptions}
            value={rankPeriod}
            onChange={(period: HomeRankPeriod) => {
              const next = new URLSearchParams(searchParams)
              next.set('tab', 'hot')
              next.set('period', period)
              setSearchParams(next, { replace: true })
            }}
          />
        </div>
      ) : null}
    </>
  )
}
