/**
 * 自动诊断包纯函数与常量（GET /api/v1/diagnostics/bundles，BL-DIAG-1）。
 * 严守纯函数边界（零 DOM/IO），便于单测覆盖。
 */
import type {
  DiagnosticBundleList,
  DiagnosticBundleMemorySummary,
  DiagnosticBundleSummary,
  DiagnosticBundleTrigger,
} from '@/api/generated'
import { formatDateTime } from './format'

/** 默认单次拉取诊断包数量（OpenAPI 范围 1..100，默认 20） */
export const DIAGNOSTIC_BUNDLES_DEFAULT_LIMIT = 50

export const CLIENT_ERRORS_TAB_LOGS = 'logs'
export const CLIENT_ERRORS_TAB_BUNDLES = 'bundles'
export type ClientErrorsTab = typeof CLIENT_ERRORS_TAB_LOGS | typeof CLIENT_ERRORS_TAB_BUNDLES

export type DiagnosticTriggerFilter = 'all' | DiagnosticBundleTrigger

export const DIAGNOSTIC_TRIGGER_LABELS: Record<DiagnosticBundleTrigger, string> = {
  jank: '微卡顿 / 掉帧',
  watchdog: '主线程卡死',
  slow_image: '慢图解码',
  player_stall: '播放卡滞',
  player_error: '播放错误',
  network_error: '网络异常',
  crash: '崩溃',
  manual: '手动上报',
}

export const DIAGNOSTIC_TRIGGER_OPTIONS: ReadonlyArray<{
  value: DiagnosticTriggerFilter
  label: string
}> = [
  { value: 'all', label: '全部原因' },
  { value: 'jank', label: DIAGNOSTIC_TRIGGER_LABELS.jank },
  { value: 'watchdog', label: DIAGNOSTIC_TRIGGER_LABELS.watchdog },
  { value: 'slow_image', label: DIAGNOSTIC_TRIGGER_LABELS.slow_image },
  { value: 'player_stall', label: DIAGNOSTIC_TRIGGER_LABELS.player_stall },
  { value: 'player_error', label: DIAGNOSTIC_TRIGGER_LABELS.player_error },
  { value: 'network_error', label: DIAGNOSTIC_TRIGGER_LABELS.network_error },
  { value: 'crash', label: DIAGNOSTIC_TRIGGER_LABELS.crash },
  { value: 'manual', label: DIAGNOSTIC_TRIGGER_LABELS.manual },
]

/** 解析客户端异常页 URL ?tab 参数（缺省或未知值默认落回异常日志，兼容既有入口与 E2E） */
export function parseClientErrorsTab(raw: string | null): ClientErrorsTab {
  return raw === CLIENT_ERRORS_TAB_BUNDLES ? CLIENT_ERRORS_TAB_BUNDLES : CLIENT_ERRORS_TAB_LOGS
}

/** 更新 URL ?tab 参数而不丢失其余查询键 */
export function writeClientErrorsTabParam(
  prev: URLSearchParams,
  tab: ClientErrorsTab,
): URLSearchParams {
  const next = new URLSearchParams(prev)
  next.set('tab', tab)
  return next
}

function finiteNonNegative(value: unknown): number {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : 0
}

/** 防御性规范化 GET /api/v1/diagnostics/bundles 响应体 */
export function normalizeDiagnosticBundleList(raw: unknown): DiagnosticBundleList {
  const source = (typeof raw === 'object' && raw !== null ? raw : {}) as Record<string, unknown>
  return {
    items: Array.isArray(source.items) ? (source.items as DiagnosticBundleSummary[]) : [],
    totalStored: finiteNonNegative(source.totalStored),
    totalBytes: finiteNonNegative(source.totalBytes),
  }
}

/** 格式化内存摘要标签列表（仅输出服务端实际提供的字段） */
export function formatDiagnosticMemorySummary(
  summary?: DiagnosticBundleMemorySummary | null,
): string[] {
  if (!summary) return []
  const parts: string[] = []
  if (typeof summary.javaUsedMb === 'number' && Number.isFinite(summary.javaUsedMb)) {
    const maxPart =
      typeof summary.javaMaxMb === 'number' && Number.isFinite(summary.javaMaxMb)
        ? ` / ${summary.javaMaxMb} MB`
        : ' MB'
    parts.push(`Java 堆 ${summary.javaUsedMb}${maxPart}`)
  } else if (typeof summary.javaMaxMb === 'number' && Number.isFinite(summary.javaMaxMb)) {
    parts.push(`Java 堆上限 ${summary.javaMaxMb} MB`)
  }
  if (typeof summary.nativeAllocatedMb === 'number' && Number.isFinite(summary.nativeAllocatedMb)) {
    parts.push(`Native 已分配 ${summary.nativeAllocatedMb} MB`)
  }
  if (typeof summary.trimLevel === 'number' && Number.isFinite(summary.trimLevel)) {
    parts.push(`Trim 等级 ${summary.trimLevel}`)
  }
  return parts
}

/** 生成诊断包 JSON 下载文件名（剥离非安全字符防路径或头注入） */
export function formatDiagnosticBundleFileName(
  bundle: Pick<DiagnosticBundleSummary, 'bundleId' | 'trigger'>,
): string {
  const safeId = bundle.bundleId.replace(/[^A-Za-z0-9_-]/g, '_') || 'bundle'
  return `qimeng-diag-${bundle.trigger}-${safeId}.json`
}

/** 事件时间戳格式化（含毫秒后缀，便于还原短卡顿先后顺序） */
export function formatEventTime(tsMs: number): string {
  if (!Number.isFinite(tsMs) || tsMs <= 0) return '—'
  const base = formatDateTime(tsMs)
  if (!base) return '—'
  const ms = String(Math.floor(tsMs % 1000)).padStart(3, '0')
  return `${base}.${ms}`
}
