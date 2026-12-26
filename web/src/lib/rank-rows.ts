/** 统计榜行只格式化服务端已排序的窗口结果，数据页和榜单页共用。 */
import type { TagScope, TopAuthorItem, TopTagItem } from '@/api/generated'
import type { TagScopeFilter } from './stats-dashboard'
import { tagScopeLabel } from './tag-tree'

export type RankRowData = {
  id?: string
  name: string
  count: string
  scope?: TagScope
  badge?: string
}

export function authorRankRows(authors: TopAuthorItem[]): RankRowData[] {
  return authors.map((author) => ({
    id: author.authorId,
    name: author.displayName,
    count: `${author.views} 次`,
  }))
}

export function tagRankRows(tags: TopTagItem[]): RankRowData[] {
  return tags.map((tag) => ({
    id: tag.tagId,
    name: tag.tag,
    scope: tag.scope,
    badge: tagScopeLabel(tag.scope),
    count: `${tag.views} 次`,
  }))
}

/** 标签榜双域快筛：全部保留原序（含兼容缺少 scope 的旧数据），视频/图集按 scope 精确筛选。 */
export function filterTopTagsByScope(tags: readonly TopTagItem[], scope: TagScopeFilter): TopTagItem[] {
  if (scope === 'all') return [...tags]
  return tags.filter((tag) => tag.scope === scope)
}
