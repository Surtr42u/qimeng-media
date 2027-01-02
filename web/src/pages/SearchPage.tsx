import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import { ChevronDown, X } from 'lucide-react'
import { MediaCard } from '@/components/media/MediaCard'
import { InfiniteTail } from '@/components/media/InfiniteTail'
import { PanelFilters } from '@/components/filters/PanelFilters'
import { Pill } from '@/components/ui/pill'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { SkeletonGrid } from '@/components/ui/skeleton-grid'
import { useAutoMore } from '@/hooks/use-auto-more'
import { panelAssetParams, usePanelFilters } from '@/hooks/use-panel-filters'
import {
  searchAssetToCard,
  useAssetFacets,
  useAssetsInfinite,
  type AssetListParams,
} from '@/hooks/use-assets'
import { DEFAULT_PAGE_SIZE } from '@/lib/constants'
import {
  buildPanelSummaryChips,
  countActivePanelFilters,
  type FilterSummaryChip,
} from '@/lib/filter-summary'
import {
  SEARCH_PATH,
  assetDetail,
  assetDetailNavState,
  buildAssetNavContext,
} from '@/lib/route-keys'
import { partitionKey } from '@/lib/search-mapping'
import {
  PARTITION_OPTIONS,
  SEARCH_TYPE_OPTIONS,
  TYPE_TO_MEDIA,
  parseSearchPageParams,
  writeSearchPageParams,
  type SearchPageState,
  type SearchTypeOption,
} from './search-state'

type FilterMode = 'dims' | 'more'

/**
 * 搜索结果页：类型 tab + 紧凑两行轻玻璃筛选条（第 1 行=滑动小胶囊「分类维度 | 更多筛选」+
 * 已选摘要芯片 + 折叠钮；第 2 行=当前激活子面板，两面板互斥不堆叠）。
 */
