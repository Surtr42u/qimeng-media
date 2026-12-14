import { describe, expect, it } from 'vitest'
import {
  PARTITION_OPTIONS,
  SEARCH_TYPE_OPTIONS,
  TYPE_TO_MEDIA,
  newSearchPageState,
  parseSearchPageParams,
  writeSearchPageParams,
} from './search-state'

describe('search-state URL 同步与默认值', () => {
  it('默认态为全部分区与综合类型，且选项枚举顺序与原型一致', () => {
    expect(PARTITION_OPTIONS).toEqual(['全部', '常规', 'COS'])
    expect(SEARCH_TYPE_OPTIONS).toEqual(['综合', '视频', '动图', '图片'])
    expect(newSearchPageState()).toStrictEqual({ partition: '全部', type: '综合' })
    expect(TYPE_TO_MEDIA).toStrictEqual({
      综合: undefined,
      视频: 'video',
      动图: 'animated_image',
      图片: 'image',
    })
  })

  it('双向读写保留 q 等其他参数，默认档从 URL 省略保持路径干净', () => {
    const initial = new URLSearchParams('q=朱诺&extra=1')
    const written = writeSearchPageParams(initial, { partition: 'COS', type: '视频' })
    expect(written.get('q')).toBe('朱诺')
    expect(written.get('extra')).toBe('1')
    expect(written.get('partition')).toBe('cos')
    expect(written.get('type')).toBe('video')
    expect(parseSearchPageParams(written)).toStrictEqual({ partition: 'COS', type: '视频' })

    const regularAnimated = writeSearchPageParams(written, { partition: '常规', type: '动图' })
    expect(regularAnimated.get('partition')).toBe('regular')
    expect(regularAnimated.get('type')).toBe('animated_image')
    expect(parseSearchPageParams(regularAnimated)).toStrictEqual({ partition: '常规', type: '动图' })

    const reset = writeSearchPageParams(regularAnimated, newSearchPageState())
    expect(reset.toString()).toBe('q=%E6%9C%B1%E8%AF%BA&extra=1')
    expect(parseSearchPageParams(reset)).toStrictEqual({ partition: '全部', type: '综合' })
  })

  it('兼容解析 all 规范值；非法或原型污染键安全回落默认态', () => {
    expect(parseSearchPageParams(new URLSearchParams('q=x&partition=all&type=all'))).toStrictEqual({
      partition: '全部',
      type: '综合',
    })
    expect(
      parseSearchPageParams(new URLSearchParams('q=x&partition=evil&type=audio')),
    ).toStrictEqual(newSearchPageState())
    expect(
      parseSearchPageParams(new URLSearchParams('q=x&partition=toString&type=constructor')),
    ).toStrictEqual(newSearchPageState())
  })

  it('详情返回/重载场景：冻结的 URL 查询串可无损还原分区与类型筛选', () => {
    const frozenSearch = '?q=%E5%B0%8F%E7%8C%AB&partition=regular&type=image'
    const restored = parseSearchPageParams(new URLSearchParams(frozenSearch))
    expect(restored).toStrictEqual({ partition: '常规', type: '图片' })
  })
})
