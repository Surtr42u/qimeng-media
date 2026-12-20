/**
 * 视觉相似图候选纯函数与常量（GET /api/v1/duplicates/similar，Phase 6 D-13 / D-15 / D-19）。
 *
 * 边界：
 * - 仅用于只读视觉相似审阅、筛选参数构造、距离/分辨率/进度格式化与同指纹提示；
 * - 严禁自动删除，严禁对不同 SHA-256 的相似资产直接发起合并请求；
 * - 所有阈值/上限常量与 api/openapi.yaml 双向同步并具名定义，不使用裸魔法数。
 */
import type {
  ListSimilarDuplicateGroupsData,
  MediaType,
  PerceptualHashProgress,
  SimilarDuplicateGroup,
  SimilarDuplicateGroupItem,
  SimilarDuplicateGroupList,
} from '@/api/generated'
import { LOCALE_ZH } from './constants'
import type { DuplicateKindFilter } from './duplicates'

/** 视觉相似单页拉取默认上限（与 api/openapi.yaml GET /api/v1/duplicates/similar limit default=30、max=100 同步） */
export const SIMILAR_DUPLICATES_PAGE_LIMIT = 30

/** 单次服务端聚类的候选资产上限（与 api/openapi.yaml SimilarDuplicateGroupList.truncated 50,000 上限同步） */
export const SIMILAR_DUPLICATES_SCAN_CAP = 50_000

/** 重复文件体检三标签页键（与 URL ?tab=exact|similar|ignored 同步） */
export const DUPLICATES_TAB_EXACT = 'exact'
export const DUPLICATES_TAB_SIMILAR = 'similar'
export const DUPLICATES_TAB_IGNORED = 'ignored'
export type DuplicatesTab =
  | typeof DUPLICATES_TAB_EXACT
  | typeof DUPLICATES_TAB_SIMILAR
  | typeof DUPLICATES_TAB_IGNORED

/** 相似图候选媒体类型筛选：全部 / 图片 / 动图 / 视频 */
export type SimilarMediaTypeFilter = 'all' | MediaType

export const SIMILAR_MEDIA_TYPE_OPTIONS: ReadonlyArray<{ value: SimilarMediaTypeFilter; label: string }> = [
  { value: 'all', label: '全部类型' },
  { value: 'image', label: '图片' },
  { value: 'animated_image', label: '动图' },
  { value: 'video', label: '视频' },
]

/** 视觉相似度档位阈值常量（协议 maxDhashDistance/maxPhashDistance 取值 0..20，标准档与 OpenAPI 默认值 8/10 双向同步） */
export const SIMILAR_STRICT_MAX_DHASH = 4
export const SIMILAR_STRICT_MAX_PHASH = 6
export const SIMILAR_STANDARD_MAX_DHASH = 8
export const SIMILAR_STANDARD_MAX_PHASH = 10
export const SIMILAR_LOOSE_MAX_DHASH = 12
export const SIMILAR_LOOSE_MAX_PHASH = 14

export type SimilarThresholdPresetKey = 'strict' | 'standard' | 'loose'

export interface SimilarThresholdPreset {
  readonly key: SimilarThresholdPresetKey
  readonly label: string
  readonly detail: string
  readonly maxDhashDistance: number
  readonly maxPhashDistance: number
}

export const SIMILAR_THRESHOLD_PRESETS: ReadonlyArray<SimilarThresholdPreset> = [
  {
    key: 'strict',
    label: '严格',
    detail: `d≤${SIMILAR_STRICT_MAX_DHASH} · p≤${SIMILAR_STRICT_MAX_PHASH}`,
    maxDhashDistance: SIMILAR_STRICT_MAX_DHASH,
    maxPhashDistance: SIMILAR_STRICT_MAX_PHASH,
  },
  {
    key: 'standard',
    label: '标准',
    detail: `d≤${SIMILAR_STANDARD_MAX_DHASH} · p≤${SIMILAR_STANDARD_MAX_PHASH}`,
    maxDhashDistance: SIMILAR_STANDARD_MAX_DHASH,
    maxPhashDistance: SIMILAR_STANDARD_MAX_PHASH,
  },
  {
    key: 'loose',
    label: '宽松',
    detail: `d≤${SIMILAR_LOOSE_MAX_DHASH} · p≤${SIMILAR_LOOSE_MAX_PHASH}`,
    maxDhashDistance: SIMILAR_LOOSE_MAX_DHASH,
    maxPhashDistance: SIMILAR_LOOSE_MAX_PHASH,
  },
]

export const DEFAULT_SIMILAR_PRESET: SimilarThresholdPresetKey = 'standard'

export interface SimilarDuplicatesFilterState {
  kind: DuplicateKindFilter
  mediaType: SimilarMediaTypeFilter
  preset: SimilarThresholdPresetKey
  includeExact: boolean
}

