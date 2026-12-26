/**
 * 数据页与浏览回顾纯展示计算 helper（无 React/DOM/fs 依赖，供 hooks/组件与 Node Vitest 单测共用）。
 * 仅对服务端已返回的聚合计数做显示映射、比例与分桶排版，不重算任何领域指标。
 */

import type {
  BrowsingReview,
  MediaType,
  StatsOverview,
  TrendBucket,
} from '@/api/generated'
import { LOCALE_ZH } from './constants'
import { formatBytes, formatDurationSeconds } from './format'

export type TrendViewMode = 'activity' | 'type' | 'source' | 'seconds'
export type InventoryDimension = 'type' | 'source'
export type InventoryMetric = 'count' | 'bytes'
export type DonutDimension = 'type' | 'source'
export type TagScopeFilter = 'all' | 'video' | 'image'

export interface PeriodDeltaBadge {
  label: string
  tone: 'up' | 'down' | 'flat'
}

/** 根据 BrowsingReview 的前后窗对比生成总浏览环比徽标；上期为 0 或不可比时不除零。 */
export function computePeriodDelta(
  review?: Pick<BrowsingReview, 'comparisonAvailable' | 'viewCount' | 'previousViewCount'> | null,
): PeriodDeltaBadge | null {
  if (!review || !review.comparisonAvailable || review.previousViewCount <= 0) return null
  const pct = Math.round(((review.viewCount - review.previousViewCount) / review.previousViewCount) * 100)
  if (pct > 0) return { label: `+${pct}% 较上期`, tone: 'up' }
  if (pct < 0) return { label: `${pct}% 较上期`, tone: 'down' }
  return { label: '持平 较上期', tone: 'flat' }
}

interface TrendSeriesDef {
  key: string
  label: string
  color: string
  dashed?: boolean
}

export interface TrendChartModel {
  series: TrendSeriesDef[]
  rows: Array<Record<string, string | number>>
  formatValue?: (value: number) => string
}

/** 将 TrendBucket[] 映射为 4 种趋势图视角的数据序列，全部复用已有响应零额外请求。 */
export function buildTrendChartModel(
  buckets: readonly TrendBucket[],
  mode: TrendViewMode,
): TrendChartModel {
  if (mode === 'type') {
    return {
      series: [
        { key: '图片', label: '图片', color: 'var(--qm-chart-2)' },
        { key: '视频', label: '视频', color: 'var(--qm-chart-1)' },
        { key: '动图', label: '动图', color: 'var(--qm-chart-4)' },
      ],
      rows: buckets.map((b) => ({
        label: b.label ?? '',
        图片: b.mediaTypes?.image?.viewCount ?? 0,
        视频: b.mediaTypes?.video?.viewCount ?? 0,
        动图: b.mediaTypes?.animated_image?.viewCount ?? 0,
      })),
    }
  }
  if (mode === 'source') {
    return {
      series: [
        { key: '常规', label: '常规', color: 'var(--qm-chart-1)' },
        { key: 'COS', label: 'COS', color: 'var(--qm-chart-3)' },
      ],
      rows: buckets.map((b) => ({
        label: b.label ?? '',
        常规: b.sources?.normal?.viewCount ?? 0,
        COS: b.sources?.cos?.viewCount ?? 0,
      })),
    }
  }
  if (mode === 'seconds') {
    return {
      series: [{ key: '停留时长', label: '停留时长', color: 'var(--qm-chart-2)' }],
      rows: buckets.map((b) => ({
        label: b.label ?? '',
        停留时长: b.seconds ?? 0,
      })),
      formatValue: (value) => formatDurationSeconds(value),
    }
  }
  return {
    series: [
      { key: '浏览', label: '浏览', color: 'var(--qm-primary)' },
      { key: '播放', label: '播放', color: 'var(--trend-line-sub)', dashed: true },
    ],
    rows: buckets.map((b) => ({
      label: b.label ?? '',
      浏览: b.viewCount ?? 0,
      播放: b.playCount ?? 0,
    })),
  }
}

export interface ChartSlice {
  dot: string
  arc: string
  name: string
  value: string
  pct: number
}

function toSlices(
  items: ReadonlyArray<{ name: string; raw: number; dot: string; arc: string }>,
  total: number,
  formatVal: (v: number) => string,
): ChartSlice[] {
  if (total <= 0) return []
  return items.map(({ name, raw, dot, arc }) => ({
    name,
    dot,
    arc,
    value: formatVal(raw),
    pct: (raw / total) * 100,
  }))
}

