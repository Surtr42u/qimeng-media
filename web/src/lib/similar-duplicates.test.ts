import { describe, expect, it } from 'vitest'
import type { SimilarDuplicateGroup, SimilarDuplicateGroupItem } from '@/api/generated'
import {
  DEFAULT_SIMILAR_FILTERS,
  DUPLICATES_TAB_EXACT,
  DUPLICATES_TAB_IGNORED,
  DUPLICATES_TAB_SIMILAR,
  SIMILAR_DUPLICATES_PAGE_LIMIT,
  SIMILAR_LOOSE_MAX_DHASH,
  SIMILAR_LOOSE_MAX_PHASH,
  SIMILAR_STANDARD_MAX_DHASH,
  SIMILAR_STANDARD_MAX_PHASH,
  SIMILAR_STRICT_MAX_DHASH,
  SIMILAR_STRICT_MAX_PHASH,
  buildSimilarQueryParams,
  describePerceptualHashProgress,
  findSharedExactSha256,
  formatDistanceRange,
  formatResolution,
  formatSimilarGroupDistanceSummary,
  getSimilarThresholdPreset,
  hasActiveSimilarFilters,
  normalizeSimilarDuplicateGroupList,
  parseDuplicatesTab,
  sortSimilarGroupItems,
  writeDuplicatesTabParam,
} from './similar-duplicates'

function makeSimilarItem(overrides: Partial<SimilarDuplicateGroupItem> = {}): SimilarDuplicateGroupItem {
  return {
    assetId: 'asset-1',
    libraryId: 'lib-1',
    libraryName: '常规图库',
    libraryKind: 'normal',
    relPath: 'folder/pic-a.jpg',
    fileName: 'pic-a.jpg',
    mediaType: 'image',
    width: 1920,
    height: 1080,
    sizeBytes: 1024 * 512,
    mtime: '2026-11-12T08:00:00Z',
    contentVersion: 1,
    contentSha256: null,
    thumbUrl: '/api/v1/assets/asset-1/thumb?sig=demo',
    dhashDistance: 0,
    phashDistance: 0,
    tagCount: 2,
    authorNames: ['作者甲'],
    likeCount: 1,
    favorited: false,
    viewCount: 10,
    playCount: 0,
    browseSeconds: 30,
    subtitleCount: 0,
    subtitleLanguages: [],
    ...overrides,
  }
}

function makeSimilarGroup(
  items: SimilarDuplicateGroupItem[],
  overrides: Partial<SimilarDuplicateGroup> = {},
): SimilarDuplicateGroup {
  return {
    groupId: '0123456789abcdef',
    minDhashDistance: 2,
    maxDhashDistance: 5,
    minPhashDistance: 3,
    maxPhashDistance: 7,
    libraryKinds: ['normal'],
    crossKind: false,
    recommendedKeepAssetId: items[0]?.assetId ?? 'asset-1',
    items,
    ...overrides,
  }
}

