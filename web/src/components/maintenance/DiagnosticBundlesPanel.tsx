/**
 * 自动诊断包列表与时间线查阅面板（BL-DIAG-1）：
 * 仅展示服务端已脱敏并轮转留存的诊断包摘要、内存水位与滚动 events 时间线，
 * 支持一键纯前端 Blob 下载 JSON（组件不直调 API，全部收口 hooks/use-client-logs.ts）。
 */
import { useEffect, useState } from 'react'
import { Activity, Download } from 'lucide-react'
import { toast } from 'sonner'
import type { DiagnosticBundleDetail, DiagnosticBundleSummary } from '@/api/generated'
import { ManageQueryError } from '@/components/manage/ManagePageHeader'
import { EmptyState } from '@/components/ui/empty-state'
import { LoadingHint } from '@/components/ui/loading-hint'
import { Pill } from '@/components/ui/pill'
import { useDiagnosticBundleDetail, useDiagnosticBundles } from '@/hooks/use-client-logs'
import { batchFailureReason } from '@/lib/batch'
import {
  DIAGNOSTIC_TRIGGER_LABELS,
  DIAGNOSTIC_TRIGGER_OPTIONS,
  formatDiagnosticBundleFileName,
  formatDiagnosticMemorySummary,
  formatEventTime,
  type DiagnosticTriggerFilter,
} from '@/lib/diagnostic-bundles'
import { formatBytes, formatDateTime } from '@/lib/format'

