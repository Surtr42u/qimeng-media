import { describe, expect, it } from 'vitest'
import {
  isPanelActive,
  newPanelState,
  SORT_OPTIONS,
  SORT_TO_ASSET_KEY,
} from './panel-filters'

describe('更多筛选面板排序档位', () => {
  it('包含文件名自然排序档位并映射到协议 name', () => {
    expect(SORT_OPTIONS).toEqual(['默认', '观看次数', '文件大小', '文件名'])
    expect(SORT_TO_ASSET_KEY.默认).toBe('fileDate')
    expect(SORT_TO_ASSET_KEY.观看次数).toBe('viewCount')
    expect(SORT_TO_ASSET_KEY.文件大小).toBe('sizeBytes')
    expect(SORT_TO_ASSET_KEY.文件名).toBe('name')
  })

  it('选择文件名排序时面板视为激活状态', () => {
    const initial = newPanelState()
    expect(isPanelActive(initial)).toBe(false)
    expect(isPanelActive({ ...initial, sort: '文件名' })).toBe(true)
  })
})
