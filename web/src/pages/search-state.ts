import type { MediaType } from '@/hooks/use-assets'

/**
 * 搜索页特有筛选状态（分区/类型 tab 两个页面维；纯 TS 无组件）。
 * 面板共用档位（排序/顺位/播放次数/文件大小/时间范围/标签模式/标签）已于
 * 2026-09-17 面板内容两页对齐时抽到 lib/panel-filters.ts + hooks/use-panel-filters.ts，
 * 本文件持有搜索页特有状态与 URL 查询串双向读写（D-21 #1 纳入叠加组保态）。
 */

/** 分区三档选项（文案=原型）。顺序=相册页 all/regular/cos 同款（用户 2026-09-04 拍板） */
export const PARTITION_OPTIONS = ['全部', '常规', 'COS'] as const
export type SearchPartitionOption = (typeof PARTITION_OPTIONS)[number]

/** 类型四档选项（文案=原型） */
export const SEARCH_TYPE_OPTIONS = ['综合', '视频', '动图', '图片'] as const
export type SearchTypeOption = (typeof SEARCH_TYPE_OPTIONS)[number]

/** 搜索页特有维状态（面板七行走 usePanelFilters，不在此重复） */
export interface SearchPageState {
  partition: SearchPartitionOption
  type: SearchTypeOption
}

/** 类型 tab 文案 → 协议 MediaType（「综合」不传；MediaType 枚举 image/animated_image/video，无 audio） */
export const TYPE_TO_MEDIA: Record<SearchTypeOption, MediaType | undefined> = {
  综合: undefined,
  视频: 'video',
  动图: 'animated_image',
  图片: 'image',
}

const DEFAULT_PARTITION: SearchPartitionOption = '全部'
const DEFAULT_TYPE: SearchTypeOption = '综合'

const PARTITION_PARAM_TO_UI: Record<string, SearchPartitionOption> = {
  all: '全部',
  regular: '常规',
  cos: 'COS',
}

const PARTITION_UI_TO_PARAM: Record<SearchPartitionOption, string | undefined> = {
  全部: undefined,
  常规: 'regular',
  COS: 'cos',
}

const TYPE_PARAM_TO_UI: Record<string, SearchTypeOption> = {
  all: '综合',
  video: '视频',
  animated_image: '动图',
  image: '图片',
}

/** 搜索页特有维初值与新搜索重置共用同一份（照原型 resetSearchState：新查询不继承旧筛选）。
 *  分区默认「全部」（2026-09-04 用户拍板：搜索默认常规∪COS——库内容大头是 COS，
 *  默认排除会让多数搜索词 0 结果；要隔离的用户手动切「常规」，DOMAIN_RULES §6 口径同步）。 */
export function newSearchPageState(): SearchPageState {
  return { partition: DEFAULT_PARTITION, type: DEFAULT_TYPE }
}

/** 从 URL 查询串解析搜索页分区/类型（默认「全部」「综合」，合法规范键回显，非法值安全回落默认） */
export function parseSearchPageParams(params: URLSearchParams): SearchPageState {
  const rawPartition = params.get('partition')
  const rawType = params.get('type')
  const partition =
    rawPartition && Object.hasOwn(PARTITION_PARAM_TO_UI, rawPartition)
      ? PARTITION_PARAM_TO_UI[rawPartition]
      : DEFAULT_PARTITION
  const type =
    rawType && Object.hasOwn(TYPE_PARAM_TO_UI, rawType)
      ? TYPE_PARAM_TO_UI[rawType]
      : DEFAULT_TYPE
  return { partition, type }
}

/** 将搜索页分区/类型写回 URL 查询串（保留 q 等其他参数；默认档省略参数保持 URL 干净） */
export function writeSearchPageParams(
  prev: URLSearchParams,
  next: SearchPageState,
): URLSearchParams {
  const out = new URLSearchParams(prev)
  const partitionParam = PARTITION_UI_TO_PARAM[next.partition]
  if (partitionParam) out.set('partition', partitionParam)
  else out.delete('partition')

  const typeParam = TYPE_TO_MEDIA[next.type]
  if (typeParam) out.set('type', typeParam)
  else out.delete('type')
  return out
}