/** 媒体库概况双切换：支持按类型/按来源 × 按数量/按空间；旧服务端缺字段返回 null 区分“暂不支持”与“空库”。 */
export function buildInventorySlices(
  overview: StatsOverview | undefined,
  dimension: InventoryDimension,
  metric: InventoryMetric,
): ChartSlice[] | null {
  if (!overview) return null
  if (dimension === 'type' && metric === 'count') {
    const still = overview.stillImageCount ?? 0
    const video = overview.videoCount ?? 0
    const animated = overview.animatedImageCount ?? 0
    const total = overview.totalFiles ?? (still + video + animated)
    return toSlices(
      [
        { name: '图片', raw: still, dot: 'd2', arc: 'arc-2' },
        { name: '视频', raw: video, dot: 'd1', arc: 'arc-1' },
        { name: '动图', raw: animated, dot: 'd4', arc: 'arc-4' },
      ],
      total,
      (v) => v.toLocaleString(LOCALE_ZH),
    )
  }
  if (dimension === 'source' && metric === 'count') {
    if (overview.sourceNormalCount == null || overview.sourceCosCount == null) return null
    const normal = overview.sourceNormalCount
    const cos = overview.sourceCosCount
    return toSlices(
      [
        { name: '常规', raw: normal, dot: 'd1', arc: 'arc-1' },
        { name: 'COS', raw: cos, dot: 'd3', arc: 'arc-3' },
      ],
      normal + cos,
      (v) => v.toLocaleString(LOCALE_ZH),
    )
  }
  if (dimension === 'type' && metric === 'bytes') {
    const sizes = overview.per_type_size_bytes
    if (!sizes) return null
    const image = sizes.image ?? 0
    const video = sizes.video ?? 0
    const animated = sizes.animated_image ?? 0
    return toSlices(
      [
        { name: '图片', raw: image, dot: 'd2', arc: 'arc-2' },
        { name: '视频', raw: video, dot: 'd1', arc: 'arc-1' },
        { name: '动图', raw: animated, dot: 'd4', arc: 'arc-4' },
      ],
      image + video + animated,
      formatBytes,
    )
  }
  const sizes = overview.per_source_size_bytes
  if (!sizes) return null
  const normal = sizes.normal ?? 0
  const cos = sizes.cos ?? 0
  return toSlices(
    [
      { name: '常规', raw: normal, dot: 'd1', arc: 'arc-1' },
      { name: 'COS', raw: cos, dot: 'd3', arc: 'arc-3' },
    ],
    normal + cos,
    formatBytes,
  )
}

/** 浏览量占比环图切片：按类型（默认，保持图片/视频/动图顺序）或按来源（常规/COS）。 */
export function buildViewDonutSlices(
  overview: StatsOverview | undefined,
  dimension: DonutDimension,
): ChartSlice[] {
  const total = overview?.windowTotals?.viewCount ?? 0
  if (!overview || total <= 0) return []
  if (dimension === 'source') {
    const normal = overview.sourceWindowTotals?.normal?.viewCount ?? 0
    const cos = overview.sourceWindowTotals?.cos?.viewCount ?? 0
    return toSlices(
      [
        { name: '常规', raw: normal, dot: 'd1', arc: 'arc-1' },
        { name: 'COS', raw: cos, dot: 'd3', arc: 'arc-3' },
      ],
      total,
      (v) => v.toLocaleString(LOCALE_ZH),
    )
  }
  return toSlices(
    [
      { name: '图片', raw: overview.mediaTypeWindowTotals?.image?.viewCount ?? 0, dot: 'd2', arc: 'arc-2' },
      { name: '视频', raw: overview.mediaTypeWindowTotals?.video?.viewCount ?? 0, dot: 'd1', arc: 'arc-1' },
      { name: '动图', raw: overview.mediaTypeWindowTotals?.animated_image?.viewCount ?? 0, dot: 'd4', arc: 'arc-4' },
    ],
    total,
    (v) => v.toLocaleString(LOCALE_ZH),
  )
}

/** 百分比安全计算（0..100，分母 ≤0 返回 0）。 */
export function computeCoveragePercent(count: number, total: number): number {
  if (!Number.isFinite(count) || !Number.isFinite(total) || total <= 0) return 0
  return Math.min(100, Math.max(0, (count / total) * 100))
}

/** 探索与回访双色比例条数据；无记录返回 null。 */
export function computeExploreSplit(
  firstViews: number,
  repeatViews: number,
): { firstPct: number; repeatPct: number } | null {
  const total = Math.max(0, firstViews) + Math.max(0, repeatViews)
  if (total <= 0) return null
  const firstPct = (Math.max(0, firstViews) / total) * 100
  return { firstPct, repeatPct: Math.max(0, 100 - firstPct) }
}

/** 24 小时柱图默认峰值小时：优先最高停留时长，其次最高浏览次数，全零返回 null。 */
export function findPeakHour(
  hours: ReadonlyArray<{ hour: number; seconds: number; views: number }>,
): number | null {
  let best: { hour: number; seconds: number; views: number } | null = null
  for (const item of hours) {
    if (item.seconds <= 0 && item.views <= 0) continue
    if (
      best === null ||
      item.seconds > best.seconds ||
      (item.seconds === best.seconds && item.views > best.views) ||
      (item.seconds === best.seconds && item.views === best.views && item.hour < best.hour)
    ) {
      best = item
    }
  }
  return best ? best.hour : null
}

