/**
 * Ctrl+K 全局命令面板纯逻辑与静态命令目录（零新增依赖、零 API 调用）。
 * 支持大小写不敏感子串与有序子序列模糊过滤，以及缓存内标签/作者快速匹配。
 */

import type { Author, Tag } from '@/api/generated'
import {
  ALBUMS_PATH,
  DATA_PATH,
  HOME_PATH,
  MAINTENANCE_DUPLICATES_PATH,
  MAINTENANCE_FILES_PATH,
  MAINTENANCE_LOGS_PATH,
  MAINTENANCE_PATH,
  MAINTENANCE_TRASH_PATH,
  MAINTENANCE_UPLOAD_PATH,
  MINE_PATH,
  SEARCH_PATH,
  SETTINGS_PATH,
  authorCollectionPath,
  tagCollectionPath,
} from './route-keys'

export type CommandGroup = '搜索' | '页面' | '快捷动作' | '标签' | '作者'

export interface CommandItem {
  id: string
  group: CommandGroup
  title: string
  subtitle?: string
  keywords?: string
  /** 仅用于导航型命令的目标路径；动作型命令使用 actionKey */
  to?: string
  actionKey?: 'toggle-theme' | 'refresh'
}

/** 内置全部页面跳转与快捷动作目录（13 页 + 2 动作）。 */
export const STATIC_COMMANDS: readonly CommandItem[] = [
  { id: 'page-home', group: '页面', title: '首页 · 推荐', subtitle: '为你推荐与换一批', keywords: 'home recommend shouye tuijian', to: HOME_PATH },
  { id: 'page-cos', group: '页面', title: '首页 · COS', subtitle: 'COS 分区内容流', keywords: 'home cos cosplay', to: `${HOME_PATH}?tab=cos` },
  { id: 'page-hot', group: '页面', title: '首页 · 排行榜', subtitle: '日/月/周/年热门榜', keywords: 'home hot rank paihang bangdan', to: `${HOME_PATH}?tab=hot` },
  { id: 'page-albums', group: '页面', title: '相册', subtitle: '按日期与四维筛选浏览', keywords: 'albums xiangce gallery', to: ALBUMS_PATH },
  { id: 'page-mine', group: '页面', title: '我的', subtitle: '关注作者、收藏与历史', keywords: 'mine wode fav history follow', to: MINE_PATH },
  { id: 'page-data', group: '页面', title: '数据', subtitle: '统计看板与浏览回顾', keywords: 'data stats shuju review', to: DATA_PATH },
  { id: 'page-maintenance', group: '页面', title: '维护总览', subtitle: '资源监控与指纹补算进度', keywords: 'maintenance weihu monitor system', to: MAINTENANCE_PATH },
  { id: 'page-files', group: '页面', title: '文件管理', subtitle: '数据管理工作台入口', keywords: 'files library guanli wenjian', to: MAINTENANCE_FILES_PATH },
  { id: 'page-upload', group: '页面', title: '上传文件', subtitle: '直传文件并挂靠作者来源', keywords: 'upload shangchuan', to: MAINTENANCE_UPLOAD_PATH },
  { id: 'page-duplicates', group: '页面', title: '重复体检', subtitle: '指纹查重与相似图审阅', keywords: 'duplicates chachong dup similar', to: MAINTENANCE_DUPLICATES_PATH },
  { id: 'page-trash', group: '页面', title: '回收站', subtitle: '恢复或彻底清理已删文件', keywords: 'trash huishouzhan delete', to: MAINTENANCE_TRASH_PATH },
  { id: 'page-logs', group: '页面', title: '客户端异常', subtitle: '前端异常日志与诊断包', keywords: 'logs error client yichang', to: MAINTENANCE_LOGS_PATH },
  { id: 'page-settings', group: '页面', title: '设置', subtitle: '外观、推荐模式与扫描参数', keywords: 'settings shezhi config theme', to: SETTINGS_PATH },
  { id: 'act-theme', group: '快捷动作', title: '切换明暗主题', subtitle: '暗炭深色 / 净澈浅色', keywords: 'theme dark light zhuti moon sun', actionKey: 'toggle-theme' },
  { id: 'act-refresh', group: '快捷动作', title: '刷新当前视图', subtitle: '失效缓存并重排推荐流', keywords: 'refresh reload shuaxin', actionKey: 'refresh' },
]

