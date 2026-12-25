/**
 * 浏览/播放趋势折线（数据页）。recharts 实现（选型 ADR-0016）：悬停提示、
 * 参考线、高亮点均为库内置能力（Tooltip + activeDot + cursor），替代此前
 * 手搓 HTML 覆盖层（与曲线对不齐，2026-09-05 用户拍板换库）。
 * 纯渲染组件：输入分桶数组，不触网（铁律 7）。颜色走 CSS 变量，与图例同源。
 */

import {
  CartesianGrid,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts'
import type { TrendBucket } from '@/api/generated'
import { buildTrendChartModel, type TrendViewMode } from '@/lib/stats-dashboard'
import { EmptyNote } from './EmptyNote'
import { TIP_STYLE, TrendLegend } from './chart-shared'

export function TrendChart({
  buckets,
  mode = 'activity',
}: {
  buckets: TrendBucket[]
  mode?: TrendViewMode
}) {
  if (!buckets.length) return <EmptyNote />
  const model = buildTrendChartModel(buckets, mode)

  return (
    <>
      <TrendLegend items={model.series.map(({ label, color }) => ({ label, color }))} />
      <ResponsiveContainer width="100%" height={210}>
        <LineChart data={model.rows} margin={{ top: 8, right: 10, left: 0, bottom: 0 }}>
          <CartesianGrid vertical={false} stroke="var(--qm-border)" strokeDasharray="3 3" strokeOpacity={0.75} />
          <XAxis
            dataKey="label"
            tick={{ fontSize: 10, fill: 'var(--text-sub)' }}
            tickLine={false}
            axisLine={false}
            interval="preserveStartEnd"
            minTickGap={40}
          />
          <YAxis
            width={mode === 'seconds' ? 46 : 32}
            tick={{ fontSize: 10, fill: 'var(--text-sub)' }}
            tickLine={false}
            axisLine={false}
            allowDecimals={false}
            tickFormatter={
              mode === 'seconds'
                ? (v: number) => (v >= 120 ? `${Math.round(v / 60)}m` : `${Math.round(v)}s`)
                : undefined
            }
          />
          <Tooltip
            {...TIP_STYLE}
            formatter={
              model.formatValue
                ? (value, name) => [model.formatValue!(Number(value)), String(name)]
                : undefined
            }
          />
          {model.series.map((s) => (
            <Line
              key={s.key}
              type="monotone"
              dataKey={s.key}
              name={s.label}
              stroke={s.color}
              strokeWidth={2}
              strokeDasharray={s.dashed ? '4 4' : undefined}
              dot={false}
              activeDot={{ r: 4, fill: s.color }}
              isAnimationActive={false}
            />
          ))}
        </LineChart>
      </ResponsiveContainer>
    </>
  )
}