export const DEFAULT_SIMILAR_FILTERS: SimilarDuplicatesFilterState = {
  kind: 'all',
  mediaType: 'all',
  preset: DEFAULT_SIMILAR_PRESET,
  includeExact: false,
}

/** 解析 URL ?tab 参数（缺省或未知值回落至 exact 同指纹标签页） */
export function parseDuplicatesTab(raw: string | null): DuplicatesTab {
  if (raw === DUPLICATES_TAB_SIMILAR) return DUPLICATES_TAB_SIMILAR
  if (raw === DUPLICATES_TAB_IGNORED) return DUPLICATES_TAB_IGNORED
  return DUPLICATES_TAB_EXACT
}

/** 更新 URL ?tab 参数，同时保留 from=service 等既有来源查询参数 */
export function writeDuplicatesTabParam(prev: URLSearchParams, tab: DuplicatesTab): URLSearchParams {
  const next = new URLSearchParams(prev)
  next.set('tab', tab)
  return next
}

/** 按键读取相似度档位配置（保证返回值恒有效） */
export function getSimilarThresholdPreset(key: SimilarThresholdPresetKey): SimilarThresholdPreset {
  return SIMILAR_THRESHOLD_PRESETS.find((item) => item.key === key) ?? SIMILAR_THRESHOLD_PRESETS[1]
}

/** 判断当前筛选是否偏离默认态，用于决定空态是否展示一键重置按钮 */
export function hasActiveSimilarFilters(filters: SimilarDuplicatesFilterState): boolean {
  return (
    filters.kind !== DEFAULT_SIMILAR_FILTERS.kind ||
    filters.mediaType !== DEFAULT_SIMILAR_FILTERS.mediaType ||
    filters.preset !== DEFAULT_SIMILAR_FILTERS.preset ||
    filters.includeExact !== DEFAULT_SIMILAR_FILTERS.includeExact
  )
}

/** 构造 GET /api/v1/duplicates/similar 精确查询参数 */
export function buildSimilarQueryParams(
  filters: SimilarDuplicatesFilterState,
  limit: number,
  offset: number,
): NonNullable<ListSimilarDuplicateGroupsData['query']> {
  const preset = getSimilarThresholdPreset(filters.preset)
  return {
    limit,
    offset,
    ...(filters.kind !== 'all' ? { kind: filters.kind } : {}),
    ...(filters.mediaType !== 'all' ? { mediaType: filters.mediaType } : {}),
    maxDhashDistance: preset.maxDhashDistance,
    maxPhashDistance: preset.maxPhashDistance,
    includeExact: filters.includeExact,
  }
}

/** 像素分辨率展示（宽或高缺失/非正数时显示「分辨率未知」） */
export function formatResolution(width?: number | null, height?: number | null): string {
  if (
    typeof width === 'number' &&
    typeof height === 'number' &&
    Number.isFinite(width) &&
    Number.isFinite(height) &&
    width > 0 &&
    height > 0
  ) {
    return `${Math.round(width)} × ${Math.round(height)}`
  }
  return '分辨率未知'
}

/** 汉明距离区间格式化（上下界相等显示单值，不等显示 min–max） */
export function formatDistanceRange(min: number, max: number): string {
  return min === max ? `${min}` : `${min}–${max}`
}

/** 相似组头部汉明距离范围摘要 */
export function formatSimilarGroupDistanceSummary(
  group: Pick<SimilarDuplicateGroup, 'minDhashDistance' | 'maxDhashDistance' | 'minPhashDistance' | 'maxPhashDistance'>,
): string {
  return `dHash ${formatDistanceRange(group.minDhashDistance, group.maxDhashDistance)} · pHash ${formatDistanceRange(group.minPhashDistance, group.maxPhashDistance)}`
}

/**
 * 检测相似组内是否存在 ≥2 条成员共享同一非空 contentSha256：
 * 返回去重且按首次出现顺序排列的共享指纹列表，供卡片引导切换至「同指纹重复」页处理。
 */
export function findSharedExactSha256(
  items: ReadonlyArray<Pick<SimilarDuplicateGroupItem, 'contentSha256'>>,
): string[] {
  const counts = new Map<string, number>()
  for (const item of items) {
    const hash = typeof item.contentSha256 === 'string' ? item.contentSha256.trim() : ''
    if (!hash) continue
    counts.set(hash, (counts.get(hash) ?? 0) + 1)
  }
  const shared: string[] = []
  for (const [hash, count] of counts) {
    if (count >= 2) shared.push(hash)
  }
  return shared
}

