/**
 * 重复资产合并结果回执卡：展示已合并副本数、移入回收站数、迁移字幕数及服务端 warnings。
 */
import { Link } from 'react-router'
import { AlertTriangle, CheckCircle2, Trash2 } from 'lucide-react'
import type { MergeDuplicatesResult } from '@/api/generated'
import { Pill } from '@/components/ui/pill'
import { formatMergeResultSummary } from '@/lib/duplicates'

export function DuplicateMergeReceipt({
  result,
  onDismiss,
}: {
  result: MergeDuplicatesResult
  onDismiss: () => void
}) {
  const summary = formatMergeResultSummary(result)

  return (
    <section className="chart-card dup-receipt" role="status" aria-live="polite">
      <div className="dup-receipt-head">
        <h3><CheckCircle2 aria-hidden="true" /> {summary.title}</h3>
        <div className="dup-receipt-actions">
          <Link className="manage-text-link" to="/app/maintenance/trash">
            <Trash2 aria-hidden="true" /> 前往回收站核对
          </Link>
          <Pill onClick={onDismiss}>收起</Pill>
        </div>
      </div>

      <div className="manage-summary dup-receipt-metrics">
        {summary.metrics.map((metric) => (
          <span key={metric}>{metric}</span>
        ))}
      </div>

      {result.migratedSubtitles.length > 0 && (
        <p className="dup-receipt-subtitles">
          已迁移字幕：{result.migratedSubtitles.join('、')}
        </p>
      )}

      {summary.warnings.length > 0 && (
        <div className="manage-notice manage-notice--warning dup-receipt-warnings" role="alert">
          <div>
            <strong><AlertTriangle aria-hidden="true" /> 合并提示与冲突警告（未覆盖冲突文件）</strong>
            <ul>
              {summary.warnings.map((warning, idx) => (
                <li key={`${warning}-${idx}`}>{warning}</li>
              ))}
            </ul>
          </div>
        </div>
      )}
    </section>
  )
}
