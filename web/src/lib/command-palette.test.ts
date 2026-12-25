import { describe, expect, it } from 'vitest'
import {
  STATIC_COMMANDS,
  buildCommandItems,
  fuzzyScore,
} from './command-palette'

describe('command-palette 纯函数', () => {
  it('包含全部 13 个页面入口与 2 个快捷动作', () => {
    expect(STATIC_COMMANDS.filter((c) => c.group === '页面')).toHaveLength(13)
    expect(STATIC_COMMANDS.filter((c) => c.group === '快捷动作')).toHaveLength(2)
  })

  it('fuzzyScore 满足前缀 > 子串 > 子序列 > 不匹配', () => {
    const prefix = fuzzyScore('设', '设置')
    const substr = fuzzyScore('体', '重复体检')
    const subseq = fuzzyScore('wj', 'wenjian')
    expect(prefix).toBeGreaterThan(substr)
    expect(substr).toBeGreaterThan(subseq)
    expect(subseq).toBeGreaterThan(0)
    expect(fuzzyScore('xyz', '设置')).toBe(-1)
  })

  it('空词返回全部静态命令；非空词置顶全局搜索并去重匹配缓存标签与作者', () => {
    expect(buildCommandItems('', [], [])).toHaveLength(STATIC_COMMANDS.length)

    const items = buildCommandItems(
      '黑',
      [
        { id: 't1', name: '黑丝', scope: 'image' },
        { id: 't1', name: '黑丝', scope: 'image' },
        { id: 't2', name: '风景', scope: 'video' },
      ],
      [
        { id: 'a1', displayName: '小黑', type: 'regular' },
        { id: 'a2', displayName: '星野', type: 'cos' },
      ],
    )
    expect(items[0]).toMatchObject({
      group: '搜索',
      to: '/app/search?q=%E9%BB%91',
    })
    expect(items.filter((i) => i.group === '标签')).toHaveLength(1)
    expect(items.find((i) => i.group === '标签')?.to).toContain('/app/collection/tag/')
    expect(items.filter((i) => i.group === '作者')).toHaveLength(1)
    expect(items.find((i) => i.group === '作者')?.to).toContain('authorId=a1')
  })

  it('任意关键词按关键词搜索不依赖静态命令命中', () => {
    const items = buildCommandItems('完全不存在的词zzz', [], [])
    expect(items).toHaveLength(1)
    expect(items[0].group).toBe('搜索')
    expect(items[0].to).toBe(`/app/search?q=${encodeURIComponent('完全不存在的词zzz')}`)
  })
})
