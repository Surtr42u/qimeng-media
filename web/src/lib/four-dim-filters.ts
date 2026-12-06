/**
 * 四维筛选胶囊纯规则（相册页 / 我的→收藏共用，ADR-0008 / D-20）。
 *
 * 规则与边界：
 * - 四维：partition（all/regular/cos）/ author（source|author 二选一）/
 *   character（character|work 二选一）/ mediaType（image/animated_image/video）。
 * - 切分区清空作者与角色（两行候选的 kind 命名空间随分区切换）；
 * - 列表参数三态开关：all -> includeCos:true，cos -> cosOnly:true，
 *   regular -> includeCos:false（显式传 false 极其关键：服务端对 favorite=true
 *   缺省会按全部含 COS 处理，显式 false 才能收窄到常规分区）；
 * - URL 查询串读写使用 OpenAPI 同名参数（partition/source/authorId/character/
 *   work/mediaType），避免冒号等特殊字符拼串歧义，与 tab/q 正交共存。
 */

import type { FacetBucket, MediaType, Partition } from '@/api/generated'

export type DimKey = 'partition' | 'author' | 'character' | 'type'
export type FacetOptionKind = NonNullable<FacetBucket['kind']>
export type RowSel = { kind: FacetOptionKind; value: string } | null

export interface FourDimOption {
  label: string
  value: string
  count?: number
  kind?: FacetOptionKind
}

export interface FourDimFilterState {
  partition: Partition
  authorSel: RowSel
  characterSel: RowSel
  mediaType: MediaType | null
}

export const DEFAULT_PARTITION: Partition = 'all'

export const DIM_LABELS: Record<DimKey, string> = {
  partition: '分区',
  author: '作者',
  character: '角色',
  type: '类型',
}

/** 值行超过该数量（含「全部」）默认收起两行（原型交互阈值） */
export const VALUE_COLLAPSE_THRESHOLD = 9

export function defaultFourDimState(): FourDimFilterState {
  return {
    partition: DEFAULT_PARTITION,
    authorSel: null,
    characterSel: null,
    mediaType: null,
  }
}

export function hasFourDimFilter(s: FourDimFilterState): boolean {
  return (
    s.partition !== DEFAULT_PARTITION ||
    s.authorSel !== null ||
    s.characterSel !== null ||
    s.mediaType !== null
  )
}

export function fourDimPartitionParams(
  partition: Partition,
): { includeCos?: boolean; cosOnly?: boolean } {
  if (partition === 'cos') return { cosOnly: true }
  if (partition === 'regular') return { includeCos: false }
  return { includeCos: true }
}

export function fourDimAuthorParams(
  authorSel: RowSel,
): { source?: string; authorId?: string } {
  if (authorSel === null) return {}
  return authorSel.kind === 'source'
    ? { source: authorSel.value }
    : { authorId: authorSel.value }
}

export function fourDimCharacterParams(
  characterSel: RowSel,
): { character?: string; work?: string } {
  if (characterSel === null) return {}
  return characterSel.kind === 'work'
    ? { work: characterSel.value }
    : { character: characterSel.value }
}

export function fourDimListParams(s: FourDimFilterState): {
  includeCos?: boolean
  cosOnly?: boolean
  source?: string
  authorId?: string
  character?: string
  work?: string
  mediaType?: MediaType
} {
  return {
    ...fourDimPartitionParams(s.partition),
    ...fourDimAuthorParams(s.authorSel),
    ...fourDimCharacterParams(s.characterSel),
    ...(s.mediaType ? { mediaType: s.mediaType } : {}),
  }
}

export function applyFourDimPick(
  prev: FourDimFilterState,
  dim: DimKey,
  opt: { value: string; kind?: FacetOptionKind },
): FourDimFilterState {
  switch (dim) {
    case 'partition': {
      const nextPartition: Partition =
        opt.value === 'regular' || opt.value === 'cos' ? opt.value : DEFAULT_PARTITION
      return {
        ...prev,
        partition: nextPartition,
        // 作者/角色候选随分区换命名空间（kind 集合变），切分区重置
        authorSel: null,
        characterSel: null,
      }
    }
    case 'author':
      return {
        ...prev,
        authorSel: opt.value === '' ? null : { kind: opt.kind ?? 'source', value: opt.value },
      }
    case 'character':
      return {
        ...prev,
        characterSel:
          opt.value === '' ? null : { kind: opt.kind ?? 'character', value: opt.value },
      }
    case 'type': {
      const nextType: MediaType | null =
        opt.value === 'image' || opt.value === 'animated_image' || opt.value === 'video'
          ? opt.value
          : null
      return { ...prev, mediaType: nextType }
    }
  }
}

export function isFourDimOptionActive(
  state: FourDimFilterState,
  dim: DimKey,
  opt: { value: string; kind?: FacetOptionKind },
): boolean {
  switch (dim) {
    case 'partition':
      return state.partition === opt.value
    case 'type':
      return (state.mediaType ?? 'all') === opt.value
    case 'author':
      return opt.value === ''
        ? state.authorSel === null
        : state.authorSel !== null &&
            state.authorSel.value === opt.value &&
            state.authorSel.kind === (opt.kind ?? 'source')
    case 'character':
      return opt.value === ''
        ? state.characterSel === null
        : state.characterSel !== null &&
            state.characterSel.value === opt.value &&
            state.characterSel.kind === (opt.kind ?? 'character')
  }
}

const FOUR_DIM_QUERY_KEYS = [
  'partition',
  'source',
  'authorId',
  'character',
  'work',
  'mediaType',
] as const

export function parseFourDimSearchParams(params: URLSearchParams): FourDimFilterState {
  const rawPartition = params.get('partition')
  const partition: Partition =
    rawPartition === 'regular' || rawPartition === 'cos' ? rawPartition : DEFAULT_PARTITION

  const authorId = params.get('authorId')
  const source = params.get('source')
  const authorSel: RowSel = authorId
    ? { kind: 'author', value: authorId }
    : source
      ? { kind: 'source', value: source }
      : null

  const work = params.get('work')
  const character = params.get('character')
  const characterSel: RowSel = work
    ? { kind: 'work', value: work }
    : character
      ? { kind: 'character', value: character }
      : null

  const rawType = params.get('mediaType')
  const mediaType: MediaType | null =
    rawType === 'image' || rawType === 'animated_image' || rawType === 'video'
      ? rawType
      : null

  return { partition, authorSel, characterSel, mediaType }
}

export function writeFourDimSearchParams(
  prev: URLSearchParams,
  next: FourDimFilterState,
): URLSearchParams {
  const out = new URLSearchParams(prev)
  for (const k of FOUR_DIM_QUERY_KEYS) out.delete(k)
  if (next.partition !== DEFAULT_PARTITION) out.set('partition', next.partition)
  if (next.authorSel) {
    out.set(next.authorSel.kind === 'author' ? 'authorId' : 'source', next.authorSel.value)
  }
  if (next.characterSel) {
    out.set(next.characterSel.kind === 'work' ? 'work' : 'character', next.characterSel.value)
  }
  if (next.mediaType) out.set('mediaType', next.mediaType)
  return out
}
