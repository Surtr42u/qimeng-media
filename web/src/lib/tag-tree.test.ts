import { describe, expect, it } from 'vitest'
import type { Tag } from '@/api/generated'
import {
  buildTagTree,
  collectAncestorIds,
  collectTagSubtreeIds,
  computeSubtreeHeight,
  computeTagDepth,
  countDirectChildren,
  getValidParentOptions,
  parseTagHasChildrenError,
  tagScopeForMediaType,
  tagScopeLabel,
  toggleTagSelection,
} from './tag-tree'

const SAMPLE_TAGS: Tag[] = [
  { id: 'v-heel', scope: 'video', name: '高跟鞋', parentId: null, hidden: false, fileCount: 10 },
  { id: 'v-boot', scope: 'video', name: '长靴', parentId: 'v-heel', hidden: false, fileCount: 6 },
  { id: 'v-otk', scope: 'video', name: '过膝靴', parentId: 'v-boot', hidden: false, fileCount: 3 },
  { id: 'v-sock', scope: 'video', name: '丝袜', parentId: null, hidden: false, fileCount: 12 },
  { id: 'v-hidden-parent', scope: 'video', name: '内部父级', parentId: null, hidden: true, fileCount: 2 },
  { id: 'v-visible-child', scope: 'video', name: '可见子级', parentId: 'v-hidden-parent', hidden: false, fileCount: 1 },
  { id: 'v-hidden-leaf', scope: 'video', name: '隐叶', parentId: 'v-sock', hidden: true, fileCount: 1 },
  { id: 'i-sock', scope: 'image', name: '丝袜', parentId: null, hidden: false, fileCount: 20 },
  { id: 'i-black', scope: 'image', name: '黑丝', parentId: 'i-sock', hidden: false, fileCount: 9 },
]