function triggerJsonDownload(detail: DiagnosticBundleDetail): void {
  const blob = new Blob([JSON.stringify(detail, null, 2)], { type: 'application/json;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = formatDiagnosticBundleFileName(detail)
  document.body.appendChild(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(url)
}

function BundleDetailSection({
  detail,
  isLoading,
  isError,
  isFetching,
  onRetry,
}: {
  detail: DiagnosticBundleDetail | undefined
  isLoading: boolean
  isError: boolean
  isFetching: boolean
  onRetry: () => void
}) {
  if (isLoading && !detail) return <LoadingHint>正在读取诊断包时间线…</LoadingHint>
  if (isError && !detail) {
    return (
      <ManageQueryError retry={onRetry} busy={isFetching}>
        诊断包详情读取失败
      </ManageQueryError>
    )
  }
  if (!detail) return null
  const memoryParts = formatDiagnosticMemorySummary(detail.memorySummary)

  return (
    <div className="diag-bundle-detail">
      {memoryParts.length > 0 && (
        <div className="diag-memory-row" aria-label="内存摘要">
          {memoryParts.map((part) => (
            <span className="dup-meta-chip" key={part}>{part}</span>
          ))}
        </div>
      )}
      {detail.events.length === 0 ? (
        <p className="grid-empty">该诊断包未附带时间线事件</p>
      ) : (
        <div className="monitor-log-scroll diag-events-scroll">
          <table className="log-table diag-events-table">
            <thead>
              <tr>
                <th>时间</th>
                <th>类型</th>
                <th>事件</th>
                <th>耗时</th>
                <th>级别</th>
                <th>页面</th>
                <th>详情</th>
              </tr>
            </thead>
            <tbody>
              {detail.events.map((ev, idx) => (
                <tr key={`${ev.tsMs}-${ev.name}-${idx}`}>
                  <td>{formatEventTime(ev.tsMs)}</td>
                  <td>{ev.kind}</td>
                  <td>{ev.name}</td>
                  <td>{typeof ev.durationMs === 'number' ? `${ev.durationMs} ms` : '—'}</td>
                  <td>{ev.level ?? '—'}</td>
                  <td>{ev.page || '—'}</td>
                  <td>{ev.detail || '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

export function DiagnosticBundlesPanel({ enabled }: { enabled: boolean }) {
  const [triggerFilter, setTriggerFilter] = useState<DiagnosticTriggerFilter>('all')
  const [deviceDraft, setDeviceDraft] = useState('')
  const [deviceFilter, setDeviceFilter] = useState('')
  const [expandedId, setExpandedId] = useState<string | null>(null)
  const [downloadTargetId, setDownloadTargetId] = useState<string | null>(null)

  const listQuery = useDiagnosticBundles(
    {
      trigger: triggerFilter === 'all' ? undefined : triggerFilter,
      deviceModel: deviceFilter || undefined,
    },
    enabled,
  )
  const activeDetailId = downloadTargetId ?? expandedId
  const detailQuery = useDiagnosticBundleDetail(enabled ? activeDetailId : null)

  useEffect(() => {
    if (!downloadTargetId) return
    if (detailQuery.data?.bundleId === downloadTargetId) {
      triggerJsonDownload(detailQuery.data)
      toast.success('已开始下载脱敏诊断包 JSON')
      setDownloadTargetId(null)
    } else if (detailQuery.isError) {
      toast.error(`诊断包下载失败：${batchFailureReason(detailQuery.error)}`)
      setDownloadTargetId(null)
    }
  }, [downloadTargetId, detailQuery.data, detailQuery.isError, detailQuery.error])

  const handleToggleExpand = (bundleId: string): void => {
    setExpandedId((prev) => (prev === bundleId ? null : bundleId))
  }

  const handleDownload = (bundle: DiagnosticBundleSummary): void => {
    if (detailQuery.data?.bundleId === bundle.bundleId) {
      triggerJsonDownload(detailQuery.data)
      toast.success('已开始下载脱敏诊断包 JSON')
      return
    }
    setExpandedId(bundle.bundleId)
    setDownloadTargetId(bundle.bundleId)
  }

  const items = listQuery.data?.items ?? []
  const totalStored = listQuery.data?.totalStored ?? 0
  const totalBytes = listQuery.data?.totalBytes ?? 0
  const hasFilter = triggerFilter !== 'all' || deviceFilter !== ''

  return (
    <div className="dup-tab-panel" role="tabpanel" id="diag-panel-bundles" aria-labelledby="diag-tab-bundles">
      <div className="manage-summary">
        <span>{listQuery.data ? `已留存 ${totalStored} 份` : '留存总数待读取'}</span>
        <span>{listQuery.data ? `总占用 ${formatBytes(totalBytes)}` : '总占用待读取'}</span>
        <span>服务端已脱敏 · 独立磁盘轮转</span>
        <Pill onClick={() => { void listQuery.refetch() }} disabled={listQuery.isFetching}>
          {listQuery.isFetching ? '刷新中…' : '刷新诊断包'}
        </Pill>
      </div>

      <section className="chart-card dup-similar-filters" aria-label="自动诊断包筛选">
        <div className="dup-filter-row" role="group" aria-label="按触发原因筛选">
          <span className="dup-filter-label">触发原因</span>
          {DIAGNOSTIC_TRIGGER_OPTIONS.map((option) => (
            <Pill
              key={option.value}
              active={triggerFilter === option.value}
              onClick={() => setTriggerFilter(option.value)}
            >
              {option.label}
            </Pill>
          ))}
        </div>
        <div className="dup-filter-row dup-filter-row--options">
          <form
            className="diag-device-form"
            onSubmit={(event) => {
              event.preventDefault()
              setDeviceFilter(deviceDraft.trim())
            }}
          >
            <label className="dup-filter-label" htmlFor="diag-device-filter">设备型号</label>
            <input
              id="diag-device-filter"
              className="diag-device-input"
              type="search"
              placeholder="如 NX721J（支持子串）"
              value={deviceDraft}
              onChange={(event) => setDeviceDraft(event.target.value)}
            />
            <button className="pill" type="submit">筛选</button>
            {hasFilter && (
              <Pill
                onClick={() => {
                  setTriggerFilter('all')
                  setDeviceDraft('')
                  setDeviceFilter('')
                }}
              >
                重置
              </Pill>
            )}
          </form>
        </div>
      </section>

      {listQuery.isError && (
        <ManageQueryError retry={() => { void listQuery.refetch() }} busy={listQuery.isFetching}>
          自动诊断包列表读取失败{listQuery.data ? '，以下保留上次读取结果' : ''}
        </ManageQueryError>
      )}

      {listQuery.isLoading && !listQuery.data ? (
        <LoadingHint>正在读取自动诊断包列表…</LoadingHint>
      ) : listQuery.isError && !listQuery.data ? (
        <p className="grid-empty">请重试读取自动诊断包列表。</p>
      ) : items.length === 0 ? (
        <EmptyState
          title="暂无自动诊断包"
          description="客户端检测到微卡顿、主线程卡死、慢图解码、播放卡滞或异常时会自动打包上传并留存于服务端独立目录。"
          action={hasFilter ? (
            <Pill onClick={() => { setTriggerFilter('all'); setDeviceDraft(''); setDeviceFilter('') }}>
              显示全部原因
            </Pill>
          ) : undefined}
        />
      ) : (
        <div className="dup-group-list">
          {items.map((bundle) => {
            const expanded = expandedId === bundle.bundleId
            const isTargetDetail = detailQuery.data?.bundleId === bundle.bundleId
            return (
              <section className="chart-card dup-group-card" key={bundle.bundleId} aria-label={`诊断包 ${bundle.bundleId}`}>
                <header className="dup-group-head">
                  <div className="dup-group-title">
                    <span className="dup-kind-badge dup-kind-badge--cos">
                      {DIAGNOSTIC_TRIGGER_LABELS[bundle.trigger] ?? bundle.trigger}
                    </span>
                    <code className="dup-sha">{bundle.bundleId}</code>
                    <span>{formatDateTime(bundle.triggeredAtMs) || '—'}</span>
                    <span>{bundle.eventCount} 条事件</span>
                    <span>{formatBytes(bundle.sizeBytes)}</span>
                  </div>
                  <div className="dup-group-actions">
                    <button
                      className={`pill dup-inline-action${expanded ? ' active' : ''}`}
                      type="button"
                      onClick={() => handleToggleExpand(bundle.bundleId)}
                    >
                      <Activity aria-hidden="true" />
                      {expanded ? '关闭时间线' : '查看时间线'}
                    </button>
                    <button
                      className="pill dup-inline-action"
                      type="button"
                      disabled={downloadTargetId === bundle.bundleId}
                      onClick={() => handleDownload(bundle)}
                    >
                      <Download aria-hidden="true" />
                      {downloadTargetId === bundle.bundleId ? '准备中…' : '下载 JSON'}
                    </button>
                  </div>
                </header>

                <p className="diag-bundle-summary">{bundle.summary}</p>
                <div className="dup-item-stats">
                  <span>设备 {bundle.deviceModel || '未知'}</span>
                  {typeof bundle.osApi === 'number' && <span>API {bundle.osApi}</span>}
                  {bundle.networkType && <span>网络 {bundle.networkType}</span>}
                  {bundle.page && <span>页面 {bundle.page}</span>}
                  {bundle.appVersion && <span>版本 {bundle.appVersion}</span>}
                  {bundle.revision && <span>修订 {bundle.revision}</span>}
                </div>

                {expanded && (
                  <BundleDetailSection
                    detail={isTargetDetail ? detailQuery.data : undefined}
                    isLoading={detailQuery.isLoading && activeDetailId === bundle.bundleId}
                    isError={detailQuery.isError && activeDetailId === bundle.bundleId}
                    isFetching={detailQuery.isFetching && activeDetailId === bundle.bundleId}
                    onRetry={() => { void detailQuery.refetch() }}
                  />
                )}
              </section>
            )
          })}
        </div>
      )}
    </div>
  )
}