/** 模糊匹配打分：不匹配返回 -1；分数越高越靠前（前缀 > 子串 > 有序子序列）。 */
export function fuzzyScore(query: string, text: string): number {
  const q = query.trim().toLowerCase()
  if (!q) return 0
  const target = text.toLowerCase()
  if (!target) return -1
  if (target === q) return 120
  const idx = target.indexOf(q)
  if (idx === 0) return 100 - Math.min(20, target.length - q.length)
  if (idx > 0) return 75 - Math.min(25, idx)

  // 有序子序列匹配
  let qi = 0
  let gaps = 0
  let lastPos = -1
  for (let ti = 0; ti < target.length && qi < q.length; ti += 1) {
    if (target[ti] === q[qi]) {
      if (lastPos >= 0) gaps += ti - lastPos - 1
      lastPos = ti
      qi += 1
    }
  }
  if (qi < q.length) return -1
  return Math.max(10, 45 - gaps)
}

/** 构造命令面板展示列表：静态命令 + 关键字搜索直达 + 缓存标签/作者匹配。 */
export function buildCommandItems(
  rawQuery: string,
  cachedTags: readonly Tag[],
  cachedAuthors: readonly Author[],
  maxMatchesPerEntity = 6,
): CommandItem[] {
  const q = rawQuery.trim()
  const scoredStatic: Array<{ item: CommandItem; score: number }> = []
  for (const item of STATIC_COMMANDS) {
    const score = q
      ? Math.max(
          fuzzyScore(q, item.title),
          item.subtitle ? fuzzyScore(q, item.subtitle) : -1,
          item.keywords ? fuzzyScore(q, item.keywords) : -1,
        )
      : 0
    if (score >= 0) scoredStatic.push({ item, score })
  }
  scoredStatic.sort((a, b) => b.score - a.score)

  const results: CommandItem[] = []
  if (q) {
    results.push({
      id: `search:${q}`,
      group: '搜索',
      title: `搜索「${q}」`,
      subtitle: '跳转到全局搜索结果页',
      to: `${SEARCH_PATH}?q=${encodeURIComponent(q)}`,
    })
  }
  for (const entry of scoredStatic) results.push(entry.item)

  if (!q) return results

  // 缓存标签去重匹配
  const seenTagIds = new Set<string>()
  const matchedTags: Array<{ item: CommandItem; score: number }> = []
  for (const tag of cachedTags) {
    if (!tag.id || !tag.name || seenTagIds.has(tag.id)) continue
    seenTagIds.add(tag.id)
    const score = fuzzyScore(q, tag.name)
    if (score >= 0) {
      matchedTags.push({
        score,
        item: {
          id: `tag:${tag.id}`,
          group: '标签',
          title: `#${tag.name}`,
          subtitle: tag.scope === 'image' ? '图集标签' : '视频标签',
          to: tagCollectionPath(tag.id, tag.name),
        },
      })
    }
  }
  matchedTags.sort((a, b) => b.score - a.score)
  for (const entry of matchedTags.slice(0, maxMatchesPerEntity)) results.push(entry.item)

  // 缓存作者去重匹配
  const seenAuthorIds = new Set<string>()
  const matchedAuthors: Array<{ item: CommandItem; score: number }> = []
  for (const author of cachedAuthors) {
    if (!author.id || seenAuthorIds.has(author.id)) continue
    seenAuthorIds.add(author.id)
    const name = author.displayName?.trim() ?? ''
    if (!name) continue
    const score = fuzzyScore(q, name)
    if (score >= 0) {
      matchedAuthors.push({
        score,
        item: {
          id: `author:${author.id}`,
          group: '作者',
          title: name,
          subtitle: author.type === 'cos' ? 'COS 作者' : '常规作者',
          to: authorCollectionPath(author.id, name),
        },
      })
    }
  }
  matchedAuthors.sort((a, b) => b.score - a.score)
  for (const entry of matchedAuthors.slice(0, maxMatchesPerEntity)) results.push(entry.item)

  return results
}
