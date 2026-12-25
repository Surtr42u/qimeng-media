import { describe, expect, it } from 'vitest'
import { DEFAULT_RECOMMEND_MODE, RECOMMEND_MODES, resolveRecommendMode } from './recommend-modes'

describe('recommend-modes 推荐模式 v2', () => {
  it('恰好提供 smart / focused / explore 三张语义卡片且 smart 为默认', () => {
    expect(DEFAULT_RECOMMEND_MODE).toBe('smart')
    expect(RECOMMEND_MODES.map((m) => m.mode)).toEqual(['smart', 'focused', 'explore'])
    expect(RECOMMEND_MODES[0]?.badge).toBe('默认')
  })

  it('resolveRecommendMode 兼容合法模式并安全回落缺省或旧 9 字段配置', () => {
    expect(resolveRecommendMode({ mode: 'smart' })).toBe('smart')
    expect(resolveRecommendMode({ mode: 'focused' })).toBe('focused')
    expect(resolveRecommendMode({ mode: 'explore' })).toBe('explore')
    expect(resolveRecommendMode({})).toBe('smart')
    expect(resolveRecommendMode(null)).toBe('smart')
    expect(resolveRecommendMode(undefined)).toBe('smart')
    expect(resolveRecommendMode({ tagRelevance: 0.22, maxRandom: 0.3 })).toBe('smart')
  })
})
