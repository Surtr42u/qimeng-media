import { describe, expect, it } from 'vitest'
import { sortTagsByName } from './tag-order'

describe('sortTagsByName', () => {
  it('sorts Chinese tag names in pinyin order without mutating input', () => {
    const tags = [
      { id: '1', name: '蓝色' },
      { id: '2', name: '红色' },
      { id: '3', name: '白色' },
      { id: '4', name: '黑色' },
    ]
    const ordered = sortTagsByName(tags)
    expect(ordered.map(t => t.name)).toEqual(['白色', '黑色', '红色', '蓝色'])
    expect(tags.map(t => t.name)).toEqual(['蓝色', '红色', '白色', '黑色'])
  })

  it('orders embedded numbers naturally without integer overflow', () => {
    const tags = [
      { id: '1', name: '标签10' },
      { id: '2', name: '标签100000000000000000000' },
      { id: '3', name: '标签2' },
      { id: '4', name: '标签1' },
    ]
    expect(sortTagsByName(tags).map(t => t.name)).toEqual([
      '标签1',
      '标签2',
      '标签10',
      '标签100000000000000000000',
    ])
  })

  it('breaks equal names deterministically by id', () => {
    const tags = [
      { id: 'b', name: '同名' },
      { id: 'a', name: '同名' },
    ]
    expect(sortTagsByName(tags).map(t => t.id)).toEqual(['a', 'b'])
    expect(sortTagsByName(tags)).toEqual(sortTagsByName([...tags].reverse()))
  })

  it('handles prefixes, zero-padded numbers, and missing optional fields deterministically', () => {
    const tags = [
      { id: '1', name: '系列10' },
      { id: '2', name: '系列02' },
      { id: '3', name: '系列' },
      { id: '4', name: '系列2' },
      { id: '5', name: '系列0' },
      {},
    ]
    const ordered = sortTagsByName(tags)
    expect(ordered[0]).toEqual({})
    expect(ordered[1]?.name).toBe('系列')
    expect(ordered[2]?.name).toBe('系列0')
    expect(ordered.slice(3, 5).map(t => t.name).sort()).toEqual(['系列02', '系列2'])
    expect(ordered[5]?.name).toBe('系列10')
  })
})
