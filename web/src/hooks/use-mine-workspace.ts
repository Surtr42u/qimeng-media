import { useMemo } from 'react'
import { useAssetsInfinite, type AssetListParams } from './use-assets'
import { useAuthors, useToggleFollow } from './use-authors'
import { useHistoryInfinite } from './use-history'
import { useLibraries } from './use-libraries'
import { useStatsOverview } from './use-stats'
import { useAutoMore } from './use-auto-more'
import { DEFAULT_PAGE_SIZE } from '@/lib/constants'
import {
  defaultFourDimState,
  fourDimListParams,
  type FourDimFilterState,
} from '@/lib/four-dim-filters'
import { groupHistory } from '@/lib/history-grouping'

export type MineTab = 'follow' | 'fav' | 'history'

/** 关注/收藏/历史保持原数据源及分页口径；收藏叠加四维筛选，历史本地筛选期间改为明确续页，避免自动扫完整个历史。 */
export function useMineWorkspace(
  tab: MineTab,
  filter: string,
  favFilters: FourDimFilterState = defaultFourDimState(),
) {
  const librariesQuery = useLibraries()
  const overviewQuery = useStatsOverview()
  const authorsQuery = useAuthors(tab === 'follow')
  const toggleFollow = useToggleFollow()
  const favParams = useMemo<AssetListParams>(
    () => ({
      favorite: true,
      sort: 'favoriteAt',
      order: 'desc',
      ...fourDimListParams(favFilters),
    }),
    [favFilters],
  )
  const favQuery = useAssetsInfinite(favParams, tab === 'fav')
  const histQuery = useHistoryInfinite(DEFAULT_PAGE_SIZE, tab === 'history')
  const favItems = useMemo(() => favQuery.data?.pages.flatMap(page => page.items ?? []) ?? [], [favQuery.data])
  const histItems = useMemo(() => histQuery.data?.pages.flatMap(page => page.items ?? []) ?? [], [histQuery.data])
  const followedAuthors = useMemo(() => (authorsQuery.data ?? []).filter(author => author.followed), [authorsQuery.data])
  const histRenderGroups = useMemo(() => groupHistory(histItems, filter), [histItems, filter])
  const favSentinelRef = useAutoMore(
    favQuery.hasNextPage && !favQuery.isError && !favQuery.isFetchingNextPage && !favQuery.isPlaceholderData,
    () => {
      if (!favQuery.isFetching && !favQuery.isPlaceholderData) void favQuery.fetchNextPage({ cancelRefetch: false })
    },
  )
  const histSentinelRef = useAutoMore(
    histQuery.hasNextPage && !histQuery.isError && !filter.trim() && !histQuery.isFetchingNextPage && !histQuery.isPlaceholderData,
    () => {
      if (!histQuery.isFetching && !histQuery.isPlaceholderData) void histQuery.fetchNextPage({ cancelRefetch: false })
    },
  )
  const histFilteredCount = histRenderGroups.reduce((count, group) => count + group.items.length, 0)
  return { librariesQuery, overviewQuery, authorsQuery, toggleFollow, favQuery, histQuery, favItems, histItems, followedAuthors, histRenderGroups, histFilteredCount, favSentinelRef, histSentinelRef }
}
