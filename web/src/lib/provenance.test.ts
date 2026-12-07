import { describe, expect, it } from 'vitest'
import { provenanceNote } from './provenance'

describe('provenanceNote', () => {
  // 时间用本地时区构造（formatDateTime 按本地时区格式化，断言不依赖运行环境时区）
  const ts = new Date(2026, 9, 1, 12, 30).getTime()

  it('2026-12-06 简化口径：无论 origin 为何值，有有效时间时仅返回「M-D HH:mm」', () => {
    for (const origin of ['client', 'txt', 'import', 'local-sync', 'scanner', 'legacy', 'unknown-channel', null, undefined]) {
      expect(provenanceNote({ origin, createdAtMillis: ts })).toBe('10-1 12:30')
    }
  })

  it('仅 origin 无有效时间时返回 null（不展示客户端/备份导入/TXT 导入/本机同步/扫描器等来源词）', () => {
    for (const origin of ['client', 'txt', 'import', 'local-sync', 'scanner', 'legacy']) {
      expect(provenanceNote({ origin, createdAtMillis: null })).toBeNull()
      expect(provenanceNote({ origin })).toBeNull()
    }
  })

  it('完全不可考（null/缺省/空对象）返回 null——调用方不渲染任何标记', () => {
    expect(provenanceNote(null)).toBeNull()
    expect(provenanceNote(undefined)).toBeNull()
    expect(provenanceNote({})).toBeNull()
    expect(provenanceNote({ origin: null, createdAtMillis: null })).toBeNull()
  })

  it('createdAtMillis <= 0 或 NaN 与缺省同待遇（epoch/负值哨兵，DOMAIN_RULES §10 口径）', () => {
    expect(provenanceNote({ origin: 'client', createdAtMillis: 0 })).toBeNull()
    expect(provenanceNote({ origin: 'import', createdAtMillis: -5 })).toBeNull()
    expect(provenanceNote({ origin: 'scanner', createdAtMillis: Number.NaN })).toBeNull()
  })
})
