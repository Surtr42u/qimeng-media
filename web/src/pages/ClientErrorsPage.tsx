import { useRef, type KeyboardEvent } from 'react'
import { Link, useSearchParams } from 'react-router'
import { Activity, AlertTriangle } from 'lucide-react'
import { DiagnosticBundlesPanel } from '@/components/maintenance/DiagnosticBundlesPanel'
import { Pill } from '@/components/ui/pill'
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

const CLIENT_ERROR_TABS = [
  { key: CLIENT_ERRORS_TAB_LOGS, label: '异常日志', Icon: AlertTriangle },
  { key: CLIENT_ERRORS_TAB_BUNDLES, label: '自动诊断包', Icon: Activity },
] as const

/** 客户端异常与自动诊断包查阅页（默认展示异常日志以兼容既有入口与 E2E）。 */
export default function ClientErrorsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab: ClientErrorsTab = parseClientErrorsTab(searchParams.get('tab'))
  const tabButtons = useRef<Array<HTMLButtonElement | null>>([])
  const logs = useClientLogs()

  const handleTabChange = (nextTab: ClientErrorsTab): void => {
    if (nextTab === activeTab) return
    setSearchParams((prev) => writeClientErrorsTabParam(prev, nextTab), { replace: true })
  }

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number): void => {
    const nextIndex =
      event.key === 'Home'
        ? 0
        : event.key === 'End'
          ? CLIENT_ERROR_TABS.length - 1
          : event.key === 'ArrowRight'
            ? (index + 1) % CLIENT_ERROR_TABS.length
            : event.key === 'ArrowLeft'
              ? (index - 1 + CLIENT_ERROR_TABS.length) % CLIENT_ERROR_TABS.length
              : null
    if (nextIndex === null) return
    event.preventDefault()
    handleTabChange(CLIENT_ERROR_TABS[nextIndex].key)
    tabButtons.current[nextIndex]?.focus()
  }

  return (
    <div className="page" id="page-client-errors">
      <div className="page-head">
        <div>
          <h2>客户端异常</h2>
          <p>
            {activeTab === CLIENT_ERRORS_TAB_BUNDLES
              ? '自动上报的脱敏卡顿/异常诊断包 · 独立磁盘轮转留存 · 支持时间线展开与 JSON 下载'
              : '用户端崩溃 / 错误日志 · 保留最新 200 条 · 新在上'}
          </p>
        </div>
        <Link className="pill" to={MAINTENANCE_PATH}>返回服务与维护</Link>
      </div>

      <div className="dup-tabs diag-tabs" role="tablist" aria-label="客户端异常视图">
        {CLIENT_ERROR_TABS.map(({ key, label, Icon }, index) => (
          <button
            key={key}
            ref={(el) => { tabButtons.current[index] = el }}
            id={`diag-tab-${key}`}
            type="button"
            role="tab"
            className={activeTab === key ? 'active' : ''}
            aria-selected={activeTab === key}
            aria-controls={`diag-panel-${key}`}
            tabIndex={activeTab === key ? 0 : -1}
            onClick={() => handleTabChange(key)}
            onKeyDown={(event) => handleTabKeyDown(event, index)}
          >
            <Icon aria-hidden="true" />
            {label}
          </button>
        ))}
      </div>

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
              <p>全部 {logs.data.length} 条</p>
              <div className="monitor-log-scroll">
                <table className="log-table">
                  <thead>
                    <tr><th>时间</th><th>级别</th><th>消息</th><th>页面</th></tr>
                  </thead>
                  <tbody>
                    {logs.data.map((entry, index) => (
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
            </section>
          )}
        </div>
      ) : (
        <DiagnosticBundlesPanel enabled={activeTab === CLIENT_ERRORS_TAB_BUNDLES} />
      )}
    </div>
  )
}
