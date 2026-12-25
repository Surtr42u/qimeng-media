import { describe, expect, it } from 'vitest'
import {
  buildFourDimSummaryChips,
  buildPanelSummaryChips,
  countActivePanelFilters,
} from './filter-summary'
import { defaultFourDimState } from './four-dim-filters'
import { newPanelState } from './panel-filters'

describe('filter-summary 紧凑筛选摘要芯片', () => {
  it('默认态无芯片且计数为 0', () => {
    const panel = newPanelState()
    expect(countActivePanelFilters(panel)).toBe(0)
    expect(buildPanelSummaryChips(panel, [])).toEqual([])
    expect(buildFourDimSummaryChips(defaultFourDimState())).toEqual([])
  })

  it('正确汇总四维与面板芯片（含年份区间与标签名映射）', () => {
    const four = {
      ...defaultFourDimState(),
      partition: 'cos' as const,
      characterSel: { kind: 'work' as const, value: 'Fate' },
      mediaType: 'video' as const,
    }
    expect(buildFourDimSummaryChips(four).map((c) => c.label)).toEqual([
      '分区: COS',
      '作品: Fate',
      '类型: 视频',
    ])

    const panel = {
      ...newPanelState(),
      sort: '观看次数' as const,
      size: '>50MB',
      time: '按年份区间',
      yearFrom: '2022',
      yearTo: '2025',
      tags: ['t1', 't2'],
    }
    expect(countActivePanelFilters(panel)).toBe(5)
    expect(buildPanelSummaryChips(panel, [{ id: 't1', scope: 'video', name: '风景' }]).map((c) => c.label)).toEqual([
      '排序: 观看次数',
      '大小: >50MB',
      '时间: 2022-2025 年',
      '#风景',
      '已选标签',
    ])
  })
})