/** 推荐保留锚点置顶展示，其余成员保留服务端返回顺序 */
export function sortSimilarGroupItems(
  group: Pick<SimilarDuplicateGroup, 'recommendedKeepAssetId' | 'items'>,
): SimilarDuplicateGroupItem[] {
  const anchorIndex = group.items.findIndex((item) => item.assetId === group.recommendedKeepAssetId)
  if (anchorIndex <= 0) return [...group.items]
  const anchor = group.items[anchorIndex]
  return [anchor, ...group.items.slice(0, anchorIndex), ...group.items.slice(anchorIndex + 1)]
}

/** 感知哈希补算进度展示模型（相似图候选页与维护概览共用单一来源） */
export interface PerceptualHashProgressView {
  percent: number | null
  percentLabel: string
  stateLabel: string
  algoLabel: string
  caption: string
  totalAssets: number
  hashedAssets: number
  pendingAssets: number
  missingThumbAssets: number
  running: boolean
}

function clampPercent(value: number): number | null {
  return Number.isFinite(value) ? Math.min(100, Math.max(0, value)) : null
}

/** 将服务端 PerceptualHashProgress 映射为统一的中文进度展示口径 */
export function describePerceptualHashProgress(
  progress?: PerceptualHashProgress | null,
  options?: { missingReason?: 'loading' | 'unsupported' },
): PerceptualHashProgressView {
  if (!progress) {
    const unsupported = options?.missingReason === 'unsupported'
    return {
      percent: null,
      percentLabel: '—',
      stateLabel: unsupported ? '未提供' : '等待状态',
      algoLabel: '—',
      caption: unsupported
        ? '当前服务端未返回感知哈希进度（可能需升级服务端）'
        : '暂未取得感知哈希补算进度',
      totalAssets: 0,
      hashedAssets: 0,
      pendingAssets: 0,
      missingThumbAssets: 0,
      running: false,
    }
  }

  const percent = clampPercent(progress.progressPercent)
  const total = Math.max(0, progress.totalAssets)
  const hashed = Math.max(0, progress.hashedAssets)
  const pending = Math.max(0, progress.pendingAssets)
  const missingThumb = Math.max(0, progress.missingThumbAssets)
  const algoLabel = progress.algoVersion.trim() || '—'

  const stateLabel =
    total === 0
      ? '暂无资产'
      : pending === 0
        ? '已完成'
        : progress.running
          ? '补算中'
          : missingThumb >= pending
            ? '等待缩略图'
            : '等待让路'

  let caption: string
  if (total === 0) {
    caption = '启用媒体库暂无资产，无需计算感知哈希'
  } else if (pending === 0) {
    caption = `全部 ${total.toLocaleString(LOCALE_ZH)} 项已完成感知哈希索引`
  } else {
    const thumbNote =
      missingThumb > 0 ? `（含 ${missingThumb.toLocaleString(LOCALE_ZH)} 项缺 1024px 缩略图）` : ''
    caption = `已算 ${hashed.toLocaleString(LOCALE_ZH)} / ${total.toLocaleString(LOCALE_ZH)} · 待算 ${pending.toLocaleString(LOCALE_ZH)}${thumbNote}`
  }

  return {
    percent,
    percentLabel: percent == null ? '—' : Number.isInteger(percent) ? `${percent}%` : `${percent.toFixed(1)}%`,
    stateLabel,
    algoLabel,
    caption,
    totalAssets: total,
    hashedAssets: hashed,
    pendingAssets: pending,
    missingThumbAssets: missingThumb,
    running: progress.running,
  }
}

function finiteNonNegative(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : 0
}

function normalizePerceptualHashProgress(raw: unknown): PerceptualHashProgress {
  const source = (typeof raw === 'object' && raw !== null ? raw : {}) as Record<string, unknown>
  const pct =
    typeof source.progressPercent === 'number' && Number.isFinite(source.progressPercent)
      ? Math.min(100, Math.max(0, source.progressPercent))
      : 0
  return {
    totalAssets: finiteNonNegative(source.totalAssets),
    hashedAssets: finiteNonNegative(source.hashedAssets),
    pendingAssets: finiteNonNegative(source.pendingAssets),
    missingThumbAssets: finiteNonNegative(source.missingThumbAssets),
    progressPercent: pct,
    running: source.running === true,
    algoVersion: typeof source.algoVersion === 'string' ? source.algoVersion : '',
  }
}

/** 防御性规范化 GET /api/v1/duplicates/similar 响应体 */
export function normalizeSimilarDuplicateGroupList(raw: unknown): SimilarDuplicateGroupList {
  const source = (typeof raw === 'object' && raw !== null ? raw : {}) as Record<string, unknown>
  return {
    totalGroups: finiteNonNegative(source.totalGroups),
    truncated: source.truncated === true,
    scannedAssets: finiteNonNegative(source.scannedAssets),
    progress: normalizePerceptualHashProgress(source.progress),
    groups: Array.isArray(source.groups) ? (source.groups as SimilarDuplicateGroup[]) : [],
  }
}
