import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { ChevronDown, X } from 'lucide-react'
import type { AssetSummary } from '@/api/generated'
import { MediaCard } from '@/components/media/MediaCard'
import { BrowseToolbar } from '@/components/media/BrowseToolbar'
import { QueryNotice } from '@/components/ui/query-notice'
import { InfiniteTail } from '@/components/media/InfiniteTail'
import { FourDimFilterBar } from '@/components/filters/FourDimFilterBar'
import { PanelFilters } from '@/components/filters/PanelFilters'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { SkeletonGrid } from '@/components/ui/skeleton-grid'
import { DEFAULT_PAGE_SIZE, LOCALE_ZH } from '@/lib/constants'
import { groupAlbumsByDate } from '@/lib/album-grouping'
import {
  buildFourDimSummaryChips,
  buildPanelSummaryChips,
  countActivePanelFilters,
  type FilterSummaryChip,
} from '@/lib/filter-summary'
import { deviceTzOffsetMinutes } from '@/lib/format'
import {
  applyFourDimPick,
  defaultFourDimState,
  fourDimListParams,
  hasFourDimFilter,
  type FourDimFilterState,
  type FourDimOption,
} from '@/lib/four-dim-filters'
import { isPanelActive } from '@/lib/panel-filters'
import { ALBUMS_PATH, assetDetailWithSearch, buildAssetNavContext, type OverlayDetailState } from '@/lib/route-keys'
import { useAutoMore } from '@/hooks/use-auto-more'
import { useFourDimFacets, useFourDimPanelUi } from '@/hooks/use-four-dim-filters'
import { panelAssetParams, usePanelFilters } from '@/hooks/use-panel-filters'
import { assetToCard, useAssetsInfinite, type AssetListParams } from '@/hooks/use-assets'

type FilterMode = 'dims' | 'more'

/**
 * 相册页：紧凑两行轻玻璃筛选条（第 1 行=滑动小胶囊「分类维度 | 更多筛选」+ 已选摘要芯片 + 折叠钮；
 * 第 2 行=当前激活子面板，两面板互斥不堆叠）+ 按日期分组网格。
 */
