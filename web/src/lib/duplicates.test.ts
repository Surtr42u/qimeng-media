import { describe, expect, it } from 'vitest'
import type { DuplicateGroup, DuplicateGroupItem, MergeDuplicatesResult } from '@/api/generated'
import {
  buildExactCompareItem,
  buildMergeConfirmDescription,
  buildSimilarCompareItem,
  canSelectAsKeep,
  createMergeIdempotencyKey,
  duplicateIgnorePairKey,
  formatBrowseDuration,
  formatDuplicateTimestamp,
  formatMergeResultSummary,
  isCrossKindItem,
  mergeSelectionReclaimableBytes,
  normalizeDuplicateIgnoreList,
  reconcileGroupSelection,
  selectKeepAsset,
  shortSha256,
  toggleMergeAsset,
} from './duplicates'

function makeItem(overrides: Partial<DuplicateGroupItem> = {}): DuplicateGroupItem {
  return {
    assetId: 'asset-1',
    libraryId: 'lib-1',
    libraryName: '常规图库',
    libraryKind: 'normal',
    relPath: 'folder/demo.jpg',
    fileName: 'demo.jpg',
    mediaType: 'image',
    sizeBytes: 1024 * 1024,
    mtime: '2026-11-01T10:00:00Z',
    contentVersion: 1,
    tagCount: 0,
    authorNames: [],
    likeCount: 0,
    favorited: false,
    viewCount: 0,
    playCount: 0,
    browseSeconds: 0,
    subtitleCount: 0,
    subtitleLanguages: [],
    ...overrides,
  }
}

function makeGroup(items: DuplicateGroupItem[], overrides: Partial<DuplicateGroup> = {}): DuplicateGroup {
  const kinds = Array.from(new Set(items.map((item) => item.libraryKind))).sort()
  const normalCount = items.filter((item) => item.libraryKind === 'normal').length
  const cosCount = items.filter((item) => item.libraryKind === 'cos').length
  return {
    contentSha256: 'a'.repeat(64),
    sizeBytes: 1024 * 1024,
    reclaimableBytes: (items.length - 1) * 1024 * 1024,
    libraryKinds: kinds,
    crossKind: kinds.length > 1,
    mergeable: normalCount >= 2 || cosCount >= 2,
    items,
    ...overrides,
  }
}

