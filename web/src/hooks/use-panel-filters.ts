/**
 * 「更多筛选」面板共用状态 hook（搜索页/相册页同构消费；铁律 7：数据获取走
 * hooks，组件只渲染）。2026-09-17 面板内容两页对齐后自 SearchPage 抽离——
 * 排序/顺位/播放次数/文件大小/时间范围/标签模式/标签 七行状态 + 标签池增选。
 * 各页特有维（搜索：分区/类型 tab；相册：分区/作者/角色/类型 facets）留在页面。
 */

import { useCallback, useMemo, useState } from 'react'
import { toast } from 'sonner'
import type { TagScope } from '@/api/generated'
import type { AssetListParams, AssetSort, MediaType } from '@/hooks/use-assets'
import { useCreateTag, useTags } from '@/hooks/use-tags'
import { batchFailureReason } from '@/lib/batch'
import {
  newPanelState,
  SORT_TO_ASSET_KEY,
  type PanelFilterState,
  type SortOption,
} from '@/lib/panel-filters'
import { dateRangeFor, PLAYS_TO_RANGE, SIZE_TO_RANGE } from '@/lib/search-mapping'
import { tagScopeForMediaType } from '@/lib/tag-tree'

/** 排序四档文案 → 协议 AssetSort。「默认」=fileDate（媒体文件时间）——拍板原话
 * 「默认=default 即时间排序那个」的时间语义指媒体时间；「文件名」=name 走服务端
 * 全链路自然排序（Phase 6.5 D-21 #2）。协议八排序键全保留，DOMAIN_RULES §3。 */
const SORT_TO_ASSET: Record<SortOption, AssetSort> = SORT_TO_ASSET_KEY

/** 新建标签前的名称清洗（照 app.js addTag：trim + 剔除危险字符；空名丢弃） */
function cleanTagName(raw: string): string {
  return raw.trim().replace(/[<>&"']/g, '')
}

/**
 * 面板状态机 + 双域层级标签池增选（回调全部 useCallback 稳定引用，供调用方安全列入依赖）。
 * mediaType 已确定时（video / image / animated_image）自动锁定对应标签池；
 * 未限定类型（「全部/综合」）时允许用户在「视频标签 / 图集标签」之间手动切换。
 */
export function usePanelFilters(
  mediaType?: MediaType | null,
  options: { enabled?: boolean } = {},
) {
  const { enabled = true } = options
  const [state, setState] = useState<PanelFilterState>(newPanelState)
  const [tagInputOpen, setTagInputOpen] = useState(false)
  const [manualScope, setManualScope] = useState<TagScope>('video')
  const [showHidden, setShowHidden] = useState(false)

  const lockedScope = tagScopeForMediaType(mediaType)
  const tagScope: TagScope = lockedScope ?? manualScope
  // 恒拉完整同域标签池（含隐标签），由 PanelTagTree 按 showHidden 过滤展示，
  // 确保「可见根 → 隐子 → 可见孙」3 级树关系不断链且切换开关零闪烁。
  const { data: tagPool = [] } = useTags({
    scope: tagScope,
    includeHidden: true,
    enabled: enabled || state.tags.length > 0,
  })
  const createTag = useCreateTag()

  const setFilter = useCallback(
    <K extends keyof PanelFilterState>(key: K, value: PanelFilterState[K]) =>
      setState((s) => ({ ...s, [key]: value })),
    [],
  )

  const setTagScope = useCallback(
    (next: TagScope) => {
      if (!lockedScope) setManualScope(next)
    },
    [lockedScope],
  )

  const toggleShowHidden = useCallback(() => setShowHidden((v) => !v), [])

  const toggleTag = useCallback(
    (tagId: string) =>
      setState((s) => ({
        ...s,
        tags: s.tags.includes(tagId) ? s.tags.filter((t) => t !== tagId) : [...s.tags, tagId],
      })),
    [],
  )

  // 池来自服务端（useTags），× 语义=「取消选中」——删除全局标签走详情页管理弹窗
  const removeTag = useCallback(
    (tagId: string) => setState((s) => ({ ...s, tags: s.tags.filter((t) => t !== tagId) })),
    [],
  )

  // 新标签：清洗 → 同作用域同名已存在直接选中；否则按当前 tagScope 创建并选中
  const addTag = useCallback(
    (raw: string) => {
      const v = cleanTagName(raw)
      if (!v) return
      const existing = tagPool.find((t) => t.name === v)
      const existingId = existing?.id
      if (existingId) {
        setState((s) => (s.tags.includes(existingId) ? s : { ...s, tags: [...s.tags, existingId] }))
        return
      }
      void createTag
        .mutateAsync({ name: v, scope: tagScope, hidden: false })
        .then((tag) => {
          const id = tag.id
          if (id) setState((s) => (s.tags.includes(id) ? s : { ...s, tags: [...s.tags, id] }))
        })
        .catch((err) => {
          toast.error(`标签「${v}」创建失败：${batchFailureReason(err)}`)
        })
    },
    [tagPool, tagScope, createTag],
  )

  const openTagInput = useCallback(() => setTagInputOpen(true), [])
  const closeTagInput = useCallback(() => setTagInputOpen(false), [])

  /** 重置回初值（搜索页新查询整体重置用；标签输入框一并收起） */
  const reset = useCallback(() => {
    setState(newPanelState())
    setTagInputOpen(false)
  }, [])

  return useMemo(
    () => ({
      state,
      tagPool,
      tagScope,
      scopeLocked: lockedScope !== undefined,
      showHidden,
      tagInputOpen,
      setFilter,
      setTagScope,
      toggleShowHidden,
      toggleTag,
      removeTag,
      addTag,
      openTagInput,
      closeTagInput,
      reset,
    }),
    [
      state,
      tagPool,
      tagScope,
      lockedScope,
      showHidden,
      tagInputOpen,
      setFilter,
      setTagScope,
      toggleShowHidden,
      toggleTag,
      removeTag,
      addTag,
      openTagInput,
      closeTagInput,
      reset,
    ],
  )
}

/** 面板状态 → GET /assets 参数（口径单源，搜索页/相册页共用；分区/类型等页面维由调用方自拼）。
 *  播放次数档映射 playRange 而非 viewRange——该行是播放次数语义（play 事件，
 *  DOMAIN_RULES §3 观看/播放两行口径分开）；年份区间仅在「按年份区间」档传参
 *  （初值年份段非筛选语义，恒传会错误收窄结果）；标签仅选中时随 tagIds/tagMode 生效。 */
export function panelAssetParams(s: PanelFilterState): AssetListParams {
  const p: AssetListParams = {
    sort: SORT_TO_ASSET[s.sort],
    order: s.order === '升序' ? 'asc' : 'desc',
  }
  const vr = PLAYS_TO_RANGE[s.plays]
  if (vr) p.playRange = vr
  const sr = SIZE_TO_RANGE[s.size]
  if (sr) p.sizeRange = sr
  const dr = dateRangeFor(s.time)
  if (dr) {
    if (dr.dateFrom) p.dateFrom = dr.dateFrom
    if (dr.dateTo) p.dateTo = dr.dateTo
  }
  if (s.time === '按年份区间') {
    p.yearFrom = Number(s.yearFrom)
    p.yearTo = Number(s.yearTo)
  }
  if (s.tags.length > 0) {
    p.tagIds = s.tags
    p.tagMode = s.tagMode === '精确' ? 'exact' : 'fuzzy'
  }
  return p
}
