/**
 * 上传 query 参数构造（纯函数；hooks/use-upload.ts 消费，裸 XHR 场景）。
 *
 * 为什么抽成纯函数：协议参数组（libraryId/dir/filename，api/openapi.yaml
 * POST /assets/upload query）的组装口径单一来源——多端各自拼、或散落在
 * XHR 回调里手抄都会漂移；行为由 upload-params.test.ts 锁定（AI_README
 * 「测试锁定」）。
 *
 * 口径（2026-09-25 协议批）：上传三参数挂靠（authorId/authorName/source）
 * 已退役——作者/来源的编辑归资产编辑页（PUT /assets/{assetId}/authors +
 * PUT /authors/{authorId}/sources），上传只负责把文件放进目标目录。
 */

import type { DuplicatePolicy } from '@/api/generated'

/** 上传重复文件处理策略选项（与 OpenAPI DuplicatePolicy 枚举严格对齐）。 */
export const DUPLICATE_POLICY_OPTIONS: ReadonlyArray<{
  value: DuplicatePolicy
  label: string
  hint: string
}> = [
  { value: 'skip', label: '跳过重复（默认）', hint: '命中同大小且同 SHA-256 的已有文件时不重复入库' },
  { value: 'allow', label: '强制保留副本', hint: '即使库内已有同指纹文件，仍照常落盘并新建记录' },
  { value: 'reject', label: '拒绝并提示冲突', hint: '命中同指纹已有文件时拦截本次上传并标为失败（409）' },
]

export function duplicatePolicyLabel(policy: DuplicatePolicy): string {
  return DUPLICATE_POLICY_OPTIONS.find((opt) => opt.value === policy)?.label ?? policy
}

/** 组装上传 query（三个必填项；dir 空 = 库根，协议语义原样透传） */
export function buildUploadQuery(
  libraryId: string,
  dir: string,
  filename: string,
  uploadId?: string,
  sourceMtime?: number,
  duplicatePolicy?: DuplicatePolicy,
): URLSearchParams {
  const params = new URLSearchParams({ libraryId, dir, filename })
  if (uploadId) params.set('uploadId', uploadId)
  if (sourceMtime !== undefined) params.set('sourceMtime', String(sourceMtime))
  if (duplicatePolicy !== undefined) params.set('duplicatePolicy', duplicatePolicy)
  return params
}
