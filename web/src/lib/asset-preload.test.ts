import { describe, expect, it } from 'vitest'
import {
  MAX_PRELOAD_IMAGE_BYTES,
  PREFETCH_COOLDOWN_MS,
  orderedNeighborIds,
  resolvePreloadDirection,
  sameNavSequence,
  shouldPreloadOriginalImage,
  shouldTriggerPointerPrefetch,
} from './asset-preload'

describe('asset-preload 方向感知邻图与大小过滤策略', () => {
  it('MAX_PRELOAD_IMAGE_BYTES 锁定为 30 MiB', () => {
    expect(MAX_PRELOAD_IMAGE_BYTES).toBe(30 * 1024 * 1024)
  })

  it('方向感知邻图顺序：前进先 N+1 后 N-1，后退先 N-1 后 N+1，越界与重复安全过滤', () => {
    expect(orderedNeighborIds(['a', 'b', 'c', 'd'], 1, 1)).toEqual(['c', 'a'])
    expect(orderedNeighborIds(['a', 'b', 'c', 'd'], 1, -1)).toEqual(['a', 'c'])
    expect(orderedNeighborIds(['a', 'b', 'c'], 0, 1)).toEqual(['b'])
    expect(orderedNeighborIds(['a', 'b', 'c'], 2, 1)).toEqual(['b'])
    expect(orderedNeighborIds(['a'], 0, 1)).toEqual([])
    expect(orderedNeighborIds(['a', 'a', 'b'], 0, 1)).toEqual([])
    expect(orderedNeighborIds(['b', 'a', 'b'], 1, 1)).toEqual(['b'])
    expect(orderedNeighborIds(['a', 'b'], 5, 1)).toEqual([])
  })

  it('批次序列克隆对比与翻图方向推导', () => {
    const first = ['a', 'b', 'c']
    const cloned = ['a', 'b', 'c']
    expect(sameNavSequence(first, cloned)).toBe(true)
    expect(resolvePreloadDirection({ ids: first, index: 2 }, { ids: cloned, index: 1 })).toBe(-1)
    expect(resolvePreloadDirection({ ids: first, index: 1 }, { ids: cloned, index: 2 })).toBe(1)
    expect(resolvePreloadDirection({ ids: first, index: 2 }, { ids: ['x', 'y'], index: 0 })).toBe(1)
    expect(resolvePreloadDirection(null, { ids: first, index: 1 })).toBe(1)
  })

  it('仅非视频且体积 ≤ 30 MiB 的图片允许预解码', () => {
    expect(
      shouldPreloadOriginalImage({
        mediaType: 'image',
        sizeBytes: MAX_PRELOAD_IMAGE_BYTES,
        origUrl: '/media/orig/a?exp=1&sig=s',
      }),
    ).toBe(true)
    expect(
      shouldPreloadOriginalImage({
        mediaType: 'animated_image',
        sizeBytes: 1024,
        origUrl: '/media/orig/b?exp=1&sig=s',
      }),
    ).toBe(true)
    // 超出 30 MiB 跳过
    expect(
      shouldPreloadOriginalImage({
        mediaType: 'image',
        sizeBytes: MAX_PRELOAD_IMAGE_BYTES + 1,
        origUrl: '/media/orig/huge?exp=1&sig=s',
      }),
    ).toBe(false)
    // 视频一律跳过
    expect(
      shouldPreloadOriginalImage({
        mediaType: 'video',
        sizeBytes: 512,
        origUrl: '/media/orig/v?exp=1&sig=s',
      }),
    ).toBe(false)
    // 缺 URL / 非法大小跳过
    expect(shouldPreloadOriginalImage({ mediaType: 'image', sizeBytes: 100, origUrl: '' })).toBe(
      false,
    )
    expect(
      shouldPreloadOriginalImage({ mediaType: 'image', sizeBytes: -1, origUrl: '/media/orig/x' }),
    ).toBe(false)
    expect(shouldPreloadOriginalImage(null)).toBe(false)
  })

  it('pointerdown 意图预取门控：仅左键或触控、冷却窗内同 ID 不重复触发', () => {
    expect(shouldTriggerPointerPrefetch('mouse', 0, 'a1', null, 0, 1000)).toBe(true)
    expect(shouldTriggerPointerPrefetch('touch', 0, 'a1', null, 0, 1000)).toBe(true)
    expect(shouldTriggerPointerPrefetch('mouse', 2, 'a1', null, 0, 1000)).toBe(false) // 右键忽略
    expect(shouldTriggerPointerPrefetch('mouse', 0, undefined, null, 0, 1000)).toBe(false)
    // 冷却窗内同项跳过，超时或换项放行
    expect(
      shouldTriggerPointerPrefetch('mouse', 0, 'a1', 'a1', 1000, 1000 + PREFETCH_COOLDOWN_MS - 1),
    ).toBe(false)
    expect(
      shouldTriggerPointerPrefetch('mouse', 0, 'a1', 'a1', 1000, 1000 + PREFETCH_COOLDOWN_MS),
    ).toBe(true)
    expect(shouldTriggerPointerPrefetch('mouse', 0, 'a2', 'a1', 1000, 1050)).toBe(true)
  })
})