export default function AlbumsPage() {
  const navigate = useNavigate()

  const [filters, setFilters] = useState<FourDimFilterState>(defaultFourDimState)
  const ui = useFourDimPanelUi()
  const [filterMode, setFilterMode] = useState<FilterMode>('dims')
  const [drawerOpen, setDrawerOpen] = useState(true)

  const panel = usePanelFilters(filters.mediaType, { enabled: drawerOpen && filterMode === 'more' })
  const hasFilter = hasFourDimFilter(filters) || isPanelActive(panel.state)
  const panelActiveCount = useMemo(() => countActivePanelFilters(panel.state), [panel.state])

  const tzOffsetMinutes = useMemo(() => deviceTzOffsetMinutes(), [])

  const listParams = useMemo<AssetListParams>(
    () => ({
      ...fourDimListParams(filters),
      ...panelAssetParams(panel.state),
      limit: DEFAULT_PAGE_SIZE,
      dateCounts: true,
      tzOffsetMinutes,
    }),
    [filters, panel.state, tzOffsetMinutes],
  )

  const {
    data: pages,
    isFetching,
    isFetchingNextPage,
    isPlaceholderData,
    fetchNextPage,
    hasNextPage,
    isError,
    isFetchNextPageError,
    refetch,
  } = useAssetsInfinite(listParams)
  const items = useMemo(() => pages?.pages.flatMap((p) => p.items ?? []) ?? [], [pages])

  const dateCounts = useMemo(() => {
    const buckets = pages?.pages[0]?.dateCounts ?? []
    return new Map(buckets.map((b) => [b.date, b.fileCount]))
  }, [pages])

  const sentinelRef = useAutoMore(
    hasNextPage && !isError && !isFetchingNextPage && !isPlaceholderData,
    () => {
      if (!isFetchingNextPage && !isPlaceholderData) void fetchNextPage()
    },
  )

  const groups = useMemo(
    () => groupAlbumsByDate(items, dateCounts, tzOffsetMinutes),
    [items, dateCounts, tzOffsetMinutes],
  )

  const { search } = useLocation()
  const navContext = useMemo(
    () => buildAssetNavContext(groups.flatMap((g) => g.assets)),
    [groups],
  )
  const navContextRef = useRef(navContext)
  const searchRef = useRef(search)
  useEffect(() => {
    navContextRef.current = navContext
    searchRef.current = search
  }, [navContext, search])

  const openDetail = useCallback(
    (id?: string): void => {
      if (!id) return
      const currentNav = navContextRef.current
      const navState: OverlayDetailState = {
        ids: currentNav.ids,
        index: currentNav.indexAt.get(id) ?? 0,
        backdrop: ALBUMS_PATH,
      }
      navigate(assetDetailWithSearch(id, searchRef.current), { state: navState })
    },
    [navigate],
  )

  const { getDimValues, getBadgeCount } = useFourDimFacets(filters)
  const dimValues = useMemo(() => getDimValues(ui.dim), [getDimValues, ui.dim])

  const pickValue = (opt: FourDimOption): void => {
    setFilters((prev) => applyFourDimPick(prev, ui.dim, opt))
  }

  const resetFilters = (): void => {
    setFilters(defaultFourDimState())
    panel.reset()
    ui.resetUi()
    setFilterMode('dims')
    setDrawerOpen(true)
  }

  const summaryChips = useMemo(
    () => [
      ...buildFourDimSummaryChips(filters),
      ...buildPanelSummaryChips(panel.state, panel.tagPool),
    ],
    [filters, panel.state, panel.tagPool],
  )

  const removeChip = (chip: FilterSummaryChip): void => {
    switch (chip.kind) {
      case 'partition':
        setFilters((prev) => ({ ...prev, partition: 'all', authorSel: null, characterSel: null }))
        break
      case 'author':
        setFilters((prev) => ({ ...prev, authorSel: null }))
        break
      case 'character':
        setFilters((prev) => ({ ...prev, characterSel: null }))
        break
      case 'mediaType':
        setFilters((prev) => ({ ...prev, mediaType: null }))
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

  const filterHeader = (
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
  )

  const renderCard = (a: AssetSummary) => (
    <MediaCard key={a.id} {...assetToCard(a)} onOpen={openDetail} />
  )

  const queryNotice = isError && (
    <QueryNotice
      message={isFetchNextPageError ? '更多相册内容读取失败' : '相册读取失败'}
      retained={items.length > 0}
      busy={isFetching}
      onRetry={() => {
        if (isFetchNextPageError) void fetchNextPage({ cancelRefetch: false })
        else void refetch()
      }}
    />
  )

  return (
    <div className="page" id="page-albums">
      <BrowseToolbar
        title="相册"
        summary={
          isPlaceholderData
            ? '正在切换筛选…'
            : isError
              ? `已加载 ${items.length} 项 · 读取失败`
              : pages?.pages[0]?.totalMatched == null
                ? '按日期浏览媒体'
                : `匹配 ${pages.pages[0].totalMatched.toLocaleString(LOCALE_ZH)} 项 · 已加载 ${items.length} 项`
        }
        actions={
          hasFilter && (
            <button className="browse-action" type="button" onClick={resetFilters}>
              <X aria-hidden="true" />
              清空筛选
            </button>
          )
        }
      />
      {!isFetchNextPageError && queryNotice}
      <FourDimFilterBar
        valuesId="album-filter-values"
        filters={filters}
        dim={ui.dim}
        filterOpen={ui.filterOpen}
        expanded={ui.expanded}
        dimValues={dimValues}
        getBadgeCount={getBadgeCount}
        onToggleDim={ui.toggleDim}
        onPickValue={pickValue}
        onToggleExpanded={ui.toggleExpanded}
        header={filterHeader}
        hideDims={!drawerOpen || filterMode !== 'dims'}
      >
        {drawerOpen && filterMode === 'more' ? (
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
        ) : null}
      </FourDimFilterBar>

      {items.length === 0 && isFetching ? (
        <SkeletonGrid className="media-grid" count={12} />
      ) : (
        groups.map((g) => (
          <section className="album-group" key={g.label || '__no-date__'}>
            {g.label ? (
              <h3 className="album-group-title">
                {g.label}
                <span className="album-group-count">{g.total} 项</span>
              </h3>
            ) : null}
            <div className="media-grid">{g.assets.map(renderCard)}</div>
          </section>
        ))
      )}
      {items.length === 0 && !isFetching && !isError ? (
        <p className="grid-empty">
          {hasFilter ? '该筛选组合下暂无内容，可以清空筛选后再试。' : '相册里还没有内容。'}
        </p>
      ) : null}
      {isFetchNextPageError && queryNotice}
      <InfiniteTail
        isFetchingNextPage={isFetchingNextPage}
        hasNextPage={hasNextPage}
        itemCount={items.length}
        sentinelRef={sentinelRef}
      />
    </div>
  )
}
