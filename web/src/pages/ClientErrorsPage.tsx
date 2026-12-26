import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'
import { Activity, AlertTriangle } from 'lucide-react'
import { DiagnosticBundlesPanel } from '@/components/maintenance/DiagnosticBundlesPanel'
import { ManagePageHeader } from '@/components/manage/ManagePageHeader'
import { Pill } from '@/components/ui/pill'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { useClientLogs } from '@/hooks/use-client-logs'
import {
  CLIENT_ERRORS_TAB_BUNDLES,
  CLIENT_ERRORS_TAB_LOGS,
  parseClientErrorsTab,
  writeClientErrorsTabParam,
  type ClientErrorsTab,
} from '@/lib/diagnostic-bundles'
import { formatDateTime } from '@/lib/format'
import { MAINTENANCE_PATH } from '@/lib/route-keys'

const LOG_LEVEL_LABELS: Record<string, string> = { error: '错误', warn: '警告', info: '信息' }

type LogLevelFilter = 'all' | 'error' | 'warn'

const LOG_LEVEL_OPTIONS = [
  { value: 'all', label: '全部' },
  { value: 'error', label: '错误' },
  { value: 'warn', label: '警告' },
] as const

const CLIENT_ERROR_TAB_OPTIONS = [
  {
    value: CLIENT_ERRORS_TAB_LOGS,
    label: '异常日志',
    ariaControls: 'diag-panel-logs',
    icon: <AlertTriangle aria-hidden="true" />,
  },
  {
    value: CLIENT_ERRORS_TAB_BUNDLES,
    label: '自动诊断包',
    ariaControls: 'diag-panel-bundles',
    icon: <Activity aria-hidden="true" />,
  },
] as const

/** 客户端异常与自动诊断包查阅页（默认展示异常日志以兼容既有入口与 E2E）。 */
export default function ClientErrorsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab: ClientErrorsTab = parseClientErrorsTab(searchParams.get('tab'))
  const [levelFilter, setLevelFilter] = useState<LogLevelFilter>('all')
  const logs = useClientLogs()

  const handleTabChange = (nextTab: ClientErrorsTab): void => {
    if (nextTab === activeTab) return
    setSearchParams((prev) => writeClientErrorsTabParam(prev, nextTab), { replace: true })
  }

  const filteredLogs = useMemo(() => {
    const items = logs.data ?? []
    if (levelFilter === 'all') return items
    return items.filter((entry) => entry.level === levelFilter)
  }, [logs.data, levelFilter])

  return (
    <div className="page manage-workspace" id="page-client-errors">
      <ManagePageHeader
        title="客户端异常"
        description={
          activeTab === CLIENT_ERRORS_TAB_BUNDLES
            ? '自动上报的脱敏卡顿/异常诊断包 · 独立磁盘轮转留存 · 支持时间线展开与 JSON 下载'
            : '用户端崩溃 / 错误日志 · 保留最新 200 条 · 新在上'
        }
        backTo={MAINTENANCE_PATH}
        backLabel="服务与维护"
      />

      <SegmentedControl
        role="tablist"
        ariaLabel="客户端异常视图"
        idPrefix="diag-tab"
        className="diag-seg-tabs"
        value={activeTab}
        onChange={handleTabChange}
        options={CLIENT_ERROR_TAB_OPTIONS}
      />

      {activeTab === CLIENT_ERRORS_TAB_LOGS ? (
        <div role="tabpanel" id="diag-panel-logs" aria-labelledby="diag-tab-logs">
          {logs.isError && (
            <div className="monitor-query-error" role="alert">
              <span>客户端异常记录读取失败{logs.data ? '，以下保留上次成功记录' : ''}</span>
              <Pill onClick={() => { void logs.refetch() }}>重试日志</Pill>
            </div>
          )}
          {!logs.data ? (
            <p className="grid-empty">{logs.isError ? '暂无可用的客户端异常记录' : '客户端异常记录加载中…'}</p>
          ) : logs.data.length === 0 ? (
            <p className="grid-empty">暂无客户端异常上报</p>
          ) : (
            <section className="chart-card" aria-label="全部客户端异常">
              <div className="log-filter-bar">
                <p>
                  {levelFilter === 'all'
                    ? `全部 ${logs.data.length} 条`
                    : `当前 ${filteredLogs.length} / 全部 ${logs.data.length} 条`}
                </p>
                <SegmentedControl
                  size="sm"
                  role="group"
                  ariaLabel="日志级别筛选"
                  value={levelFilter}
                  onChange={setLevelFilter}
                  options={LOG_LEVEL_OPTIONS}
                />
              </div>
              {filteredLogs.length === 0 ? (
                <p className="grid-empty">当前级别下暂无日志记录</p>
              ) : (
                <div className="monitor-log-scroll">
                  <table className="log-table">
                    <thead>
                      <tr><th>时间</th><th>级别</th><th>消息</th><th>页面</th></tr>
                    </thead>
                    <tbody>
                      {filteredLogs.map((entry, index) => (
                        <tr key={`${entry.ts}-${index}`}>
                          <td>{formatDateTime(entry.ts)}</td>
                          <td>{LOG_LEVEL_LABELS[entry.level] ?? entry.level}</td>
                          <td>{entry.message}</td>
                          <td>{entry.page || '—'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </section>
          )}
        </div>
      ) : (
        <DiagnosticBundlesPanel enabled={activeTab === CLIENT_ERRORS_TAB_BUNDLES} />
      )}
    </div>
  )
}