describe('tag-tree 双域层级标签纯函数', () => {
  it('tagScopeForMediaType 与 tagScopeLabel 准确映射 video/image 作用域', () => {
    expect(tagScopeForMediaType('video')).toBe('video')
    expect(tagScopeForMediaType('image')).toBe('image')
    expect(tagScopeForMediaType('animated_image')).toBe('image')
    expect(tagScopeForMediaType(undefined)).toBeUndefined()
    expect(tagScopeForMediaType(null)).toBeUndefined()
    expect(tagScopeForMediaType('all')).toBeUndefined()
    expect(tagScopeLabel('video')).toBe('视频')
    expect(tagScopeLabel('image')).toBe('图集')
    expect(tagScopeLabel(undefined)).toBe('')
  })

  it('buildTagTree 按作用域隔离、自然序排列并计算后代计数', () => {
    const videoTree = buildTagTree(SAMPLE_TAGS, { scope: 'video', includeHidden: false })
    expect(videoTree.map((n) => n.name)).toEqual(['高跟鞋', '可见子级', '丝袜'])

    const heel = videoTree.find((n) => n.id === 'v-heel')
    expect(heel?.depth).toBe(1)
    expect(heel?.descendantCount).toBe(2)
    expect(heel?.children[0]?.id).toBe('v-boot')
    expect(heel?.children[0]?.depth).toBe(2)
    expect(heel?.children[0]?.descendantCount).toBe(1)
    expect(heel?.children[0]?.children[0]?.id).toBe('v-otk')
    expect(heel?.children[0]?.children[0]?.depth).toBe(3)

    // 隐父下的可见子标签不丢失，同时保留其真实层级深度=2
    const liftedChild = videoTree.find((n) => n.id === 'v-visible-child')
    expect(liftedChild?.depth).toBe(2)

    // 隐叶默认被过滤
    const sock = videoTree.find((n) => n.id === 'v-sock')
    expect(sock?.children).toEqual([])
    expect(sock?.descendantCount).toBe(0)

    // includeHidden=true 时恢复完整树结构
    const fullVideoTree = buildTagTree(SAMPLE_TAGS, { scope: 'video', includeHidden: true })
    expect(fullVideoTree.find((n) => n.id === 'v-hidden-parent')?.children.map((c) => c.id)).toEqual(['v-visible-child'])
    expect(fullVideoTree.find((n) => n.id === 'v-sock')?.children.map((c) => c.id)).toEqual(['v-hidden-leaf'])

    // 图集池与视频池同名标签严格隔离
    const imageTree = buildTagTree(SAMPLE_TAGS, { scope: 'image', includeHidden: false })
    expect(imageTree.map((n) => n.id)).toEqual(['i-sock'])
    expect(imageTree[0]?.children.map((c) => c.id)).toEqual(['i-black'])
  })

  it('深度、子树高度与成环防御稳定可用', () => {
    expect(computeTagDepth(SAMPLE_TAGS, 'v-heel')).toBe(1)
    expect(computeTagDepth(SAMPLE_TAGS, 'v-boot')).toBe(2)
    expect(computeTagDepth(SAMPLE_TAGS, 'v-otk')).toBe(3)
    expect(computeSubtreeHeight(SAMPLE_TAGS, 'v-heel')).toBe(3)
    expect(computeSubtreeHeight(SAMPLE_TAGS, 'v-boot')).toBe(2)
    expect(computeSubtreeHeight(SAMPLE_TAGS, 'v-otk')).toBe(1)
    expect(countDirectChildren(SAMPLE_TAGS, 'v-sock')).toBe(1)
    expect(collectTagSubtreeIds(SAMPLE_TAGS, 'v-heel')).toEqual(new Set(['v-heel', 'v-boot', 'v-otk']))
    expect(collectAncestorIds(SAMPLE_TAGS, 'v-otk')).toEqual(['v-boot', 'v-heel'])

    const cyclic: Tag[] = [
      { id: 'c1', scope: 'video', name: '环1', parentId: 'c2' },
      { id: 'c2', scope: 'video', name: '环2', parentId: 'c1' },
    ]
    expect(computeTagDepth(cyclic, 'c1')).toBeGreaterThanOrEqual(1)
    expect(collectTagSubtreeIds(cyclic, 'c1')).toEqual(new Set(['c1', 'c2']))
    expect(collectAncestorIds(cyclic, 'c1')).toEqual(['c2'])
  })

  it('getValidParentOptions 严格遵守同域、禁自身/子孙及 ≤3 级深度', () => {
    // 新建标签：仅 depth < 3 的同域节点可选
    const createOpts = getValidParentOptions(SAMPLE_TAGS, 'video')
    const createIds = createOpts.map((o) => o.id)
    expect(createIds).toContain('v-heel')
    expect(createIds).toContain('v-boot')
    expect(createIds).not.toContain('v-otk') // depth=3，不可再挂子级
    expect(createIds).not.toContain('i-sock') // 跨作用域

    // 编辑含子级的 v-boot（高度 2）：仅 depth=1 且非自身/子孙的节点可选
    const editBootOpts = getValidParentOptions(SAMPLE_TAGS, 'video', 'v-boot')
    const editBootIds = editBootOpts.map((o) => o.id)
    expect(editBootIds).not.toContain('v-boot')
    expect(editBootIds).not.toContain('v-otk')
    expect(editBootIds).not.toContain('v-visible-child') // depth=2，挂入后子树达 4 级
    expect(editBootIds).toContain('v-sock')
    expect(editBootIds).toContain('v-heel')

    // 编辑高度 3 的根 v-heel：不能挂到任何其他节点下
    expect(getValidParentOptions(SAMPLE_TAGS, 'video', 'v-heel')).toEqual([])
  })

  it('toggleTagSelection 勾选子标签补齐祖先，取消父标签联动取消子孙', () => {
    const added = toggleTagSelection(SAMPLE_TAGS, [], 'v-otk')
    expect(new Set(added)).toEqual(new Set(['v-otk', 'v-boot', 'v-heel']))

    const removedParent = toggleTagSelection(SAMPLE_TAGS, [...added, 'v-sock'], 'v-heel')
    expect(removedParent).toEqual(['v-sock'])

    const removedMiddle = toggleTagSelection(SAMPLE_TAGS, added, 'v-boot')
    expect(removedMiddle).toEqual(['v-heel'])
  })

  it('parseTagHasChildrenError 解析 409 TAG_HAS_CHILDREN details 并拒绝无关错误', () => {
    expect(
      parseTagHasChildrenError({
        status: 409,
        code: 'TAG_HAS_CHILDREN',
        message: '存在子标签',
        details: { childCount: 3, affectedAssetCount: 42 },
      }),
    ).toEqual({ childCount: 3, affectedAssetCount: 42 })

    expect(parseTagHasChildrenError({ status: 409, code: 'TAG_HAS_CHILDREN' })).toEqual({
      childCount: 0,
      affectedAssetCount: 0,
    })
    expect(parseTagHasChildrenError({ status: 409, code: 'TAG_EXISTS' })).toBeNull()
    expect(parseTagHasChildrenError(new Error('network'))).toBeNull()
    expect(parseTagHasChildrenError(null)).toBeNull()
  })
})
