/**
 * 同指纹重复体检、视觉相似候选与人工确认合并 hooks
 * （GET /api/v1/duplicates、GET /api/v1/duplicates/similar、POST /api/v1/duplicates/merge）。
 * 组件层禁止直接调用 API，数据获取与缓存失效全部收口在此层。
 */
import { useMemo } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  listDuplicateGroups,
  listSimilarDuplicateGroups,
  mergeDuplicateAssets,
  type DuplicateGroup,
  type DuplicateGroupList,
  type MergeDuplicatesRequest,
  type MergeDuplicatesResult,
  type PerceptualHashProgress,
  type SimilarDuplicateGroup,
} from '@/api/generated'
import { unwrapSdkResult } from '@/lib/api-client'
import { DUPLICATES_PAGE_LIMIT, type DuplicateKindFilter } from '@/lib/duplicates'
import {
  SIMILAR_DUPLICATES_PAGE_LIMIT,
  buildSimilarQueryParams,
  normalizeSimilarDuplicateGroupList,
  type SimilarDuplicatesFilterState,
} from '@/lib/similar-duplicates'
import { invalidateLibraryContent } from '@/lib/query-invalidation'
import { DUPLICATES_QUERY_KEY } from '@/lib/query-keys'

function normalizeDuplicateGroupList(raw: unknown): DuplicateGroupList {
  const source = (typeof raw === 'object' && raw !== null ? raw : {}) as Record<string, unknown>
  return {
    totalGroups: typeof source.totalGroups === 'number' && Number.isFinite(source.totalGroups) ? source.totalGroups : 0,
    reclaimableBytes:
      typeof source.reclaimableBytes === 'number' && Number.isFinite(source.reclaimableBytes)
        ? source.reclaimableBytes
        : 0,
    groups: Array.isArray(source.groups) ? (source.groups as DuplicateGroup[]) : [],
  }
}

/** 分页拉取同指纹重复分组（有界 limit=50，支持按库类型筛选；切换筛选期间保留旧数据不闪屏）。 */
export function useDuplicateGroups(
  kindFilter: DuplicateKindFilter,
  limit = DUPLICATES_PAGE_LIMIT,
  enabled = true,
) {
  const query = useInfiniteQuery({
    queryKey: [...DUPLICATES_QUERY_KEY, 'list', kindFilter, limit],
    initialPageParam: 0,
    enabled,
    queryFn: async ({ pageParam }) =>
      normalizeDuplicateGroupList(
        await unwrapSdkResult(
          listDuplicateGroups({
            query: {
              limit,
              offset: pageParam,
              ...(kindFilter !== 'all' ? { kind: kindFilter } : {}),
            },
          }),
        ),
      ),
    getNextPageParam: (lastPage, allPages) => {
      const loaded = allPages.reduce((sum, page) => sum + page.groups.length, 0)
      return lastPage.groups.length >= limit && loaded < lastPage.totalGroups ? loaded : undefined
    },
    placeholderData: keepPreviousData,
  })

  const summary = useMemo(() => {
    const pages = query.data?.pages
    if (!pages || pages.length === 0) {
      return { totalGroups: 0, reclaimableBytes: 0, groups: [] as DuplicateGroup[] }
    }
    const seen = new Set<string>()
    const groups: DuplicateGroup[] = []
    for (const page of pages) {
      for (const group of page.groups) {
        if (!seen.has(group.contentSha256)) {
          seen.add(group.contentSha256)
          groups.push(group)
        }
      }
    }
    return {
      totalGroups: pages[0].totalGroups,
      reclaimableBytes: pages[0].reclaimableBytes,
      groups,
    }
  }, [query.data])

  return {
    ...query,
    totalGroups: summary.totalGroups,
    reclaimableBytes: summary.reclaimableBytes,
    groups: summary.groups,
  }
}

/**
 * 分页拉取视觉相似候选分组（有界 limit=30，基于 dHash/pHash 只读聚类）。
 * 查询键挂在 DUPLICATES_QUERY_KEY 根下，库内容变更/合并/替换后自动同步失效。
 */
export function useSimilarDuplicateGroups(
  filters: SimilarDuplicatesFilterState,
  options?: { enabled?: boolean; limit?: number },
) {
  const limit = options?.limit ?? SIMILAR_DUPLICATES_PAGE_LIMIT
  const enabled = options?.enabled ?? true

  const query = useInfiniteQuery({
    queryKey: [
      ...DUPLICATES_QUERY_KEY,
      'similar',
      filters.kind,
      filters.mediaType,
      filters.preset,
      filters.includeExact,
      limit,
    ],
    initialPageParam: 0,
    enabled,
    queryFn: async ({ pageParam }) =>
      normalizeSimilarDuplicateGroupList(
        await unwrapSdkResult(
          listSimilarDuplicateGroups({
            query: buildSimilarQueryParams(filters, limit, pageParam),
          }),
        ),
      ),
    getNextPageParam: (lastPage, allPages) => {
      const loaded = allPages.reduce((sum, page) => sum + page.groups.length, 0)
      return lastPage.groups.length >= limit && loaded < lastPage.totalGroups ? loaded : undefined
    },
    placeholderData: keepPreviousData,
  })

  const summary = useMemo(() => {
    const pages = query.data?.pages
    if (!pages || pages.length === 0) {
      return {
        totalGroups: 0,
        truncated: false,
        scannedAssets: 0,
        progress: null as PerceptualHashProgress | null,
        groups: [] as SimilarDuplicateGroup[],
      }
    }
    const seen = new Set<string>()
    const groups: SimilarDuplicateGroup[] = []
    for (const page of pages) {
      for (const group of page.groups) {
        if (!seen.has(group.groupId)) {
          seen.add(group.groupId)
          groups.push(group)
        }
      }
    }
    return {
      totalGroups: pages[0].totalGroups,
      truncated: pages.some((page) => page.truncated),
      scannedAssets: pages[0].scannedAssets,
      progress: pages[pages.length - 1].progress,
      groups,
    }
  }, [query.data])

  return {
    ...query,
    totalGroups: summary.totalGroups,
    truncated: summary.truncated,
    scannedAssets: summary.scannedAssets,
    progress: summary.progress,
    groups: summary.groups,
  }
}

/** 人工确认合并同指纹同库类型重复资产；成功后统一失效资产/回收站/库统计/重复列表缓存。 */
export function useMergeDuplicateAssets() {
  const queryClient = useQueryClient()
  return useMutation<MergeDuplicatesResult, unknown, MergeDuplicatesRequest>({
    mutationFn: (body) => unwrapSdkResult(mergeDuplicateAssets({ body })),
    onSuccess: () => {
      invalidateLibraryContent(queryClient)
    },
  })
}
