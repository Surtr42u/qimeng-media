import { describe, expect, it } from 'vitest'
import type { StatsOverview, TrendBucket } from '@/api/generated'
import { filterTopTagsByScope } from './rank-rows'
import {
  buildActivityHeatmap,
  buildInventorySlices,
  buildTrendChartModel,
  buildViewDonutSlices,
  computeCoveragePercent,
  computeExploreSplit,
  computePeriodDelta,
  findPeakHour,
} from './stats-dashboard'

const zero = { viewCount: 0, playCount: 0, seconds: 0 }

describe('stats-dashboard 纯计算', () => {
  it('环比徽标：正增长/下降/持平及上期为零/不可比防御', () => {
    expect(computePeriodDelta(null)).toBeNull()
    expect(computePeriodDelta({ comparisonAvailable: false, viewCount: 10, previousViewCount: 5 })).toBeNull()
    expect(computePeriodDelta({ comparisonAvailable: true, viewCount: 10, previousViewCount: 0 })).toBeNull()
    expect(computePeriodDelta({ comparisonAvailable: true, viewCount: 118, previousViewCount: 100 })).toEqual({
      label: '+18% 较上期',
      tone: 'up',
    })
    expect(computePeriodDelta({ comparisonAvailable: true, viewCount: 88, previousViewCount: 100 })).toEqual({
      label: '-12% 较上期',
      tone: 'down',
    })
    expect(computePeriodDelta({ comparisonAvailable: true, viewCount: 50, previousViewCount: 50 })).toEqual({
      label: '持平 较上期',
      tone: 'flat',
    })
  })

  it('趋势图 4 视角映射正确复用既有 TrendBucket', () => {
    const buckets: TrendBucket[] = [
      {
        start: '2026-10-01',
        end: '2026-10-01',
        label: '10/01',
        viewCount: 12,
        playCount: 3,
        seconds: 125,
        mediaTypes: {
          image: { viewCount: 7, playCount: 0, seconds: 40 },
          video: { viewCount: 4, playCount: 3, seconds: 70 },
          animated_image: { viewCount: 1, playCount: 0, seconds: 15 },
        },
        sources: {
          normal: { viewCount: 9, playCount: 2, seconds: 90 },
          cos: { viewCount: 3, playCount: 1, seconds: 35 },
        },
      },
    ]

    expect(buildTrendChartModel(buckets, 'activity').rows).toEqual([{ label: '10/01', 浏览: 12, 播放: 3 }])
    expect(buildTrendChartModel(buckets, 'type').rows).toEqual([{ label: '10/01', 图片: 7, 视频: 4, 动图: 1 }])
    expect(buildTrendChartModel(buckets, 'source').rows).toEqual([{ label: '10/01', 常规: 9, COS: 3 }])
    const secondsModel = buildTrendChartModel(buckets, 'seconds')
    expect(secondsModel.rows).toEqual([{ label: '10/01', 停留时长: 125 }])
    expect(secondsModel.formatValue?.(125)).toBe('2:05')
  })

  it('库存双切换与环图维度切换兼容旧服务端缺字段', () => {
    const oldOverview: StatsOverview = {
      totalFiles: 10,
      stillImageCount: 6,
      videoCount: 3,
      animatedImageCount: 1,
      windowTotals: { viewCount: 10, playCount: 2, seconds: 100 },
      mediaTypeWindowTotals: {
        image: { viewCount: 5, playCount: 0, seconds: 40 },
        video: { viewCount: 4, playCount: 2, seconds: 50 },
        animated_image: { viewCount: 1, playCount: 0, seconds: 10 },
      },
      sourceWindowTotals: {
        normal: { viewCount: 7, playCount: 1, seconds: 70 },
        cos: { viewCount: 3, playCount: 1, seconds: 30 },
      },
    }
    expect(buildInventorySlices(oldOverview, 'type', 'count')?.map(s => s.pct)).toEqual([60, 30, 10])
    expect(buildInventorySlices(oldOverview, 'source', 'count')).toBeNull()
    expect(buildInventorySlices(oldOverview, 'type', 'bytes')).toBeNull()
    expect(buildInventorySlices(oldOverview, 'source', 'bytes')).toBeNull()

    const fullOverview: StatsOverview = {
      ...oldOverview,
      sourceNormalCount: 8,
      sourceCosCount: 2,
      per_type_size_bytes: { image: 2048, video: 6144, animated_image: 0 },
      per_source_size_bytes: { normal: 6144, cos: 2048 },
    }
    expect(buildInventorySlices(fullOverview, 'source', 'count')?.map(s => s.pct)).toEqual([80, 20])
    expect(buildInventorySlices(fullOverview, 'type', 'bytes')?.map(s => s.value)).toEqual(['2 KB', '6 KB', '0 B'])
    expect(buildInventorySlices(fullOverview, 'source', 'bytes')?.map(s => s.pct)).toEqual([75, 25])
    expect(buildViewDonutSlices(fullOverview, 'source').map(s => s.pct)).toEqual([70, 30])
    expect(buildViewDonutSlices({ ...fullOverview, windowTotals: zero }, 'type')).toEqual([])
  })

  it('库健康覆盖率与探索回访比例安全处理零分母', () => {
    expect(computeCoveragePercent(0, 0)).toBe(0)
    expect(computeCoveragePercent(3, 4)).toBe(75)
    expect(computeCoveragePercent(15, 10)).toBe(100)
    expect(computeExploreSplit(0, 0)).toBeNull()
    expect(computeExploreSplit(3, 1)).toEqual({ firstPct: 75, repeatPct: 25 })
  })

  it('24 小时峰值小时定位优先时长、次选次数、全零返回 null', () => {
    expect(findPeakHour([
      { hour: 0, seconds: 0, views: 0 },
      { hour: 1, seconds: 0, views: 0 },
    ])).toBeNull()
    expect(findPeakHour([
      { hour: 8, seconds: 100, views: 2 },
      { hour: 21, seconds: 240, views: 1 },
      { hour: 22, seconds: 240, views: 5 },
    ])).toBe(22)
  })

  it('90 天热力图补齐 7 行周列并按相对强度分档', () => {
    expect(buildActivityHeatmap([])).toBeNull()
    const model = buildActivityHeatmap([
      { start: '2026-10-01', viewCount: 0, playCount: 0, seconds: 0 },
      { start: '2026-10-02', viewCount: 1, playCount: 0, seconds: 10 },
      { start: '2026-10-03', viewCount: 4, playCount: 2, seconds: 40 },
    ], 7)
    expect(model).not.toBeNull()
    expect(model!.activeDays).toBe(2)
    expect(model!.totalViews).toBe(5)
    expect(model!.maxViews).toBe(4)
    expect(model!.weeks.every(col => col.length === 7)).toBe(true)
    const realCells = model!.weeks.flat().filter(c => !c.placeholder)
    expect(realCells.find(c => c.date === '2026-10-01')?.level).toBe(0)
    expect(realCells.find(c => c.date === '2026-10-02')?.level).toBe(1)
    expect(realCells.find(c => c.date === '2026-10-03')?.level).toBe(4)
  })

  it('标签榜作用域快筛兼容旧数据并精确过滤 video / image', () => {
    const tags = [
      { tagId: '1', tag: '动作', scope: 'video' as const, views: 9 },
      { tagId: '2', tag: '人像', scope: 'image' as const, views: 7 },
    ]
    expect(filterTopTagsByScope(tags, 'all')).toHaveLength(2)
    expect(filterTopTagsByScope(tags, 'video').map(t => t.tagId)).toEqual(['1'])
    expect(filterTopTagsByScope(tags, 'image').map(t => t.tagId)).toEqual(['2'])
  })
})
