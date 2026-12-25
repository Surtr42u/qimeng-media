/**
 * 推荐偏好 hooks（设置页 3 模式卡片消费，T-06 / ADR-0060；铁律 7：组件不直接调 API）。
 * 数据源 GET/PUT /api/v1/recommendations/prefs：v2 仅提交 { mode }，
 * 成功后同时失效偏好与推荐流缓存。
 */

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getApiV1RecommendationsPrefs,
  putApiV1RecommendationsPrefs,
  type RecommendMode,
} from '@/api/generated'
import { unwrapSdkResult } from '@/lib/api-client'
import { RECOMMENDATIONS_QUERY_KEY } from '@/lib/query-keys'

export const PREFS_QUERY_KEY = ['api/v1/recommendations/prefs'] as const

/** 读取当前推荐偏好（服务端兼容旧 9 字段 JSON，UI 经 resolveRecommendMode 回落 'smart'） */
export function usePrefs() {
  return useQuery({
    queryKey: PREFS_QUERY_KEY,
    queryFn: () => unwrapSdkResult(getApiV1RecommendationsPrefs()),
  })
}

/** 保存推荐模式（仅提交 { mode }）；成功后失效偏好与推荐流相关缓存 */
export function useSavePrefs() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (mode: RecommendMode) =>
      unwrapSdkResult(putApiV1RecommendationsPrefs({ body: { mode } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: PREFS_QUERY_KEY })
      void qc.invalidateQueries({ queryKey: RECOMMENDATIONS_QUERY_KEY })
    },
  })
}
