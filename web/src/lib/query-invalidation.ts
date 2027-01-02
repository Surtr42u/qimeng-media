import type { QueryClient } from '@tanstack/react-query'
import {
  ASSETS_QUERY_KEY, AUTHORS_QUERY_KEY, DIRS_QUERY_KEY, DUPLICATES_QUERY_KEY, HISTORY_QUERY_KEY,
  LIBRARIES_QUERY_KEY, RANKINGS_QUERY_KEY, RECOMMENDATIONS_QUERY_KEY,
  SOURCES_QUERY_KEY, STATS_QUERY_KEY, TAGS_QUERY_KEY, TRASH_QUERY_KEY,
} from './query-keys'

let backdropOccluded = false
const deferredKeys = new Set<readonly unknown[]>()

function isAssetDetailSubkey(queryKey: readonly unknown[]): boolean {
  return queryKey[1] === 'detail' || queryKey[1] === 'timeline-tags'
}

/**
 * 标记列表↔详情叠加组底衬是否被详情覆盖层遮挡。
 * 遮挡期列表/无限滚动查询仅标陈旧（refetchType: 'none'），避免详情翻页/点赞/SSE 触发底衬 N 页级联重拉；
 * 退出详情后统一补刷一次积压根键。
 */
export function setBackdropOccluded(occluded: boolean, queryClient?: QueryClient): void {
  const wasOccluded = backdropOccluded
  backdropOccluded = occluded
  if (wasOccluded && !occluded && queryClient && deferredKeys.size > 0) {
    const keys = Array.from(deferredKeys)
    deferredKeys.clear()
    for (const queryKey of keys) {
      void queryClient.invalidateQueries({ queryKey })
    }
  }
}

/** 失效查询键；底衬遮挡期默认延后活跃重拉，可选保留资产详情子键即时刷新。 */
export function invalidateRespectingBackdrop(
  queryClient: QueryClient,
  queryKey: readonly unknown[],
  options?: { keepDetailActive?: boolean },
): void {
  if (!backdropOccluded) {
    void queryClient.invalidateQueries({ queryKey })
    return
  }
  deferredKeys.add(queryKey)
  if (options?.keepDetailActive && queryKey === ASSETS_QUERY_KEY) {
    void queryClient.invalidateQueries({
      queryKey,
      predicate: (query) => isAssetDetailSubkey(query.queryKey),
    })
    void queryClient.invalidateQueries({
      queryKey,
      refetchType: 'none',
      predicate: (query) => !isAssetDetailSubkey(query.queryKey),
    })
    return
  }
  void queryClient.invalidateQueries({ queryKey, refetchType: 'none' })
}

/** 库变更/导入/重连共用：持续挂载的统计和榜单也必须重新取权威数据。
 * staleTime 只标记陈旧，不会为仍挂载的查询自动定时重取。 */
export function invalidateLibraryContent(queryClient: QueryClient): void {
  for (const key of [
    ASSETS_QUERY_KEY, LIBRARIES_QUERY_KEY, DIRS_QUERY_KEY, TAGS_QUERY_KEY,
    AUTHORS_QUERY_KEY, SOURCES_QUERY_KEY, TRASH_QUERY_KEY, DUPLICATES_QUERY_KEY,
    RECOMMENDATIONS_QUERY_KEY, STATS_QUERY_KEY, RANKINGS_QUERY_KEY, HISTORY_QUERY_KEY,
  ]) {
    invalidateRespectingBackdrop(queryClient, key, { keepDetailActive: key === ASSETS_QUERY_KEY })
  }
}

/** 本端浏览事件确认后更新统计/周期榜/历史；不失效推荐顺序。 */
export function invalidateActivityData(queryClient: QueryClient): void {
  for (const key of [STATS_QUERY_KEY, RANKINGS_QUERY_KEY, HISTORY_QUERY_KEY]) {
    invalidateRespectingBackdrop(queryClient, key)
  }
}
