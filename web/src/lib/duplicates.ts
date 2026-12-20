/**
 * 同指纹重复文件体检与安全合并纯函数（D-11 / ADR-0059）。
 *
 * 边界：
 * - 跨库类型（normal 与 cos）严格隔离，禁止跨 kind 合并；
 * - 混合组（crossKind=true 且 mergeable=true，例如 2 normal + 1 cos）仅允许在同 kind 子集内选择主保留项并自动勾选同 kind 副本；
 * - 所有时间/时长/大小格式化与 UUID 幂等键复用现有 lib，不另起第二套实现。
 */
import type {
  DuplicateGroup,
  DuplicateGroupItem,
  DuplicateIgnoreItem,
  DuplicateIgnoreList,
  DuplicateIgnoreScope,
  DuplicateLibraryKind,
  MediaType,
  MergeDuplicatesResult,
  SimilarDuplicateGroupItem,
} from '@/api/generated'
import { formatBytes, formatDateTime, formatDurationSeconds } from './format'
import { randomUUID } from './uuid'

/** 单页拉取上限（协议 GET /api/v1/duplicates 默认 50、上限 200） */
export const DUPLICATES_PAGE_LIMIT = 50

/** 已允许（忽略列表）单页拉取上限（与 OpenAPI GET /api/v1/duplicates/ignores default=50 同步） */
export const DUPLICATE_IGNORES_PAGE_LIMIT = 50

/** 整组允许单次最多提交的资产数（与 OpenAPI DuplicateIgnoreCreateRequest.assetIds.maxItems=50 同步） */
export const DUPLICATE_IGNORE_MAX_GROUP_ASSETS = 50

/** 忽略列表作用域筛选：全部 / 同指纹 / 相似图 */
export type DuplicateIgnoreScopeFilter = 'all' | DuplicateIgnoreScope

export const DUPLICATE_IGNORE_SCOPE_LABELS: Record<DuplicateIgnoreScope, string> = {
  exact: '同指纹重复',
  similar: '相似图候选',
}

export const DUPLICATE_IGNORE_FILTER_OPTIONS: ReadonlyArray<{
  value: DuplicateIgnoreScopeFilter
  label: string
}> = [
  { value: 'all', label: '全部作用域' },
  { value: 'exact', label: '同指纹重复' },
  { value: 'similar', label: '相似图候选' },
]

/** 并排对比弹层统一视图项（兼容同指纹组与视觉相似组） */
export interface DuplicateCompareItem {
  assetId: string
  fileName: string
  libraryName: string
  libraryKind: DuplicateLibraryKind
  relPath: string
  mediaType: MediaType
  sizeBytes: number
  mtime: string
  width?: number | null
  height?: number | null
  contentSha256?: string | null
  thumbUrl?: string | null
  tagCount: number
  authorNames: string[]
  likeCount: number
  favorited: boolean
  viewCount: number
  playCount: number
  browseSeconds: number
  subtitleCount: number
  subtitleLanguages: string[]
  badgeLabel?: string
}

/** 列表筛选：全部 / 常规库 / COS 库 */
export type DuplicateKindFilter = 'all' | DuplicateLibraryKind

export const DUPLICATE_FILTER_OPTIONS: ReadonlyArray<{ value: DuplicateKindFilter; label: string }> = [
  { value: 'all', label: '全部库类型' },
  { value: 'normal', label: '常规库' },
  { value: 'cos', label: 'COS 库' },
]

/** 库类型中文标签 */
export const DUPLICATE_KIND_LABELS: Record<DuplicateLibraryKind, string> = {
  normal: '常规库',
  cos: 'COS 库',
}

/** 媒体类型中文标签 */
export const DUPLICATE_MEDIA_TYPE_LABELS: Record<MediaType, string> = {
  image: '图片',
  animated_image: '动图',
  video: '视频',
}

/** 分组内合并选择态 */
export interface DuplicateGroupSelection {
  keepAssetId: string | null
  mergeAssetIds: string[]
}

