/**
 * 统计/排行 hooks（数据页/完整榜单页消费；铁律 7：组件不直接调 API）。
 * 口径来源：DOMAIN_RULES §2（排行 = 纯热度 view+play+like，非个性化）、
 * §5（统计口径 = ViewEvent 事件流聚合；趋势 range 窗口表见 §5 固定窗口）。
 */

import { keepPreviousData, useInfiniteQuery, useQuery } from '@tanstack/react-query'
import {
  getApiV1Rankings,
  getApiV1StatsMostViewed,
  getApiV1StatsOverview,
  getApiV1StatsTopAuthors,
  getApiV1StatsTopTags,
  getApiV1StatsTrends,
} from '@/api/generated'
import { unwrapOffsetPage, unwrapSdkResult } from '@/lib/api-client'
import { MAX_PAGE_SIZE } from '@/lib/constants'
import { requireStatsOverview, requireStatsTrends } from '@/lib/stats-contract'
import { offsetPageItems } from '@/lib/pagination'
import { RANKINGS_QUERY_KEY, STATS_QUERY_KEY } from '@/lib/query-keys'
import type { MediaType } from './use-assets'

/** 趋势 range 枚举（协议 GET /stats/trends query.range；窗口口径见 DOMAIN_RULES §5 固定窗口表） */
export type TrendsRange = '7d' | 'day' | 'week' | 'month' | 'quarter' | 'year' | '90d' | 'all'

/** 排行 period 枚举（协议 GET /rankings query.period；quarter = 近 90 天） */
export type RankingPeriod = 'day' | 'week' | 'month' | 'quarter' | 'year' | 'all'

/** 总览（文件数/类型分布/容量/今日与累计浏览；animated_image 计入 imageCount） */
export function useStatsOverview(range: TrendsRange = 'all') {
  return useQuery({
    queryKey: [...STATS_QUERY_KEY, 'overview', range],
    queryFn: async ({ signal }) =>
      requireStatsOverview(await unwrapSdkResult(getApiV1StatsOverview({ query: { range }, signal }))),
  })
}

/**
 * 趋势分桶（viewCount/playCount/seconds；mediaType 缺省 = 全部类型）。
 * 「全部」档按数据跨度动态选粒度且桶之和守恒（DOMAIN_RULES §5）。
 */
export function useTrends(range: TrendsRange, mediaType?: MediaType) {
  return useQuery({
    queryKey: [...STATS_QUERY_KEY, 'trends', range, mediaType ?? 'all'],
    queryFn: async ({ signal }) =>
      requireStatsTrends(await unwrapSdkResult(getApiV1StatsTrends({ query: { range, mediaType }, signal }))),
  })
}

/**
 * 热度排行（响应 AssetSummary[] 已填充 viewCount/playCount 供角标）。
 * limit 缺省取协议单页上限（MAX_PAGE_SIZE，同步责任见 constants.ts）。
 * offset 单页切片偏移（协议 GET /rankings query.offset，默认 0 向后兼容
 * ——数据页预览/完整榜单页整表一次拉取的既有调用点不传即行为不变，
 * offset=0 不上线路，请求与改前逐字节一致）。
 */
export function useRankings(
  period: RankingPeriod | undefined,
  limit?: number,
  offset = 0,
  enabled = true,
) {
  return useQuery({
    queryKey: [...RANKINGS_QUERY_KEY, period ?? 'all', limit ?? MAX_PAGE_SIZE, offset],
    queryFn: ({ signal }) =>
      unwrapSdkResult(getApiV1Rankings({ query: { period, limit, offset: offset || undefined }, signal })),
    enabled,
  })
}

/**
 * 热度排行无限分页（首页排行榜 tab 触底增量加载；offset 为 pageParam）。
 * 与 useRankings 分立：数据页/榜单页消费整表数组、本 hook 消费分页流，
 * 两种返回形态不能共用一个钩子。
 * - reloadKey 进 queryKey：AppShell 刷新信号收到后 +1 → 整条流重置回第一页重拉
 *   （「重置分页重拉」语义；排行榜是确定性排序，不需要 seed 打散）。
 * - period 变化即 queryKey 换档，分页天然重置，无需额外 state。
 * - hasNextPage 同推荐流按权威响应头判断；资格变化造成短页仍可继续。
 * - E2（首页加载/刷新过渡）：换键重取期间保留旧榜单占位（TanStack 官方
 *   keepPreviousData 模式，与 use-assets.ts 推荐流同款）——刷新信号换
 *   reloadKey 与 period 换档期间旧榜保留，消费方 isLoading 只在真首屏为 true，
 *   不得整页闪「加载中…」。
 */
export function useRankingsInfinite(
  period: RankingPeriod | undefined,
  limit: number,
  reloadKey = 0,
) {
  return useInfiniteQuery({
    queryKey: [...RANKINGS_QUERY_KEY, 'paged', period ?? 'all', limit, reloadKey],
    queryFn: ({ pageParam, signal }) =>
      unwrapOffsetPage(getApiV1Rankings({ query: { period, limit, offset: pageParam || undefined }, signal }), pageParam, limit),
    initialPageParam: 0,
    getNextPageParam: (last) => last.nextOffset,
    select: offsetPageItems,
    placeholderData: keepPreviousData,
  })
}

/** 作者/标签统计榜复用服务端窗口排序，不再在页面从管理数据另算一套。 */
export function useStatsTopAuthors(range: TrendsRange, limit: number, enabled = true) {
  return useQuery({
    queryKey: [...STATS_QUERY_KEY, 'top-authors', range, limit],
    queryFn: ({ signal }) => unwrapSdkResult(getApiV1StatsTopAuthors({ query: { range, limit }, signal })),
    enabled,
  })
}
export function useStatsTopTags(range: TrendsRange, limit: number, enabled = true) {
  return useQuery({
    queryKey: [...STATS_QUERY_KEY, 'top-tags', range, limit],
    queryFn: ({ signal }) => unwrapSdkResult(getApiV1StatsTopTags({ query: { range, limit }, signal })),
    enabled,
  })
}

export type MostViewedMetric = 'views' | 'seconds'

/** 常看作品 Top N（按浏览次数或有效停留时长倒序，与服务端 GET /stats/most-viewed 契约对齐）。 */
export function useStatsMostViewed(range: TrendsRange, metric: MostViewedMetric, limit: number) {
  return useQuery({
    queryKey: [...STATS_QUERY_KEY, 'most-viewed', range, metric, limit],
    queryFn: ({ signal }) => unwrapSdkResult(getApiV1StatsMostViewed({ query: { range, metric, limit }, signal })),
  })
}