type HeatmapLevel = 0 | 1 | 2 | 3 | 4

export interface HeatmapCell {
  date: string
  viewCount: number
  playCount: number
  seconds: number
  level: HeatmapLevel
  placeholder?: boolean
}

export interface ActivityHeatmapModel {
  /** 按周列排列，每列 7 格（周一=0 .. 周日=6） */
  weeks: HeatmapCell[][]
  activeDays: number
  totalViews: number
  maxViews: number
  startDate: string
  endDate: string
}

const HEATMAP_DAY_MS = 86_400_000

function parseUtcDateMs(day: string): number | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day)
  if (!match) return null
  return Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3]))
}

function formatUtcDay(ms: number): string {
  const d = new Date(ms)
  const p = (n: number) => String(n).padStart(2, '0')
  return `${d.getUTCFullYear()}-${p(d.getUTCMonth() + 1)}-${p(d.getUTCDate())}`
}

function heatLevel(views: number, maxViews: number): HeatmapLevel {
  if (views <= 0 || maxViews <= 0) return 0
  const ratio = views / maxViews
  if (ratio <= 0.25) return 1
  if (ratio <= 0.5) return 2
  if (ratio <= 0.75) return 3
  return 4
}

/** 将近 90 天日趋势分桶排版为 GitHub 风格 7 行（周一至周日）活跃热力图。 */
export function buildActivityHeatmap(
  buckets: readonly TrendBucket[],
  days = 90,
): ActivityHeatmapModel | null {
  const validDays = buckets
    .map((b) => ({
      day: (b.start ?? '').slice(0, 10),
      viewCount: Math.max(0, b.viewCount ?? 0),
      playCount: Math.max(0, b.playCount ?? 0),
      seconds: Math.max(0, b.seconds ?? 0),
    }))
    .filter((entry) => parseUtcDateMs(entry.day) !== null)

  if (!validDays.length) return null

  const byDay = new Map<string, { viewCount: number; playCount: number; seconds: number }>()
  let maxMs = -Infinity
  let minMs = Infinity
  for (const entry of validDays) {
    const ms = parseUtcDateMs(entry.day)!
    if (ms > maxMs) maxMs = ms
    if (ms < minMs) minMs = ms
    const prev = byDay.get(entry.day)
    byDay.set(entry.day, {
      viewCount: (prev?.viewCount ?? 0) + entry.viewCount,
      playCount: (prev?.playCount ?? 0) + entry.playCount,
      seconds: (prev?.seconds ?? 0) + entry.seconds,
    })
  }

  const endMs = maxMs
  const span = Math.max(1, days)
  const startMs = Math.min(minMs, endMs - (span - 1) * HEATMAP_DAY_MS)
  const rawCells: HeatmapCell[] = []
  let maxViews = 0
  let totalViews = 0
  let activeDays = 0

  for (let ms = startMs; ms <= endMs; ms += HEATMAP_DAY_MS) {
    const day = formatUtcDay(ms)
    const entry = byDay.get(day)
    const viewCount = entry?.viewCount ?? 0
    const playCount = entry?.playCount ?? 0
    const seconds = entry?.seconds ?? 0
    if (viewCount > 0 || playCount > 0 || seconds > 0) activeDays += 1
    totalViews += viewCount
    if (viewCount > maxViews) maxViews = viewCount
    rawCells.push({ date: day, viewCount, playCount, seconds, level: 0 })
  }

  const leveled = rawCells.map((cell) => ({
    ...cell,
    level: heatLevel(cell.viewCount, maxViews),
  }))

  // 周一=0 .. 周日=6 前补空占位
  const startWeekday = (new Date(startMs).getUTCDay() + 6) % 7
  const padded: HeatmapCell[] = [
    ...Array.from({ length: startWeekday }, (_, idx) => ({
      date: `pad-start-${idx}`,
      viewCount: 0,
      playCount: 0,
      seconds: 0,
      level: 0 as HeatmapLevel,
      placeholder: true,
    })),
    ...leveled,
  ]

  const weeks: HeatmapCell[][] = []
  for (let i = 0; i < padded.length; i += 7) {
    const slice = padded.slice(i, i + 7)
    while (slice.length < 7) {
      slice.push({
        date: `pad-end-${i + slice.length}`,
        viewCount: 0,
        playCount: 0,
        seconds: 0,
        level: 0,
        placeholder: true,
      })
    }
    weeks.push(slice)
  }

  return {
    weeks,
    activeDays,
    totalViews,
    maxViews,
    startDate: formatUtcDay(startMs),
    endDate: formatUtcDay(endMs),
  }
}

/** 媒体类型短文案（常看作品列表徽标共用）。 */
export function mediaTypeShortLabel(mediaType: MediaType): string {
  if (mediaType === 'video') return '视频'
  if (mediaType === 'animated_image') return '动图'
  return '图片'
}
