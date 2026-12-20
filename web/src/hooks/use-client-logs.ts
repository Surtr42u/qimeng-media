/**
 * 客户端异常与自动诊断包 hooks（维护页「异常日志 / 自动诊断包」消费；
 * 铁律 7：组件不直接调 API）。
 * 数据源：
 * - GET /api/v1/client-logs：新→旧，服务端环形缓冲；
 * - GET /api/v1/diagnostics/bundles 与 /{bundleId}：独立磁盘轮转脱敏诊断包（BL-DIAG-1）。
 */

import { keepPreviousData, useQuery } from '@tanstack/react-query'
import {
  getApiV1ClientLogs,
  getDiagnosticBundle,
  listDiagnosticBundles,
  type DiagnosticBundleTrigger,
} from '@/api/generated'
import { unwrapSdkResult } from '@/lib/api-client'
import {
  DIAGNOSTIC_BUNDLES_DEFAULT_LIMIT,
  normalizeDiagnosticBundleList,
} from '@/lib/diagnostic-bundles'

export const CLIENT_LOGS_QUERY_KEY = ['api/v1/client-logs'] as const
export const DIAGNOSTIC_BUNDLES_QUERY_KEY = ['api/v1/diagnostics/bundles'] as const

/** 已上报客户端异常（新→旧；写入方是 lib/client-logs.ts 上报器）。
 *  select 兜底 ?? []：即使服务端异常返回 items:null 也不让页面崩（双保险，
 *  服务端已保证恒返回 []）。 */
export function useClientLogs() {
  return useQuery({
    queryKey: CLIENT_LOGS_QUERY_KEY,
    queryFn: () => unwrapSdkResult(getApiV1ClientLogs()),
    select: (page) => page.items ?? [],
  })
}

export interface DiagnosticBundlesQueryParams {
  trigger?: DiagnosticBundleTrigger
  deviceModel?: string
  sinceTs?: number
  limit?: number
}

/** 分页/筛选拉取自动诊断包脱敏摘要列表（BL-DIAG-1）。 */
export function useDiagnosticBundles(params: DiagnosticBundlesQueryParams, enabled = true) {
  const limit = params.limit ?? DIAGNOSTIC_BUNDLES_DEFAULT_LIMIT
  const deviceModel = params.deviceModel?.trim() || undefined
  return useQuery({
    queryKey: [
      ...DIAGNOSTIC_BUNDLES_QUERY_KEY,
      'list',
      params.trigger ?? 'all',
      deviceModel ?? '',
      params.sinceTs ?? null,
      limit,
    ],
    enabled,
    queryFn: async () =>
      normalizeDiagnosticBundleList(
        await unwrapSdkResult(
          listDiagnosticBundles({
            query: {
              ...(params.trigger ? { trigger: params.trigger } : {}),
              ...(deviceModel ? { deviceModel } : {}),
              ...(params.sinceTs !== undefined ? { sinceTs: params.sinceTs } : {}),
              limit,
            },
          }),
        ),
      ),
    placeholderData: keepPreviousData,
  })
}

/** 按 bundleId 拉取完整脱敏诊断包详情（仅展开或下载时启用）。 */
export function useDiagnosticBundleDetail(bundleId: string | null) {
  return useQuery({
    queryKey: [...DIAGNOSTIC_BUNDLES_QUERY_KEY, 'detail', bundleId ?? ''],
    enabled: Boolean(bundleId),
    queryFn: () => unwrapSdkResult(getDiagnosticBundle({ path: { bundleId: bundleId ?? '' } })),
  })
}
