/**
 * 推荐模式 v2 纯元数据与回落口径（T-06 / ADR-0060）：
 * 彻底取代旧版 9 维滑块预设表，供设置页卡片与 use-prefs hooks 及 Node 单测共用。
 */

import type { RecommendMode, RecommendPrefs } from '@/api/generated'

/** 默认推荐模式（智能推荐） */
export const DEFAULT_RECOMMEND_MODE: RecommendMode = 'smart'

export interface RecommendModeOption {
  mode: RecommendMode
  title: string
  badge?: string
  description: string
}

/** 3 个语义推荐模式卡片定义（按 UI 展示顺序） */
export const RECOMMEND_MODES: readonly RecommendModeOption[] = [
  {
    mode: 'smart',
    title: '智能推荐',
    badge: '默认',
    description: '近期与长期兴趣动态均衡，经典回温与适度未看探索并重，自动防连刷',
  },
  {
    mode: 'focused',
    title: '精准对味',
    description: '强化近期高回看与长停留对应的标签子集、角色、作者与作品亲和度',
  },
  {
    mode: 'explore',
    title: '探索发现',
    description: '降低已常看权重，优先发掘未看冷门、久别重逢与最新入库内容',
  },
]

/** 读取响应中的推荐模式；缺省或旧格式未知值统一安全回落至 'smart' */
export function resolveRecommendMode(prefs?: RecommendPrefs | null): RecommendMode {
  const mode = prefs?.mode
  if (mode === 'smart' || mode === 'focused' || mode === 'explore') {
    return mode
  }
  return DEFAULT_RECOMMEND_MODE
}
