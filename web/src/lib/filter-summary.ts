/**
 * 相册/搜索紧凑筛选条的已选摘要芯片纯函数（零 React/DOM 依赖）。
 * 将激活的四维条件、分区条件及 PanelFilters 条件统一转换为可单项取消的芯片描述。
 */

import type { Tag } from '@/api/generated'
import type { FourDimFilterState } from './four-dim-filters'
import type { PanelFilterState } from './panel-filters'

export type FilterSummaryChip =
  | { key: string; label: string; kind: 'partition' }
  | { key: string; label: string; kind: 'author' }
  | { key: string; label: string; kind: 'character' }
  | { key: string; label: string; kind: 'mediaType' }
  | { key: string; label: string; kind: 'sort' }
  | { key: string; label: string; kind: 'order' }
  | { key: string; label: string; kind: 'plays' }
  | { key: string; label: string; kind: 'size' }
  | { key: string; label: string; kind: 'time' }
  | { key: string; label: string; kind: 'tag'; tagId: string }

const PARTITION_LABELS = {
  all: '全部',
  regular: '常规',
  cos: 'COS',
} as const

const MEDIA_TYPE_LABELS = {
  image: '图片',
  animated_image: '动图',
  video: '视频',
} as const

/** 统计 PanelFilters 中已激活项数量（标签按条计数，标签模式单独切换不计）。 */
export function countActivePanelFilters(panel: PanelFilterState): number {
  let count = 0
  if (panel.sort !== '默认') count += 1
  if (panel.order !== '降序') count += 1
  if (panel.plays !== '全部') count += 1
  if (panel.size !== '全部') count += 1
  if (panel.time !== '全部') count += 1
  count += panel.tags.length
  return count
}

/** 生成 PanelFilters 已选摘要芯片。 */
export function buildPanelSummaryChips(
  panel: PanelFilterState,
  tagPool: readonly Tag[],
): FilterSummaryChip[] {
  const chips: FilterSummaryChip[] = []
  if (panel.sort !== '默认') {
    chips.push({ key: 'sort', label: `排序: ${panel.sort}`, kind: 'sort' })
  }
  if (panel.order !== '降序') {
    chips.push({ key: 'order', label: `顺位: ${panel.order}`, kind: 'order' })
  }
  if (panel.plays !== '全部') {
    chips.push({ key: 'plays', label: `播放: ${panel.plays}`, kind: 'plays' })
  }
  if (panel.size !== '全部') {
    chips.push({ key: 'size', label: `大小: ${panel.size}`, kind: 'size' })
  }
  if (panel.time !== '全部') {
    const label =
      panel.time === '按年份区间'
        ? `${panel.yearFrom}-${panel.yearTo} 年`
        : panel.time
    chips.push({ key: 'time', label: `时间: ${label}`, kind: 'time' })
  }
  const tagNameById = new Map<string, string>()
  for (const tag of tagPool) {
    if (tag.id && tag.name) tagNameById.set(tag.id, tag.name)
  }
  for (const tagId of panel.tags) {
    const name = tagNameById.get(tagId)
    chips.push({
      key: `tag:${tagId}`,
      label: name ? `#${name}` : '已选标签',
      kind: 'tag',
      tagId,
    })
  }
  return chips
}

/** 生成相册四维筛选摘要芯片。 */
export function buildFourDimSummaryChips(filters: FourDimFilterState): FilterSummaryChip[] {
  const chips: FilterSummaryChip[] = []
  if (filters.partition !== 'all') {
    chips.push({
      key: 'partition',
      label: `分区: ${PARTITION_LABELS[filters.partition]}`,
      kind: 'partition',
    })
  }
  if (filters.authorSel) {
    chips.push({
      key: 'author',
      label: filters.authorSel.kind === 'source'
        ? `出处: ${filters.authorSel.value}`
        : '已选作者',
      kind: 'author',
    })
  }
  if (filters.characterSel) {
    chips.push({
      key: 'character',
      label: filters.characterSel.kind === 'work'
        ? `作品: ${filters.characterSel.value}`
        : `角色: ${filters.characterSel.value}`,
      kind: 'character',
    })
  }
  if (filters.mediaType) {
    chips.push({
      key: 'mediaType',
      label: `类型: ${MEDIA_TYPE_LABELS[filters.mediaType]}`,
      kind: 'mediaType',
    })
  }
  return chips
}
