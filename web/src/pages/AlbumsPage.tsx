import { useCallback, useMemo, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'
import type { AssetSummary } from '@/api/generated'
import { MediaCard } from '@/components/media/MediaCard'
import { BrowseToolbar } from '@/components/media/BrowseToolbar'
import { QueryNotice } from '@/components/ui/query-notice'
import { X } from 'lucide-react'
import { InfiniteTail } from '@/components/media/InfiniteTail'
import { FourDimFilterBar } from '@/components/filters/FourDimFilterBar'
import { PanelFilters } from '@/components/filters/PanelFilters'
import { SkeletonGrid } from '@/components/ui/skeleton-grid'
import { ChevronDownIcon } from '@/components/shell/icons'
import { DEFAULT_PAGE_SIZE, LOCALE_ZH } from '@/lib/constants'
import { groupAlbumsByDate } from '@/lib/album-grouping'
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

/**
 * 相册页（原型 #page-albums 移植，四维胶囊聚合共享 FourDimFilterBar / useFourDimFacets）：
 * 四维胶囊筛选（分区/作者/角色/类型，GET /assets/facets 排自身口径）+ 面板七行 +
 * 按日期分组网格（口径单源 lib/album-grouping.ts）。
 */
export default function AlbumsPage() {
  const navigate = useNavigate()

  const [filters, setFilters] = useState<FourDimFilterState>(defaultFourDimState)
  const ui = useFourDimPanelUi()
  const [panelOpen, setPanelOpen] = useState(false)

  const panel = usePanelFilters(filters.mediaType)
  const hasFilter = hasFourDimFilter(filters) || isPanelActive(panel.state)

  // 本地日界的固定偏移（协议 tzOffsetMinutes）：请求参数、分组标签、日键三者同值——
  // 服务端按它分桶，客户端按它算键，夏令时区域才不会劈叉（详见 format.dateLabel）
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

  const sentinelRef = useAutoMore(hasNextPage && !isError, () => {
    if (!isFetchingNextPage && !isPlaceholderData) void fetchNextPage()
  })

  const groups = useMemo(
    () => groupAlbumsByDate(items, dateCounts, tzOffsetMinutes),
    [items, dateCounts, tzOffsetMinutes],
  )

  const { search } = useLocation()
  const navContext = useMemo(
    () => buildAssetNavContext(groups.flatMap((g) => g.assets)),
    [groups],
  )

  const openDetail = useCallback(
    (id?: string): void => {
      if (!id) return
      const navState: OverlayDetailState = {
        ids: navContext.ids,
        index: navContext.indexAt.get(id) ?? 0,
        backdrop: ALBUMS_PATH,
      }
      navigate(assetDetailWithSearch(id, search), { state: navState })
    },
    [navContext, search, navigate],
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
    setPanelOpen(false)
  }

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
        trailing={
          <button
            type="button"
            className={`more-filter${panelOpen ? ' open' : ''}${hasFilter ? ' active' : ''}`}
            aria-expanded={panelOpen}
            onClick={() => setPanelOpen((v) => !v)}
          >
            更多筛选
            <ChevronDownIcon />
          </button>
        }
      >
        <PanelFilters
          hidden={!panelOpen}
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