describe('重复文件体检纯函数与 D-11 隔离规则', () => {
  it('默认选中关联最丰富的一条为主保留项，同丰富度按最早 mtime 选择', () => {
    const plainOld = makeItem({ assetId: 'a-old', mtime: '2026-10-01T00:00:00Z' })
    const richNew = makeItem({
      assetId: 'b-rich',
      mtime: '2026-11-20T00:00:00Z',
      tagCount: 3,
      authorNames: ['作者甲'],
      favorited: true,
    })
    const group = makeGroup([plainOld, richNew])

    const selection = reconcileGroupSelection(group, null, [])
    expect(selection.keepAssetId).toBe('b-rich')
    expect(selection.mergeAssetIds).toEqual(['a-old'])
  })

  it('纯跨 kind 组（1 normal + 1 cos）不可合并且不产生选中项', () => {
    const normalItem = makeItem({ assetId: 'n1', libraryKind: 'normal' })
    const cosItem = makeItem({ assetId: 'c1', libraryKind: 'cos', libraryName: 'COS 库' })
    const group = makeGroup([normalItem, cosItem])

    expect(group.crossKind).toBe(true)
    expect(group.mergeable).toBe(false)
    expect(canSelectAsKeep(group, normalItem)).toBe(false)
    expect(canSelectAsKeep(group, cosItem)).toBe(false)
    expect(reconcileGroupSelection(group, 'n1', ['c1'])).toEqual({
      keepAssetId: null,
      mergeAssetIds: [],
    })
  })

  it('混合组（2 normal + 1 cos）仅允许在同 kind 子集内选择主保留项并自动勾选同 kind 副本', () => {
    const n1 = makeItem({ assetId: 'n1', libraryKind: 'normal', tagCount: 2 })
    const n2 = makeItem({ assetId: 'n2', libraryKind: 'normal', tagCount: 0 })
    const c1 = makeItem({ assetId: 'c1', libraryKind: 'cos', libraryName: 'COS 库', tagCount: 9 })
    const group = makeGroup([n1, n2, c1])

    expect(group.crossKind).toBe(true)
    expect(group.mergeable).toBe(true)
    expect(canSelectAsKeep(group, c1)).toBe(false)
    expect(canSelectAsKeep(group, n1)).toBe(true)

    const initial = reconcileGroupSelection(group, null, [])
    expect(initial).toEqual({ keepAssetId: 'n1', mergeAssetIds: ['n2'] })
    expect(isCrossKindItem(group, initial.keepAssetId, c1)).toBe(true)
    expect(isCrossKindItem(group, initial.keepAssetId, n2)).toBe(false)

    // 尝试把跨 kind 条目加入或切换为主保留项时保持隔离
    const toggledCross = toggleMergeAsset(group, initial, 'c1')
    expect(toggledCross).toEqual(initial)

    const switched = selectKeepAsset(group, 'n2')
    expect(switched).toEqual({ keepAssetId: 'n2', mergeAssetIds: ['n1'] })

    const unchecked = toggleMergeAsset(group, switched, 'n1')
    expect(unchecked).toEqual({ keepAssetId: 'n2', mergeAssetIds: [] })
  })

  it('按选中待合并副本计算可释放字节数', () => {
    const n1 = makeItem({ assetId: 'n1', sizeBytes: 2048 })
    const n2 = makeItem({ assetId: 'n2', sizeBytes: 2048 })
    const n3 = makeItem({ assetId: 'n3', sizeBytes: 2048 })
    const group = makeGroup([n1, n2, n3])
    expect(mergeSelectionReclaimableBytes(group, ['n2'])).toBe(2048)
    expect(mergeSelectionReclaimableBytes(group, ['n2', 'n3'])).toBe(4096)
    expect(mergeSelectionReclaimableBytes(group, [])).toBe(0)
  })

  it('确认文案明确告知守恒归并、字幕迁移与移入回收站（非永久删除）', () => {
    const keep = makeItem({ assetId: 'n1', fileName: 'master.mp4', libraryName: '主库' })
    const dup = makeItem({ assetId: 'n2', fileName: 'copy.mp4', sizeBytes: 2 * 1024 * 1024 })
    const text = buildMergeConfirmDescription(keep, [dup])
    expect(text).toContain('master.mp4')
    expect(text).toContain('守恒归并')
    expect(text).toContain('外挂字幕')
    expect(text).toContain('移入回收站')
    expect(text).toContain('不会直接永久删除')
  })

  it('整理回执、幂等键、指纹截短与时间格式化行为稳定', () => {
    const key = createMergeIdempotencyKey()
    expect(key).toMatch(/^[0-9a-f-]{36}$/i)
    expect(shortSha256('0123456789abcdef')).toBe('0123456789ab…')
    expect(shortSha256('short')).toBe('short')
    expect(formatDuplicateTimestamp('')).toBe('—')
    expect(formatDuplicateTimestamp('invalid')).toBe('—')
    expect(formatDuplicateTimestamp('2026-11-01T08:05:00Z')).toMatch(/^\d{1,2}-\d{1,2} \d{2}:\d{2}$/)
    expect(formatBrowseDuration(0)).toBe('0:00')
    expect(formatBrowseDuration(65)).toBe('1:05')

    const receipt: MergeDuplicatesResult = {
      mergeId: 'm1',
      keepAssetId: 'n1',
      mergedAssetIds: ['n2', 'n3'],
      contentSha256: 'a'.repeat(64),
      libraryKind: 'normal',
      reclaimedBytes: 2048,
      trashedItems: [
        { assetId: 'n2', libraryId: 'lib-1', relPath: 'a.mp4', trashId: 't1' },
        { assetId: 'n3', libraryId: 'lib-1', relPath: 'b.mp4', trashId: 't2' },
      ],
      migratedSubtitles: ['copy.zh.ass'],
      warnings: ['字幕 ja 语言已存在，保留主资产轨道'],
      replayed: true,
      createdAt: '2026-11-01T08:05:00Z',
    }
    const summary = formatMergeResultSummary(receipt)
    expect(summary.title).toContain('重放')
    expect(summary.metrics[0]).toContain('2 份副本')
    expect(summary.metrics[1]).toContain('2 份')
    expect(summary.metrics[2]).toContain('1 条')
    expect(summary.warnings).toEqual(['字幕 ja 语言已存在，保留主资产轨道'])
  })

  it('忽略列表规范化、成对键有序化与对比项映射稳定（BL-DUP-2/3）', () => {
    expect(normalizeDuplicateIgnoreList(null)).toEqual({ total: 0, items: [] })
    expect(normalizeDuplicateIgnoreList({ total: -1, items: 'bad' })).toEqual({ total: 0, items: [] })
    const keyAB = duplicateIgnorePairKey({
      scope: 'exact',
      assetA: { assetId: 'a' },
      assetB: { assetId: 'b' },
    })
    const keyBA = duplicateIgnorePairKey({
      scope: 'exact',
      assetA: { assetId: 'b' },
      assetB: { assetId: 'a' },
    })
    expect(keyAB).toBe('exact:a:b')
    expect(keyBA).toBe('exact:a:b')

    const exactItem = buildExactCompareItem(makeItem({ assetId: 'n1', fileName: 'a.jpg' }), 'f'.repeat(64), true)
    expect(exactItem.badgeLabel).toBe('主保留项')
    expect(exactItem.contentSha256).toBe('f'.repeat(64))

    const similarItem = buildSimilarCompareItem(
      {
        ...makeItem({ assetId: 's1', fileName: 'b.jpg' }),
        width: 1920,
        height: 1080,
        contentSha256: null,
        thumbUrl: '/api/v1/assets/s1/thumb',
        dhashDistance: 2,
        phashDistance: 4,
      },
      false,
    )
    expect(similarItem.thumbUrl).toBe('/api/v1/assets/s1/thumb')
    expect(similarItem.badgeLabel).toBe('dHash 2 · pHash 4')
  })
})
