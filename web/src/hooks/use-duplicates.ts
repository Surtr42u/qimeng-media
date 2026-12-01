/**
 * 同指纹重复体检与人工确认合并 hooks（GET /api/v1/duplicates、POST /api/v1/duplicates/merge）。
 * 组件层禁止直接调用 API，数据获取与缓存失效全部收口在此层。
 */
import { useMemo } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  listDuplicateGroups,
  mergeDuplicateAssets,
  type DuplicateGroup,
  type DuplicateGroupList,
  type MergeDuplicatesRequest,
  type MergeDuplicatesResult,
} from '@/api/generated'
import { unwrapSdkResult } from '@/lib/api-client'
import { DUPLICATES_PAGE_LIMIT, type DuplicateKindFilter } from '@/lib/duplicates'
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
export function useDuplicateGroups(kindFilter: DuplicateKindFilter, limit = DUPLICATES_PAGE_LIMIT) {
  const query = useInfiniteQuery({
    queryKey: [...DUPLICATES_QUERY_KEY, 'list', kindFilter, limit],
    initialPageParam: 0,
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