/** 截短 SHA-256 展示（完整指纹留在 title 提示中） */
export function shortSha256(sha256: string, length = 12): string {
  const value = sha256.trim()
  return value.length > length ? `${value.slice(0, length)}…` : value
}

/** 资产修改时间 ISO 字符串 → 本地短时间（非法或缺失显示破折号） */
export function formatDuplicateTimestamp(iso: string): string {
  if (!iso) return '—'
  const ms = Date.parse(iso)
  if (Number.isNaN(ms)) return '—'
  return formatDateTime(ms) || '—'
}

/** 累计观看时长（秒）格式化；0 秒返回 0:00 */
export function formatBrowseDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '0:00'
  return formatDurationSeconds(seconds)
}

function countByLibraryKind(items: readonly DuplicateGroupItem[]): Record<DuplicateLibraryKind, number> {
  const counts: Record<DuplicateLibraryKind, number> = { normal: 0, cos: 0 }
  for (const item of items) {
    counts[item.libraryKind] += 1
  }
  return counts
}

function itemRichnessScore(item: DuplicateGroupItem): number {
  return (
    item.tagCount +
    item.authorNames.length * 2 +
    item.subtitleCount * 2 +
    (item.favorited ? 2 : 0) +
    item.likeCount
  )
}

function compareKeepCandidate(a: DuplicateGroupItem, b: DuplicateGroupItem): number {
  const scoreDiff = itemRichnessScore(b) - itemRichnessScore(a)
  if (scoreDiff !== 0) return scoreDiff

  const activityDiff = (b.viewCount + b.playCount) - (a.viewCount + a.playCount)
  if (activityDiff !== 0) return activityDiff

  const timeA = Date.parse(a.mtime)
  const timeB = Date.parse(b.mtime)
  const validA = !Number.isNaN(timeA)
  const validB = !Number.isNaN(timeB)
  if (validA && validB && timeA !== timeB) return timeA - timeB
  if (validA !== validB) return validA ? -1 : 1

  return a.assetId.localeCompare(b.assetId)
}

function pickDefaultKeepAssetId(group: DuplicateGroup): string | null {
  if (!group.mergeable || group.items.length === 0) return null
  const counts = countByLibraryKind(group.items)
  const eligible = group.items.filter((item) => counts[item.libraryKind] >= 2)
  if (eligible.length === 0) return null
  const sorted = [...eligible].sort(compareKeepCandidate)
  return sorted[0].assetId
}

function eligibleMergeIdsForKeep(group: DuplicateGroup, keepAssetId: string | null): string[] {
  if (!group.mergeable || !keepAssetId) return []
  const keepItem = group.items.find((item) => item.assetId === keepAssetId)
  if (!keepItem) return []
  return group.items
    .filter((item) => item.assetId !== keepAssetId && item.libraryKind === keepItem.libraryKind)
    .map((item) => item.assetId)
}

/** 该资产是否允许作为主保留项（组可合并且所属库类型在组内至少有 2 条资产） */
export function canSelectAsKeep(group: DuplicateGroup, item: DuplicateGroupItem): boolean {
  if (!group.mergeable) return false
  const counts = countByLibraryKind(group.items)
  return counts[item.libraryKind] >= 2
}

/** 判断某条资产相对于当前主保留项是否属于跨库类型（必须隔离、不可参与合并） */
export function isCrossKindItem(
  group: DuplicateGroup,
  keepAssetId: string | null,
  item: DuplicateGroupItem,
): boolean {
  if (keepAssetId) {
    const keepItem = group.items.find((entry) => entry.assetId === keepAssetId)
    if (keepItem) return item.libraryKind !== keepItem.libraryKind
  }
  return group.crossKind
}

/**
 * 协调分组选择态：数据刷新或首次挂载时保证 keepAssetId 合法且 mergeAssetIds 仅含同 kind 副本。
 */