export default function SearchPage() {
  const navigate = useNavigate()
  const { pathname, search } = useLocation()
  const [, setSearchParams] = useSearchParams()
  const [activeSearch, setActiveSearch] = useState(() => (pathname === SEARCH_PATH ? search : ''))
  if (pathname === SEARCH_PATH && activeSearch !== search) {
    setActiveSearch(search)
  }
  const params = useMemo(() => new URLSearchParams(activeSearch), [activeSearch])
  const q = (params.get('q') ?? '').trim()
  const page = useMemo(() => parseSearchPageParams(params), [params])
  const [filterMode, setFilterMode] = useState<FilterMode>('dims')
  const [drawerOpen, setDrawerOpen] = useState(true)
  const panel = usePanelFilters(TYPE_TO_MEDIA[page.type], { enabled: drawerOpen && filterMode === 'more' })

  const pk = partitionKey(page.partition)
  const { data: facets } = useAssetFacets({ partition: pk })
  const totalVideo = facets?.types.find((b) => b.key === 'video')?.fileCount ?? 0
  const totalAnimated = facets?.types.find((b) => b.key === 'animated_image')?.fileCount ?? 0
  const totalImage = facets?.types.find((b) => b.key === 'image')?.fileCount ?? 0

  const [prevQ, setPrevQ] = useState(q)
  if (prevQ !== q) {
    setPrevQ(q)
    setFilterMode('dims')
    setDrawerOpen(true)
    panel.reset()
  }

  const setPageField = useCallback(
    <K extends keyof SearchPageState>(key: K, value: SearchPageState[K]) => {
      setSearchParams(
        (prev) => writeSearchPageParams(prev, { ...parseSearchPageParams(prev), [key]: value }),
        { replace: true },
      )
    },
    [setSearchParams],
  )

  const listParams = useMemo<AssetListParams>(() => {
    const p: AssetListParams = { q, limit: DEFAULT_PAGE_SIZE, ...panelAssetParams(panel.state) }
    if (page.partition === 'COS') p.cosOnly = true
    else if (page.partition === '全部') p.includeCos = true
    const mt = TYPE_TO_MEDIA[page.type]
    if (mt) p.mediaType = mt
    return p
  }, [q, page, panel.state])

  const { data: pages, isLoading, isFetchingNextPage, isPlaceholderData, fetchNextPage, hasNextPage, isError } = useAssetsInfinite(listParams, q !== '')
  const items = useMemo(() => pages?.pages.flatMap((pg) => pg.items ?? []) ?? [], [pages])

  const searchNav = useMemo(() => buildAssetNavContext(items), [items])
  const searchNavRef = useRef(searchNav)
  useEffect(() => {
    searchNavRef.current = searchNav
  }, [searchNav])
  const openCard = useCallback(
    (id?: string) => {
      if (!id) return
      const state = assetDetailNavState(searchNavRef.current, id, SEARCH_PATH)
      navigate(assetDetail(id), state ? { state } : undefined)
    },
    [navigate],
  )

  const [settledQ, setSettledQ] = useState(q)
  const newSearchPending = isPlaceholderData && settledQ !== q
  if (!isPlaceholderData && settledQ !== q) setSettledQ(q)

  const sentinelRef = useAutoMore(
    q !== '' && hasNextPage && !isError && !isFetchingNextPage && !isPlaceholderData,
    () => {
      if (!isFetchingNextPage && !isPlaceholderData) void fetchNextPage()
    },
  )

  const typeTabs = useMemo(() => {
    const totals: Record<SearchTypeOption, number | undefined> = {
      综合: undefined,
      视频: totalVideo,
      动图: totalAnimated,
      图片: totalImage,
    }
    return SEARCH_TYPE_OPTIONS.map((label) => ({ label, total: totals[label] }))
  }, [totalVideo, totalAnimated, totalImage])

  const panelActiveCount = useMemo(() => countActivePanelFilters(panel.state), [panel.state])
  const summaryChips = useMemo<FilterSummaryChip[]>(() => {
    const chips: FilterSummaryChip[] = []
    if (page.partition !== '全部') {
      chips.push({ key: 'partition', label: `分区: ${page.partition}`, kind: 'partition' })
    }
    return [...chips, ...buildPanelSummaryChips(panel.state, panel.tagPool)]
  }, [page.partition, panel.state, panel.tagPool])

  const removeChip = (chip: FilterSummaryChip): void => {
    switch (chip.kind) {
      case 'partition':
        setPageField('partition', '全部')
        break
      case 'sort':
        panel.setFilter('sort', '默认')
        break
      case 'order':
        panel.setFilter('order', '降序')
        break
      case 'plays':
        panel.setFilter('plays', '全部')
        break
      case 'size':
        panel.setFilter('size', '全部')
        break
      case 'time':
        panel.setFilter('time', '全部')
        break
      case 'tag':
        panel.removeTag(chip.tagId)
        break
      default:
        break
    }
  }

  const modeOptions = useMemo(
    () => [
      { value: 'dims' as const, label: '分类维度', ariaLabel: '分类维度' },
      {
        value: 'more' as const,
        label: '更多筛选',
        ariaLabel: '更多筛选',
        badge: panelActiveCount > 0 ? panelActiveCount : undefined,
      },
    ],
    [panelActiveCount],
  )

  const handleModeChange = (next: FilterMode): void => {
    if (next === filterMode) {
      setDrawerOpen((open) => !open)
      return
    }
    setFilterMode(next)
    setDrawerOpen(true)
  }

  return (
    <div className="page" id="page-search">
      <div className="stype-row">
        {typeTabs.map((t) => (
          <button
            key={t.label}
            type="button"
            className={`stype${page.type === t.label ? ' active' : ''}`}
            data-stype={t.label}
            onClick={() => setPageField('type', t.label)}
          >
            {t.label}
            {t.total !== undefined ? <span className="stype-count">{t.total}</span> : null}
          </button>
        ))}
      </div>
      <section className="filter-card">
        <div className="filter-bar-head">
          <SegmentedControl
            size="sm"
            role="group"
            ariaLabel="筛选面板模式"
            options={modeOptions}
            value={filterMode}
            allowReselect
            showIndicator={drawerOpen}
            onChange={handleModeChange}
          />
          <div className="filter-bar-meta">
            {summaryChips.length > 0 ? (
              <div className="filter-summary-chips" role="group" aria-label="已选筛选条件">
                {summaryChips.map((chip) => (
                  <button
                    key={chip.key}
                    type="button"
                    className="filter-chip"
                    aria-label={`移除筛选 ${chip.label}`}
                    onClick={() => removeChip(chip)}
                  >
                    <span>{chip.label}</span>
                    <X size={12} aria-hidden="true" />
                  </button>
                ))}
              </div>
            ) : null}
            <button
              type="button"
              className={`filter-bar-toggle${drawerOpen ? ' open' : ''}`}
              aria-expanded={drawerOpen}
              aria-label={drawerOpen ? '收起筛选区' : '展开筛选区'}
              title={drawerOpen ? '收起筛选区' : '展开筛选区'}
              onClick={() => setDrawerOpen((v) => !v)}
            >
              <ChevronDown size={15} aria-hidden="true" />
            </button>
          </div>
        </div>
        {drawerOpen ? (
          <div className="filter-bar-body">
            {filterMode === 'dims' ? (
              <div className="pill-row" role="group" aria-label="内容分区">
                {PARTITION_OPTIONS.map((pt) => (
                  <Pill key={pt} active={page.partition === pt} onClick={() => setPageField('partition', pt)}>
                    {pt}
                  </Pill>
                ))}
              </div>
            ) : (
              <PanelFilters
                inline
                hidden={false}
                state={panel.state}
                tagPool={panel.tagPool}
                tagScope={panel.tagScope}
                scopeLocked={panel.scopeLocked}
                showHidden={panel.showHidden}
                tagInputOpen={panel.tagInputOpen}
                setFilter={panel.setFilter}
                onChangeTagScope={panel.setTagScope}
                onToggleShowHidden={panel.toggleShowHidden}
                onToggleTag={panel.toggleTag}
                onRemoveTag={panel.removeTag}
                onOpenTagInput={panel.openTagInput}
                onCloseTagInput={panel.closeTagInput}
                onAddTag={panel.addTag}
              />
            )}
          </div>
        ) : null}
      </section>
      {q === '' ? (
        <p className="grid-empty">在顶部搜索框输入关键词开始搜索</p>
      ) : newSearchPending ? (
        <>
          <p className="grid-empty" role="status" aria-live="polite">正在搜索「{q}」…</p>
          <SkeletonGrid count={12} />
        </>
      ) : isLoading && items.length === 0 ? (
        <SkeletonGrid count={12} />
      ) : items.length ? (
        <div className="grid">
          {items.map((a) => (
            <MediaCard key={a.id} {...searchAssetToCard(a)} onOpen={openCard} />
          ))}
        </div>
      ) : (
        <p className="grid-empty">没有匹配的内容，放宽一点筛选条件试试。</p>
      )}
      <InfiniteTail
        isFetchingNextPage={isFetchingNextPage}
        hasNextPage={hasNextPage}
        itemCount={items.length}
        sentinelRef={sentinelRef}
        sentinelActive={q !== '' && !newSearchPending}
      />
    </div>
  )
}
