import { describe, expect, it } from 'vitest'
import {
  CLIENT_ERRORS_TAB_BUNDLES,
  CLIENT_ERRORS_TAB_LOGS,
  formatDiagnosticBundleFileName,
  formatDiagnosticMemorySummary,
  formatEventTime,
  normalizeDiagnosticBundleList,
  parseClientErrorsTab,
  writeClientErrorsTabParam,
} from './diagnostic-bundles'

describe('diagnostic-bundles 纯函数（BL-DIAG-1）', () => {
  it('标签页解析默认回落异常日志并保留其他查询参数', () => {
    expect(parseClientErrorsTab(null)).toBe(CLIENT_ERRORS_TAB_LOGS)
    expect(parseClientErrorsTab('unknown')).toBe(CLIENT_ERRORS_TAB_LOGS)
    expect(parseClientErrorsTab('logs')).toBe(CLIENT_ERRORS_TAB_LOGS)
    expect(parseClientErrorsTab('bundles')).toBe(CLIENT_ERRORS_TAB_BUNDLES)

    const prev = new URLSearchParams('from=service')
    const next = writeClientErrorsTabParam(prev, CLIENT_ERRORS_TAB_BUNDLES)
    expect(next.get('from')).toBe('service')
    expect(next.get('tab')).toBe('bundles')
  })

  it('响应体防御性规范化处理异常载荷', () => {
    expect(normalizeDiagnosticBundleList(null)).toEqual({ items: [], totalStored: 0, totalBytes: 0 })
    expect(normalizeDiagnosticBundleList([])).toEqual({ items: [], totalStored: 0, totalBytes: 0 })
    expect(normalizeDiagnosticBundleList({ items: 'bad', totalStored: -2, totalBytes: Number.NaN })).toEqual({
      items: [],
      totalStored: 0,
      totalBytes: 0,
    })
  })

  it('内存摘要、下载文件名与毫秒时间格式化', () => {
    expect(formatDiagnosticMemorySummary(undefined)).toEqual([])
    expect(
      formatDiagnosticMemorySummary({
        javaUsedMb: 128,
        javaMaxMb: 512,
        nativeAllocatedMb: 96,
        trimLevel: 10,
      }),
    ).toEqual(['Java 堆 128 / 512 MB', 'Native 已分配 96 MB', 'Trim 等级 10'])
    expect(formatDiagnosticMemorySummary({ javaMaxMb: 256 })).toEqual(['Java 堆上限 256 MB'])

    expect(formatDiagnosticBundleFileName({ bundleId: 'b_1-2/bad', trigger: 'player_stall' })).toBe(
      'qimeng-diag-player_stall-b_1-2_bad.json',
    )
    expect(formatEventTime(0)).toBe('—')
    expect(formatEventTime(1_700_000_000_042)).toMatch(/^\d{1,2}-\d{1,2} \d{2}:\d{2}\.042$/)
  })
})
