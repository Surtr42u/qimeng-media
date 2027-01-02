/**
 * 同指纹重复体检、视觉相似候选、成对忽略（允许/批准）与人工确认合并 hooks
 * （GET /api/v1/duplicates、GET /api/v1/duplicates/similar、
 *  GET/POST/DELETE /api/v1/duplicates/ignores、POST /api/v1/duplicates/merge）。
 * 组件层禁止直接调用 API，数据获取与缓存失效全部收口在此层。
 */
import { useMemo } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  createDuplicateIgnores,
  deleteDuplicateIgnore,
  listDuplicateGroups,
  listDuplicateIgnores,
  listSimilarDuplicateGroups,
  mergeDuplicateAssets,
  type DuplicateGroup,
  type DuplicateGroupList,
  type DuplicateIgnoreCreateRequest,
  type DuplicateIgnoreCreateResponse,
  type DuplicateIgnoreItem,
  type DuplicateIgnoreScope,
  type MergeDuplicatesRequest,
  type MergeDuplicatesResult,
  type PerceptualHashProgress,
  type SimilarDuplicateGroup,
} from '@/api/generated'
import { unwrapSdkResult } from '@/lib/api-client'
import {
  DUPLICATES_PAGE_LIMIT,
  DUPLICATE_IGNORES_PAGE_LIMIT,
  duplicateIgnorePairKey,
  normalizeDuplicateIgnoreList,
  type DuplicateIgnoreScopeFilter,
  type DuplicateKindFilter,
} from '@/lib/duplicates'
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
    queryFn: async ({ pageParam, signal }) =>
      normalizeDuplicateGroupList(
        await unwrapSdkResult(
          listDuplicateGroups({
            query: {
              limit,
              offset: pageParam,
              ...(kindFilter !== 'all' ? { kind: kindFilter } : {}),
            },
            signal,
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
    queryFn: async ({ pageParam, signal }) =>
      normalizeSimilarDuplicateGroupList(
        await unwrapSdkResult(
          listSimilarDuplicateGroups({
            query: buildSimilarQueryParams(filters, limit, pageParam),
            signal,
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

/** 分页拉取当前有效的重复/相似成对忽略记录（BL-DUP-3）。 */
export function useDuplicateIgnores(
  scopeFilter: DuplicateIgnoreScopeFilter,
  limit = DUPLICATE_IGNORES_PAGE_LIMIT,
  enabled = true,
) {
  const query = useInfiniteQuery({
    queryKey: [...DUPLICATES_QUERY_KEY, 'ignores', scopeFilter, limit],
    initialPageParam: 0,
    enabled,
    queryFn: async ({ pageParam, signal }) =>
      normalizeDuplicateIgnoreList(
        await unwrapSdkResult(
          listDuplicateIgnores({
            query: {
              limit,
              offset: pageParam,
              ...(scopeFilter !== 'all' ? { scope: scopeFilter } : {}),
            },
            signal,
          }),
        ),
      ),
    getNextPageParam: (lastPage, allPages) => {
      const loaded = allPages.reduce((sum, page) => sum + page.items.length, 0)
      return lastPage.items.length >= limit && loaded < lastPage.total ? loaded : undefined
    },
    placeholderData: keepPreviousData,
  })

  const summary = useMemo(() => {
    const pages = query.data?.pages
    if (!pages || pages.length === 0) {
      return { total: 0, items: [] as DuplicateIgnoreItem[] }
    }
    const seen = new Set<string>()
    const items: DuplicateIgnoreItem[] = []
    for (const page of pages) {
      for (const item of page.items) {
        const key = duplicateIgnorePairKey(item)
        if (!seen.has(key)) {
          seen.add(key)
          items.push(item)
        }
      }
    }
    return { total: pages[0].total, items }
  }, [query.data])

  return {
    ...query,
    total: summary.total,
    items: summary.items,
  }
}

/** 批量创建或刷新重复/相似成对忽略记录；仅影响体检视图，成功后刷新 exact/similar/ignores 查询。 */
export function useCreateDuplicateIgnores() {
  const queryClient = useQueryClient()
  return useMutation<DuplicateIgnoreCreateResponse, unknown, DuplicateIgnoreCreateRequest>({
    mutationFn: (body) => unwrapSdkResult(createDuplicateIgnores({ body })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: DUPLICATES_QUERY_KEY })
    },
  })
}

export interface DeleteDuplicateIgnoreParams {
  scope: DuplicateIgnoreScope
  assetIdA: string
  assetIdB: string
}

/** 撤销单条重复/相似成对忽略记录；成功后立即刷新体检列表与已允许列表。 */
export function useDeleteDuplicateIgnore() {
  const queryClient = useQueryClient()
  return useMutation<void, unknown, DeleteDuplicateIgnoreParams>({
    mutationFn: async (query) => {
      await unwrapSdkResult(deleteDuplicateIgnore({ query }))
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: DUPLICATES_QUERY_KEY })
    },
  })
}