export function reconcileGroupSelection(
  group: DuplicateGroup,
  prevKeepId: string | null,
  prevMergeIds: readonly string[],
): DuplicateGroupSelection {
  if (!group.mergeable) return { keepAssetId: null, mergeAssetIds: [] }

  const prevKeepItem = prevKeepId ? group.items.find((item) => item.assetId === prevKeepId) : undefined
  const keepValid = prevKeepItem !== undefined && canSelectAsKeep(group, prevKeepItem)
  const keepAssetId = keepValid ? prevKeepItem.assetId : pickDefaultKeepAssetId(group)
  if (!keepAssetId) return { keepAssetId: null, mergeAssetIds: [] }

  const allowed = eligibleMergeIdsForKeep(group, keepAssetId)
  if (!keepValid) {
    return { keepAssetId, mergeAssetIds: allowed }
  }
  const allowedSet = new Set(allowed)
  const nextMerge = prevMergeIds.filter((id) => allowedSet.has(id))
  return { keepAssetId, mergeAssetIds: nextMerge }
}

/** 切换主保留项后，自动勾选全部与其同 libraryKind 的其余副本 */
export function selectKeepAsset(group: DuplicateGroup, keepAssetId: string): DuplicateGroupSelection {
  const target = group.items.find((item) => item.assetId === keepAssetId)
  if (!target || !canSelectAsKeep(group, target)) {
    return reconcileGroupSelection(group, null, [])
  }
  return {
    keepAssetId,
    mergeAssetIds: eligibleMergeIdsForKeep(group, keepAssetId),
  }
}

/** 切换单个同 kind 副本是否参与本次合并 */
export function toggleMergeAsset(
  group: DuplicateGroup,
  selection: DuplicateGroupSelection,
  assetId: string,
): DuplicateGroupSelection {
  const allowed = new Set(eligibleMergeIdsForKeep(group, selection.keepAssetId))
  if (!allowed.has(assetId)) return selection
  const exists = selection.mergeAssetIds.includes(assetId)
  const mergeAssetIds = exists
    ? selection.mergeAssetIds.filter((id) => id !== assetId)
    : [...selection.mergeAssetIds, assetId]
  return { keepAssetId: selection.keepAssetId, mergeAssetIds }
}

/** 计算已选待合并副本预计可释放字节数 */
export function mergeSelectionReclaimableBytes(
  group: DuplicateGroup,
  mergeAssetIds: readonly string[],
): number {
  if (mergeAssetIds.length === 0) return 0
  const selected = new Set(mergeAssetIds)
  let total = 0
  for (const item of group.items) {
    if (selected.has(item.assetId)) total += item.sizeBytes
  }
  return total
}

/** 生成本次合并请求的幂等键（同一次确认弹窗重试保持稳定） */
export function createMergeIdempotencyKey(): string {
  return randomUUID()
}

/** 生成二次确认弹窗文案（明确守恒归并、字幕迁移与回收站安全边界） */
export function buildMergeConfirmDescription(
  keepItem: DuplicateGroupItem,
  mergeItems: readonly DuplicateGroupItem[],
): string {
  const totalBytes = mergeItems.reduce((sum, item) => sum + item.sizeBytes, 0)
  const lines = [
    `保留主原件：${keepItem.fileName}（${keepItem.libraryName} · ${DUPLICATE_KIND_LABELS[keepItem.libraryKind]}）`,
    `待合并副本：${mergeItems.length} 份（预计释放 ${formatBytes(totalBytes)}）`,
    '',
    '确认合并后将执行：',
    '1. 被合并副本的标签、作者、角色、点赞、收藏、时间轴标签、观看记录与统计将守恒归并至保留项，并同步作者 TXT。',
    '2. 不冲突的外挂字幕将随动迁移；若同语言字幕存在冲突，服务端将跳过覆盖并在结果中提示警告。',
    '3. 副本物理文件将安全移入回收站（可从回收站恢复，不会直接永久删除）。',
  ]
  return lines.join('\n')
}

