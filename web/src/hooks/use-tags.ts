/**
 * 双域层级标签 hooks（ADR-0060 / T-03；铁律 7：组件不直接调 API）。
 * 数据源 GET/POST/PATCH/DELETE /api/v1/tags：支持 scope（video/image）与
 * includeHidden 查询过滤；所有变更统一失效 tags 与 assets 根键缓存。
 */

import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import {
  deleteApiV1TagsByTagId,
  getApiV1Tags,
  patchApiV1TagsByTagId,
  postApiV1Tags,
  type CreateTagRequest,
  type TagDeleteChildPolicy,
  type TagScope,
  type UpdateTagRequest,
} from '@/api/generated'
import { unwrapSdkResult } from '@/lib/api-client'
import { ASSETS_QUERY_KEY, TAGS_QUERY_KEY } from '@/lib/query-keys'
import { sortTagsByName } from '@/lib/tag-order'

export interface UseTagsOptions {
  scope?: TagScope
  includeHidden?: boolean
  enabled?: boolean
}

function invalidateTagRelated(qc: QueryClient): void {
  void qc.invalidateQueries({ queryKey: TAGS_QUERY_KEY })
  void qc.invalidateQueries({ queryKey: ASSETS_QUERY_KEY })
}

/** 双域层级标签列表（支持按作用域与隐标签过滤，按中文拼音 + 数字自然序排序） */
export function useTags(options?: UseTagsOptions) {
  const scope = options?.scope
  const includeHidden = Boolean(options?.includeHidden)
  const enabled = options?.enabled ?? true
  return useQuery({
    queryKey: [...TAGS_QUERY_KEY, scope ?? 'all', includeHidden],
    queryFn: ({ signal }) =>
      unwrapSdkResult(
        getApiV1Tags({
          query: {
            ...(scope ? { scope } : {}),
            ...(includeHidden ? { includeHidden: true } : {}),
          },
          signal,
        }),
      ),
    select: sortTagsByName,
    enabled,
  })
}

/** 新建标签（支持指定 scope/parentId/hidden）；成功后失效标签池与相关资产缓存 */
export function useCreateTag() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: CreateTagRequest) => unwrapSdkResult(postApiV1Tags({ body })),
    onSuccess: () => invalidateTagRelated(qc),
  })
}

/** 更新标签（改名、调整父级/clearParent 升级顶级、切换隐标签）；成功后失效标签与资产缓存 */
export function useUpdateTag() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (args: { tagId: string; body: UpdateTagRequest }) =>
      unwrapSdkResult(patchApiV1TagsByTagId({ path: { tagId: args.tagId }, body: args.body })),
    onSuccess: () => invalidateTagRelated(qc),
  })
}

/** 删除标签（存在子标签且未指定 childPolicy 时抛出 409 TAG_HAS_CHILDREN 供弹窗解析） */
export function useDeleteTag() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (args: { tagId: string; childPolicy?: TagDeleteChildPolicy }) =>
      unwrapSdkResult(
        deleteApiV1TagsByTagId({
          path: { tagId: args.tagId },
          ...(args.childPolicy ? { query: { childPolicy: args.childPolicy } } : {}),
        }),
      ),
    onSuccess: () => invalidateTagRelated(qc),
  })
}
