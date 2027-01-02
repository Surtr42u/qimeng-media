import { useCallback, useMemo, useState } from 'react'
import { facetToOptions, useAssetFacets } from './use-assets'
import {
  DEFAULT_PARTITION,
  fourDimAuthorParams,
  fourDimCharacterParams,
  type DimKey,
  type FourDimFilterState,
  type FourDimOption,
} from '@/lib/four-dim-filters'

/**
 * 四维筛选胶囊候选聚合（相册页 / 我的→收藏共用，D-20）。
 *
 * 四维各自排自身请求 GET /assets/facets；favorite=true 时把子集收窄同步传给四路
 * facets（与服务端 facets.sql favorite_subset 同口径）。
 */
export function useFourDimFacets(
  filters: FourDimFilterState,
  options: { favorite?: boolean; enabled?: boolean } = {},
) {
  const { favorite, enabled = true } = options
  const subset = useMemo(() => (favorite ? { favorite: true } : {}), [favorite])
  const authorParams = useMemo(() => fourDimAuthorParams(filters.authorSel), [filters.authorSel])
  const characterParams = useMemo(
    () => fourDimCharacterParams(filters.characterSel),
    [filters.characterSel],
  )
  const typeParam = useMemo(
    () => (filters.mediaType ? { mediaType: filters.mediaType } : {}),
    [filters.mediaType],
  )

  const partitionParam = useMemo(
    () => (filters.partition !== DEFAULT_PARTITION ? { partition: filters.partition } : {}),
    [filters.partition],
  )

  const facetPartition = useAssetFacets(
    { ...subset, ...authorParams, ...characterParams, ...typeParam },
    enabled,
  )
  const facetAuthor = useAssetFacets(
    { ...subset, ...partitionParam, ...characterParams, ...typeParam },
    enabled,
  )
  const facetCharacter = useAssetFacets(
    { ...subset, ...partitionParam, ...authorParams, ...typeParam },
    enabled,
  )
  const facetType = useAssetFacets(
    { ...subset, ...partitionParam, ...authorParams, ...characterParams },
    enabled,
  )

  const total = facetPartition.data?.partitions.find((b) => b.key === DEFAULT_PARTITION)?.fileCount

  const getDimValues = useCallback(
    (dim: DimKey): FourDimOption[] => {
      switch (dim) {
        case 'partition':
          return facetToOptions(facetPartition.data?.partitions ?? [])
        case 'author':
          return [
            { label: '全部', value: '', count: total },
            ...facetToOptions(facetAuthor.data?.authors ?? []),
          ]
        case 'character':
          return [
            { label: '全部', value: '', count: total },
            ...facetToOptions(facetCharacter.data?.characters ?? []),
          ]
        case 'type':
          return facetToOptions(facetType.data?.types ?? [])
      }
    },
    [facetPartition.data, facetAuthor.data, facetCharacter.data, facetType.data, total],
  )

  const getBadgeCount = useCallback(
    (dim: DimKey): number | undefined => {
      switch (dim) {
        case 'partition':
          return Math.max((facetPartition.data?.partitions.length ?? 0) - 1, 0)
        case 'author':
          return facetAuthor.data?.authors.length
        case 'character':
          return facetCharacter.data?.characters.length
        case 'type':
          return Math.max((facetType.data?.types.length ?? 0) - 1, 0)
      }
    },
    [facetPartition.data, facetAuthor.data, facetCharacter.data, facetType.data],
  )

  return { getDimValues, getBadgeCount }
}

/** 四维胶囊面板 UI 展开/切换状态（值行开合、当前维度、长列表展开；各页独立持有） */
export function useFourDimPanelUi() {
  const [dim, setDim] = useState<DimKey>('partition')
  const [filterOpen, setFilterOpen] = useState(false)
  const [expanded, setExpanded] = useState(false)

  const toggleDim = useCallback(
    (next: DimKey) => {
      if (next !== dim) {
        setDim(next)
        setExpanded(false)
        setFilterOpen(true)
        return
      }
      setFilterOpen((open) => !open)
    },
    [dim],
  )

  const toggleExpanded = useCallback(() => {
    setExpanded((v) => !v)
  }, [])

  const resetUi = useCallback(() => {
    setDim('partition')
    setFilterOpen(false)
    setExpanded(false)
  }, [])

  return { dim, filterOpen, expanded, toggleDim, toggleExpanded, resetUi }
}