describe('视觉相似图候选纯函数与协议映射（Phase 6 P6-2）', () => {
  it('双标签页 URL 解析与写回保留既有来源参数（如 from=service）', () => {
    expect(parseDuplicatesTab(null)).toBe(DUPLICATES_TAB_EXACT)
    expect(parseDuplicatesTab('')).toBe(DUPLICATES_TAB_EXACT)
    expect(parseDuplicatesTab('exact')).toBe(DUPLICATES_TAB_EXACT)
    expect(parseDuplicatesTab('unknown')).toBe(DUPLICATES_TAB_EXACT)
    expect(parseDuplicatesTab('similar')).toBe(DUPLICATES_TAB_SIMILAR)
    expect(parseDuplicatesTab('ignored')).toBe(DUPLICATES_TAB_IGNORED)

    const prev = new URLSearchParams('from=service')
    const toSimilar = writeDuplicatesTabParam(prev, DUPLICATES_TAB_SIMILAR)
    expect(toSimilar.get('from')).toBe('service')
    expect(toSimilar.get('tab')).toBe('similar')
    expect(prev.get('tab')).toBeNull()

    const toIgnored = writeDuplicatesTabParam(toSimilar, DUPLICATES_TAB_IGNORED)
    expect(toIgnored.get('from')).toBe('service')
    expect(toIgnored.get('tab')).toBe('ignored')

    const backToExact = writeDuplicatesTabParam(toIgnored, DUPLICATES_TAB_EXACT)
    expect(backToExact.get('from')).toBe('service')
    expect(backToExact.get('tab')).toBe('exact')
  })

  it('相似度预设与查询参数构造符合 OpenAPI 契约（all 时省略过滤键）', () => {
    expect(getSimilarThresholdPreset('strict')).toMatchObject({
      maxDhashDistance: SIMILAR_STRICT_MAX_DHASH,
      maxPhashDistance: SIMILAR_STRICT_MAX_PHASH,
    })
    expect(getSimilarThresholdPreset('standard')).toMatchObject({
      maxDhashDistance: SIMILAR_STANDARD_MAX_DHASH,
      maxPhashDistance: SIMILAR_STANDARD_MAX_PHASH,
    })
    expect(getSimilarThresholdPreset('loose')).toMatchObject({
      maxDhashDistance: SIMILAR_LOOSE_MAX_DHASH,
      maxPhashDistance: SIMILAR_LOOSE_MAX_PHASH,
    })

    const defaultQuery = buildSimilarQueryParams(DEFAULT_SIMILAR_FILTERS, SIMILAR_DUPLICATES_PAGE_LIMIT, 0)
    expect(defaultQuery).toEqual({
      limit: 30,
      offset: 0,
      maxDhashDistance: 8,
      maxPhashDistance: 10,
      includeExact: false,
    })
    expect('kind' in defaultQuery).toBe(false)
    expect('mediaType' in defaultQuery).toBe(false)
    expect(hasActiveSimilarFilters(DEFAULT_SIMILAR_FILTERS)).toBe(false)

    const customFilters = {
      kind: 'cos' as const,
      mediaType: 'video' as const,
      preset: 'loose' as const,
      includeExact: true,
    }
    expect(hasActiveSimilarFilters(customFilters)).toBe(true)
    expect(buildSimilarQueryParams(customFilters, 30, 60)).toEqual({
      limit: 30,
      offset: 60,
      kind: 'cos',
      mediaType: 'video',
      maxDhashDistance: 12,
      maxPhashDistance: 14,
      includeExact: true,
    })
  })

  it('分辨率与汉明距离范围格式化处理单值、区间与缺失值', () => {
    expect(formatResolution(2048, 3072)).toBe('2048 × 3072')
    expect(formatResolution(null, 1080)).toBe('分辨率未知')
    expect(formatResolution(1920, undefined)).toBe('分辨率未知')
    expect(formatResolution(0, 1080)).toBe('分辨率未知')
    expect(formatResolution(-1, 1080)).toBe('分辨率未知')

    expect(formatDistanceRange(4, 4)).toBe('4')
    expect(formatDistanceRange(2, 6)).toBe('2–6')
    expect(
      formatSimilarGroupDistanceSummary({
        minDhashDistance: 3,
        maxDhashDistance: 3,
        minPhashDistance: 4,
        maxPhashDistance: 8,
      }),
    ).toBe('dHash 3 · pHash 4–8')
  })

  it('检测相似组内共享同一非空 SHA-256 的成员，忽略空值与单次指纹', () => {
    const shaA = 'a'.repeat(64)
    const shaB = 'b'.repeat(64)
    const shaC = 'c'.repeat(64)

    expect(
      findSharedExactSha256([
        makeSimilarItem({ assetId: '1', contentSha256: null }),
        makeSimilarItem({ assetId: '2', contentSha256: '' }),
        makeSimilarItem({ assetId: '3', contentSha256: '   ' }),
        makeSimilarItem({ assetId: '4', contentSha256: shaA }),
      ]),
    ).toEqual([])

    expect(
      findSharedExactSha256([
        makeSimilarItem({ assetId: '1', contentSha256: shaA }),
        makeSimilarItem({ assetId: '2', contentSha256: shaB }),
        makeSimilarItem({ assetId: '3', contentSha256: shaA }),
        makeSimilarItem({ assetId: '4', contentSha256: shaC }),
        makeSimilarItem({ assetId: '5', contentSha256: shaB }),
      ]),
    ).toEqual([shaA, shaB])
  })

  it('推荐保留锚点置顶且其余成员保持原顺序', () => {
    const a = makeSimilarItem({ assetId: 'a', dhashDistance: 4 })
    const b = makeSimilarItem({ assetId: 'b', dhashDistance: 0 })
    const c = makeSimilarItem({ assetId: 'c', dhashDistance: 6 })
    const group = makeSimilarGroup([a, b, c], { recommendedKeepAssetId: 'b' })

    expect(sortSimilarGroupItems(group).map((item) => item.assetId)).toEqual(['b', 'a', 'c'])
    expect(
      sortSimilarGroupItems(makeSimilarGroup([a, c], { recommendedKeepAssetId: 'missing' })).map(
        (item) => item.assetId,
      ),
    ).toEqual(['a', 'c'])
  })

  it('感知哈希补算进度映射覆盖加载、未提供、补算中、缺缩略图、已完成与空库', () => {
    expect(describePerceptualHashProgress(null, { missingReason: 'loading' })).toMatchObject({
      percent: null,
      percentLabel: '—',
      stateLabel: '等待状态',
      algoLabel: '—',
    })
    expect(describePerceptualHashProgress(undefined, { missingReason: 'unsupported' })).toMatchObject({
      percent: null,
      percentLabel: '—',
      stateLabel: '未提供',
    })

    expect(
      describePerceptualHashProgress({
        totalAssets: 500,
        hashedAssets: 250,
        pendingAssets: 250,
        missingThumbAssets: 12,
        progressPercent: 50,
        running: true,
        algoVersion: 'v1',
      }),
    ).toMatchObject({
      percent: 50,
      percentLabel: '50%',
      stateLabel: '补算中',
      algoLabel: 'v1',
      caption: '已算 250 / 500 · 待算 250（含 12 项缺 1024px 缩略图）',
    })

    expect(
      describePerceptualHashProgress({
        totalAssets: 100,
        hashedAssets: 95,
        pendingAssets: 5,
        missingThumbAssets: 5,
        progressPercent: 95.4,
        running: false,
        algoVersion: 'v1',
      }),
    ).toMatchObject({
      percent: 95.4,
      percentLabel: '95.4%',
      stateLabel: '等待缩略图',
    })

    expect(
      describePerceptualHashProgress({
        totalAssets: 100,
        hashedAssets: 90,
        pendingAssets: 10,
        missingThumbAssets: 2,
        progressPercent: 90,
        running: false,
        algoVersion: 'v1',
      }),
    ).toMatchObject({
      stateLabel: '等待让路',
    })

    expect(
      describePerceptualHashProgress({
        totalAssets: 120,
        hashedAssets: 120,
        pendingAssets: 0,
        missingThumbAssets: 0,
        progressPercent: 100,
        running: false,
        algoVersion: 'v1',
      }),
    ).toMatchObject({
      percent: 100,
      percentLabel: '100%',
      stateLabel: '已完成',
      caption: '全部 120 项已完成感知哈希索引',
    })

    expect(
      describePerceptualHashProgress({
        totalAssets: 0,
        hashedAssets: 0,
        pendingAssets: 0,
        missingThumbAssets: 0,
        progressPercent: 100,
        running: false,
        algoVersion: 'v1',
      }),
    ).toMatchObject({
      stateLabel: '暂无资产',
    })
  })

  it('响应体防御性规范化处理异常字段而不产生 NaN', () => {
    const normalized = normalizeSimilarDuplicateGroupList({
      totalGroups: -5,
      truncated: true,
      scannedAssets: Number.NaN,
      progress: {
        totalAssets: 10,
        hashedAssets: 8,
        pendingAssets: 2,
        missingThumbAssets: 1,
        progressPercent: 120,
        running: true,
        algoVersion: 'v1',
      },
      groups: null,
    })
    expect(normalized).toEqual({
      totalGroups: 0,
      truncated: true,
      scannedAssets: 0,
      progress: {
        totalAssets: 10,
        hashedAssets: 8,
        pendingAssets: 2,
        missingThumbAssets: 1,
        progressPercent: 100,
        running: true,
        algoVersion: 'v1',
      },
      groups: [],
    })
  })
})
