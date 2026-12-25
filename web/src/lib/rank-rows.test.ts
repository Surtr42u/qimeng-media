import { describe, expect, it } from 'vitest'
import { authorRankRows, tagRankRows } from './rank-rows'

describe('统计榜格式化', () => {
  it('保持服务端顺序和窗口计数，并保留 tagId 与作用域轻徽标', () => {
    const rows = [{ authorId: 'a', displayName: '甲', views: 9 }, { authorId: 'b', displayName: '乙', views: 9 }]
    expect(authorRankRows(rows)).toEqual([
      { id: 'a', name: '甲', count: '9 次' },
      { id: 'b', name: '乙', count: '9 次' },
    ])
    expect(rows.map((row) => row.authorId)).toEqual(['a', 'b'])
    expect(
      tagRankRows([
        { tagId: 't-video', tag: '丝袜', scope: 'video', views: 7 },
        { tagId: 't-image', tag: '丝袜', scope: 'image', views: 4 },
      ]),
    ).toEqual([
      { id: 't-video', name: '丝袜', scope: 'video', badge: '视频', count: '7 次' },
      { id: 't-image', name: '丝袜', scope: 'image', badge: '图集', count: '4 次' },
    ])
  })
  it('真实空榜保持空数组', () => {
    expect(authorRankRows([])).toEqual([])
    expect(tagRankRows([])).toEqual([])
  })
})