/** 整理服务端合并回执，供页内结构化结果卡片消费 */
export function formatMergeResultSummary(result: MergeDuplicatesResult): {
  title: string
  metrics: string[]
  warnings: string[]
} {
  return {
    title: result.replayed ? '已重放既有合并回执' : '重复资产合并完成',
    metrics: [
      `已合并 ${result.mergedAssetIds.length} 份副本`,
      `已移入回收站 ${result.trashedItems.length} 份（释放 ${formatBytes(result.reclaimedBytes)}）`,
      `已迁移外挂字幕 ${result.migratedSubtitles.length} 条`,
    ],
    warnings: result.warnings,
  }
}

/** 生成成对忽略记录的稳定 React 键（作用域 + 规范有序双 ID） */
export function duplicateIgnorePairKey(item: {
  scope: DuplicateIgnoreScope
  assetA: Pick<DuplicateIgnoreItem['assetA'], 'assetId'>
  assetB: Pick<DuplicateIgnoreItem['assetB'], 'assetId'>
}): string {
  const [first, second] =
    item.assetA.assetId <= item.assetB.assetId
      ? [item.assetA.assetId, item.assetB.assetId]
      : [item.assetB.assetId, item.assetA.assetId]
  return `${item.scope}:${first}:${second}`
}

/** 防御性规范化 GET /api/v1/duplicates/ignores 响应体 */
export function normalizeDuplicateIgnoreList(raw: unknown): DuplicateIgnoreList {
  const source = (typeof raw === 'object' && raw !== null ? raw : {}) as Record<string, unknown>
  const total =
    typeof source.total === 'number' && Number.isFinite(source.total) && source.total >= 0
      ? source.total
      : 0
  return {
    total,
    items: Array.isArray(source.items) ? (source.items as DuplicateIgnoreItem[]) : [],
  }
}

/** 同指纹重复项 → 并排对比项 */
export function buildExactCompareItem(
  item: DuplicateGroupItem,
  contentSha256: string,
  isKeep: boolean,
): DuplicateCompareItem {
  return {
    assetId: item.assetId,
    fileName: item.fileName,
    libraryName: item.libraryName,
    libraryKind: item.libraryKind,
    relPath: item.relPath,
    mediaType: item.mediaType,
    sizeBytes: item.sizeBytes,
    mtime: item.mtime,
    contentSha256,
    tagCount: item.tagCount,
    authorNames: item.authorNames,
    likeCount: item.likeCount,
    favorited: item.favorited,
    viewCount: item.viewCount,
    playCount: item.playCount,
    browseSeconds: item.browseSeconds,
    subtitleCount: item.subtitleCount,
    subtitleLanguages: item.subtitleLanguages,
    badgeLabel: isKeep ? '主保留项' : undefined,
  }
}

/** 视觉相似候选项 → 并排对比项（保留服务端签名 thumbUrl 与宽高，不额外请求详情） */
export function buildSimilarCompareItem(
  item: SimilarDuplicateGroupItem,
  isRecommendedKeep: boolean,
): DuplicateCompareItem {
  return {
    assetId: item.assetId,
    fileName: item.fileName,
    libraryName: item.libraryName,
    libraryKind: item.libraryKind,
    relPath: item.relPath,
    mediaType: item.mediaType,
    sizeBytes: item.sizeBytes,
    mtime: item.mtime,
    width: item.width,
    height: item.height,
    contentSha256: item.contentSha256,
    thumbUrl: item.thumbUrl,
    tagCount: item.tagCount,
    authorNames: item.authorNames,
    likeCount: item.likeCount,
    favorited: item.favorited,
    viewCount: item.viewCount,
    playCount: item.playCount,
    browseSeconds: item.browseSeconds,
    subtitleCount: item.subtitleCount,
    subtitleLanguages: item.subtitleLanguages,
    badgeLabel: isRecommendedKeep ? '建议保留' : `dHash ${item.dhashDistance} · pHash ${item.phashDistance}`,
  }
}
