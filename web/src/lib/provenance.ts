/**
 * provenance.ts：关联记录溯源时间注记（2026-12-06 用户拍板简化口径，D-20）。
 *
 * 为什么在 lib 不在组件：UI 组件零业务规则（ADR-0008）——有效时间判断与
 * 格式化收敛在逻辑层，组件只渲染返回的注记字符串。
 *
 * 2026-12-06 用户拍板口径：保留后端 DB 与协议 origin 审计字段不动，但 Web
 * 详情页标签与作者下方不再展示任何来源词（客户端/备份导入/TXT 导入/本机同步/
 * 扫描器等），不再与后端 origin 展示词表耦合；仅在 createdAtMillis 有效（> 0）
 * 时返回格式化时间，否则返回 null（无时间时不渲染小字）。
 */
import { formatDateTime } from './format'

/** 关联条目溯源两字段的公共形状（详情响应 AssetDetailTag/AssetDetailAuthor 同型，保留 origin 类型兼容调用方透传） */
export interface ProvenanceInfo {
  origin?: string | null
  createdAtMillis?: number | null
}

/**
 * 溯源时间注记「10-1 12:30」（时间格式复用 formatDateTime 口径）。
 * 忽略 origin 来源词；仅 createdAtMillis > 0 且有效时返回时间，否则返回 null
 * （createdAtMillis <= 0 哨兵与缺省同待遇，DOMAIN_RULES §10）。
 */
export function provenanceNote(p?: ProvenanceInfo | null): string | null {
  if (!p) return null
  return formatDateTime(p.createdAtMillis) || null
}
