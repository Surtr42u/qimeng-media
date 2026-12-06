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
export type RowSel = { kind: FacetOptionKind; value: string; sourceName?: string } | null

export interface FourDimOption {
  label: string
  value: string
  count?: number
  kind?: FacetOptionKind
  sourceName?: string
  disambiguated?: boolean
}

/**
 * 将服务端 FacetBucket 列表转换为胶囊选项（Phase 5 D-12）：
 * 仅当同一角色名（key/name）在当前角色 facet 列表中跨 >= 2 个不同非空 sourceName 时，
 * 胶囊显示 `角色 (出处)` 并标记 disambiguated=true；其余保持原样 `角色`。
 */
export function formatFacetOptions(buckets: readonly FacetBucket[]): FourDimOption[] {
  const sourcesByChar = new Map<string, Set<string>>()
  for (const bucket of buckets) {
    if (bucket.kind === 'work' || bucket.kind === 'source' || bucket.kind === 'author') continue
    const src = bucket.sourceName?.trim() ?? ''
    if (!src) continue
    const charKey = bucket.key || bucket.name
    let set = sourcesByChar.get(charKey)
    if (!set) {
      set = new Set<string>()
      sourcesByChar.set(charKey, set)
    }
    set.add(src)
  }
  return buckets.map((bucket): FourDimOption => {
    const isChar = bucket.kind !== 'work' && bucket.kind !== 'source' && bucket.kind !== 'author'
    const src = isChar ? (bucket.sourceName?.trim() ?? '') : ''
    const charKey = bucket.key || bucket.name
    const disambiguated = isChar && src !== '' && (sourcesByChar.get(charKey)?.size ?? 0) >= 2
    return {
      label: disambiguated ? `${bucket.name} (${src})` : bucket.name,
      value: bucket.key,
      count: bucket.fileCount,
      kind: bucket.kind,
      ...(src !== '' ? { sourceName: src } : {}),
      ...(disambiguated ? { disambiguated: true } : {}),
    }
  })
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
  const author = fourDimAuthorParams(s.authorSel)
  const character = fourDimCharacterParams(s.characterSel)
  const linkedSource =
    author.source === undefined &&
    author.authorId === undefined &&
    s.characterSel?.kind === 'character' &&
    s.characterSel.sourceName
      ? { source: s.characterSel.sourceName }
      : {}
  return {
    ...fourDimPartitionParams(s.partition),
    ...author,
    ...linkedSource,
    ...character,
    ...(s.mediaType ? { mediaType: s.mediaType } : {}),
  }
}

export function applyFourDimPick(
  prev: FourDimFilterState,
  dim: DimKey,
  opt: { value: string; kind?: FacetOptionKind; sourceName?: string; disambiguated?: boolean },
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
    case 'author': {
      const nextAuthor: RowSel =
        opt.value === '' ? null : { kind: opt.kind ?? 'source', value: opt.value }
      const nextCharacter =
        prev.characterSel?.sourceName &&
        nextAuthor !== null &&
        (nextAuthor.kind !== 'source' || nextAuthor.value !== prev.characterSel.sourceName)
          ? { kind: prev.characterSel.kind, value: prev.characterSel.value }
          : prev.characterSel
      return {
        ...prev,
        authorSel: nextAuthor,
        characterSel: nextCharacter,
      }
    }
    case 'character': {
      if (opt.value === '') return { ...prev, characterSel: null }
      const kind = opt.kind ?? 'character'
      const sourceName =
        kind === 'character' && opt.disambiguated && opt.sourceName ? opt.sourceName : undefined
      return {
        ...prev,
        characterSel: sourceName
          ? { kind, value: opt.value, sourceName }
          : { kind, value: opt.value },
      }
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
  opt: { value: string; kind?: FacetOptionKind; sourceName?: string; disambiguated?: boolean },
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
    case 'character': {
      if (opt.value === '') return state.characterSel === null
      if (
        state.characterSel === null ||
        state.characterSel.value !== opt.value ||
        state.characterSel.kind !== (opt.kind ?? 'character')
      ) {
        return false
      }
      if (state.characterSel.sourceName !== undefined) {
        return state.characterSel.sourceName === opt.sourceName
      }
      return !opt.disambiguated
    }
  }
}

const FOUR_DIM_QUERY_KEYS = [
  'partition',
  'source',
  'authorId',
  'character',
  'characterSource',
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
  const characterSource = params.get('characterSource')?.trim() || ''
  const characterSel: RowSel = work
    ? { kind: 'work', value: work }
    : character
      ? characterSource
        ? { kind: 'character', value: character, sourceName: characterSource }
        : { kind: 'character', value: character }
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
    if (next.characterSel.kind === 'character' && next.characterSel.sourceName) {
      out.set('characterSource', next.characterSel.sourceName)
    }
  }
  if (next.mediaType) out.set('mediaType', next.mediaType)
  return out
}
