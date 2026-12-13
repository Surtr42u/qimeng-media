import type { MediaType } from '@/hooks/use-assets'

/**
 * 作者集合页筛选状态与 URL 查询串双向同步纯函数（P6.5-1）。
 * 常规作者按 character (+ 可选 D-12 消歧 sourceName) 筛选，COS 作者按 work 筛选；
 * 参数名与 four-dim-filters.ts 对齐（character / characterSource / work / mediaType），
 * 读写时保留 authorId、section 等其他既有查询参数。
 */

export interface CollectionAttrSelection {
  value: string
  sourceName?: string
}

export interface CollectionFilterState {
  attrSel: CollectionAttrSelection | null
  mediaType: MediaType | null
}

const COLLECTION_FILTER_QUERY_KEYS = [
  'character',
  'characterSource',
  'work',
  'mediaType',
] as const

/** 从 URL 查询串解析作者集合页筛选态（按常规/COS 分流，非法/缺省安全回落空筛选） */
export function parseCollectionFilterParams(
  params: URLSearchParams,
  isCosAuthor: boolean,
): CollectionFilterState {
  let attrSel: CollectionAttrSelection | null = null
  if (isCosAuthor) {
    const work = params.get('work')
    if (work) attrSel = { value: work }
  } else {
    const character = params.get('character')
    if (character) {
      const sourceName = params.get('characterSource')?.trim() || ''
      attrSel = sourceName ? { value: character, sourceName } : { value: character }
    }
  }

  const rawType = params.get('mediaType')
  const mediaType: MediaType | null =
    rawType === 'image' || rawType === 'animated_image' || rawType === 'video' ? rawType : null

  return { attrSel, mediaType }
}

/** 将作者集合页筛选态写回 URL 查询串（保留 authorId/section 等其他参数；空值省略） */
export function writeCollectionFilterParams(
  prev: URLSearchParams,
  next: CollectionFilterState,
  isCosAuthor: boolean,
): URLSearchParams {
  const out = new URLSearchParams(prev)
  for (const key of COLLECTION_FILTER_QUERY_KEYS) out.delete(key)

  if (next.attrSel) {
    if (isCosAuthor) {
      out.set('work', next.attrSel.value)
    } else {
      out.set('character', next.attrSel.value)
      if (next.attrSel.sourceName) out.set('characterSource', next.attrSel.sourceName)
    }
  }

  if (next.mediaType) out.set('mediaType', next.mediaType)
  return out
}
