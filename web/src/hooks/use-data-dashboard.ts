import { useMemo } from 'react'
import { useAuthors } from './use-authors'
import {
  useStatsMostViewed,
  useStatsOverview,
  useStatsTopAuthors,
  useStatsTopTags,
  useTrends,
  type MostViewedMetric,
} from './use-stats'
import { LOCALE_ZH } from '@/lib/constants'
import { authorDisplayName, formatBytes, formatDurationSeconds } from '@/lib/format'
import { authorRankRows, filterTopTagsByScope, tagRankRows } from '@/lib/rank-rows'
import { STATS_RANK_LIMIT, STATS_SEGMENTS } from '@/lib/stats-contract'
import {
  buildInventorySlices,
  buildViewDonutSlices,
  type DonutDimension,
  type InventoryDimension,
  type InventoryMetric,
  type TagScopeFilter,
} from '@/lib/stats-dashboard'

const RANK_TOP_PREVIEW_COUNT = 5

export interface DataDashboardOptions {
  inventoryDim: InventoryDimension
  inventoryMetric: InventoryMetric
  donutDim: DonutDimension
  tagScope: TagScopeFilter
  mostViewedMetric: MostViewedMetric
}

/** 仅组织服务端统计及展示格式；不计算领域指标，不用管理列表代替窗口榜单。 */
export function useDataDashboard(
  current: typeof STATS_SEGMENTS[number],
  options: DataDashboardOptions,
) {
  const { inventoryDim, inventoryMetric, donutDim, tagScope, mostViewedMetric } = options
  const overviewQuery = useStatsOverview(current.trends)
  const trendQuery = useTrends(current.trends)
  const tagQuery = useStatsTopTags(current.trends, STATS_RANK_LIMIT)
  const authorQuery = useStatsTopAuthors(current.trends, RANK_TOP_PREVIEW_COUNT)
  const mostViewedQuery = useStatsMostViewed(current.trends, mostViewedMetric, RANK_TOP_PREVIEW_COUNT)
  const authorsQuery = useAuthors()
  const overview = overviewQuery.data
  const metrics = [
    { key: 'views', label: '总浏览次数', value: overview ? overview.windowTotals.viewCount.toLocaleString(LOCALE_ZH) : '—', note: '作品详情的浏览记录' },
    { key: 'plays', label: '总播放次数', value: overview ? overview.windowTotals.playCount.toLocaleString(LOCALE_ZH) : '—', note: '视频播放记录' },
    { key: 'time', label: '总浏览时长', value: overview ? formatDurationSeconds(overview.windowTotals.seconds) : '—', note: '详情页的有效停留时间' },
    { key: 'average', label: '平均浏览次数', value: overview?.avgViewsPerFile == null ? '—' : overview.avgViewsPerFile.toFixed(1), note: '每个被浏览过的现存文件' },
  ]
  const inventorySlices = useMemo(
    () => buildInventorySlices(overview, inventoryDim, inventoryMetric),
    [overview, inventoryDim, inventoryMetric],
  )
  const viewSlices = useMemo(
    () => buildViewDonutSlices(overview, donutDim),
    [overview, donutDim],
  )
  const filteredTags = useMemo(
    () => filterTopTagsByScope(tagQuery.data ?? [], tagScope).slice(0, RANK_TOP_PREVIEW_COUNT),
    [tagQuery.data, tagScope],
  )
  const tagRows = useMemo(() => tagRankRows(filteredTags), [filteredTags])
  const authorRows = useMemo(() => authorRankRows(authorQuery.data ?? []), [authorQuery.data])
  const authorOverviewRows = useMemo(() => (authorsQuery.data ?? []).slice()
    .sort((a, b) => (b.fileCount ?? 0) - (a.fileCount ?? 0)).slice(0, RANK_TOP_PREVIEW_COUNT)
    .map(author => ({
      id: author.id,
      name: authorDisplayName(author),
      badge: author.followed ? '已关注' : undefined,
      count: `${(author.fileCount ?? 0).toLocaleString(LOCALE_ZH)} 个文件`,
    })), [authorsQuery.data])
  return {
    overviewQuery, trendQuery, tagQuery, authorQuery, mostViewedQuery, authorsQuery, overview,
    metrics, inventorySlices, viewSlices, tagRows, authorRows, authorOverviewRows,
    inventoryFiles: overview?.totalFiles == null ? '—' : overview.totalFiles.toLocaleString(LOCALE_ZH),
    inventoryBytes: overview?.totalSizeBytes == null ? '—' : formatBytes(overview.totalSizeBytes),
    followedCount: (authorsQuery.data ?? []).filter(author => author.followed).length,
    trendAllZero: !trendQuery.data || trendQuery.data.every(
      bucket => (bucket.viewCount ?? 0) === 0 && (bucket.playCount ?? 0) === 0 && (bucket.seconds ?? 0) === 0,
    ),
  }
}
