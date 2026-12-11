/**
 * 感知哈希（dHash/pHash）后台补算实时进度与截断提示卡：
 * 展示已完成/总数、百分比进度条、待算与缺 1024px 缩略图提示、算法版本及 50,000 候选截断警告。
 */
import { AlertTriangle, Image as ImageIcon } from 'lucide-react'
import type { PerceptualHashProgress } from '@/api/generated'
import { LOCALE_ZH } from '@/lib/constants'
import {
  SIMILAR_DUPLICATES_SCAN_CAP,
  describePerceptualHashProgress,
} from '@/lib/similar-duplicates'

export function PerceptualHashProgressCard({
  progress,
  scannedAssets,
  truncated,
  hasData,
}: {
  progress: PerceptualHashProgress | null
  scannedAssets: number
  truncated: boolean
  hasData: boolean
}) {
  const view = describePerceptualHashProgress(progress, { missingReason: 'loading' })

  return (
    <section className="chart-card dup-progress-card" aria-label="感知哈希补算进度">
      <div className="dup-progress-head">
        <div className="dup-progress-title">
          <ImageIcon aria-hidden="true" />
          <h3>感知哈希补算进度（dHash / pHash）</h3>
          <span className="dup-meta-chip">{view.stateLabel}</span>
          <span className="dup-meta-chip">算法 {view.algoLabel}</span>
        </div>
        <strong className="dup-progress-percent">{view.percentLabel}</strong>
      </div>

      <div
        className="monitor-bar monitor-bar--secondary dup-progress-bar"
        role="meter"
        aria-label="感知哈希补算进度"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={view.percent ?? undefined}
        aria-valuetext={view.percent == null ? '暂无读数' : view.percentLabel}
      >
        <i style={{ width: `${view.percent ?? 0}%` }} />
      </div>

      <div className="dup-progress-meta">
        <span>{view.caption}</span>
        {hasData && (
          <span>本次参与聚类 {scannedAssets.toLocaleString(LOCALE_ZH)} 项</span>
        )}
      </div>

      {truncated && (
        <div className="manage-notice manage-notice--warning dup-cross-notice" role="status">
          <span className="dup-cross-text">
            <AlertTriangle aria-hidden="true" />
            候选资产超过单次聚类上限（{SIMILAR_DUPLICATES_SCAN_CAP.toLocaleString(LOCALE_ZH)} 项）已截断，建议按库类型或媒体类型收窄筛选后再审阅
          </span>
        </div>
      )}
    </section>
  )
}
