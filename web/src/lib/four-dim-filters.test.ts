import { describe, expect, it } from 'vitest'
import {
  applyFourDimPick,
  defaultFourDimState,
  fourDimListParams,
  hasFourDimFilter,
  isFourDimOptionActive,
  parseFourDimSearchParams,
  writeFourDimSearchParams,
} from './four-dim-filters'

describe('four-dim-filters', () => {
  it('默认态为全部分区，且 regular 显式传 includeCos:false（防收藏流默认含 COS 误放大）', () => {
    const def = defaultFourDimState()
    expect(hasFourDimFilter(def)).toBe(false)
    expect(fourDimListParams(def)).toStrictEqual({ includeCos: true })
    expect(fourDimListParams({ ...def, partition: 'regular' })).toStrictEqual({ includeCos: false })
    expect(fourDimListParams({ ...def, partition: 'cos' })).toStrictEqual({ cosOnly: true })
  })

  it('切分区重置作者与角色，同分区内选择可自由组合与清除', () => {
    let state = defaultFourDimState()
    state = applyFourDimPick(state, 'author', { value: 'Re:Zero', kind: 'source' })
    state = applyFourDimPick(state, 'character', { value: '雷姆', kind: 'character' })
    state = applyFourDimPick(state, 'type', { value: 'video' })
    expect(hasFourDimFilter(state)).toBe(true)
    expect(fourDimListParams(state)).toStrictEqual({
      includeCos: true,
      source: 'Re:Zero',
      character: '雷姆',
      mediaType: 'video',
    })

    // 切分区 → 清空 authorSel / characterSel，保留 mediaType
    const switched = applyFourDimPick(state, 'partition', { value: 'cos' })
    expect(switched.partition).toBe('cos')
    expect(switched.authorSel).toBeNull()
    expect(switched.characterSel).toBeNull()
    expect(switched.mediaType).toBe('video')

    // 点「全部」清空作者或类型
    const clearedAuthor = applyFourDimPick(state, 'author', { value: '' })
    expect(clearedAuthor.authorSel).toBeNull()
    const clearedType = applyFourDimPick(state, 'type', { value: 'all' })
    expect(clearedType.mediaType).toBeNull()
  })

  it('选项激活判定区分 kind（同值不同 kind 不串高亮）', () => {
    const state = {
      ...defaultFourDimState(),
      authorSel: { kind: 'source' as const, value: '同名' },
      characterSel: { kind: 'work' as const, value: '作品A' },
    }
    expect(isFourDimOptionActive(state, 'author', { value: '同名', kind: 'source' })).toBe(true)
    expect(isFourDimOptionActive(state, 'author', { value: '同名', kind: 'author' })).toBe(false)
    expect(isFourDimOptionActive(state, 'author', { value: '' })).toBe(false)
    expect(isFourDimOptionActive(state, 'character', { value: '作品A', kind: 'work' })).toBe(true)
    expect(isFourDimOptionActive(state, 'character', { value: '作品A', kind: 'character' })).toBe(false)
  })

  it('URL 参数读写保留 tab 等无关参数并支持含冒号/斜杠的名称', () => {
    const initial = new URLSearchParams('tab=fav&q=ignored')
    const picked = {
      partition: 'cos' as const,
      authorSel: { kind: 'author' as const, value: 'a-1' },
      characterSel: { kind: 'work' as const, value: 'Fate/Stay:Night' },
      mediaType: 'animated_image' as const,
    }
    const written = writeFourDimSearchParams(initial, picked)
    expect(written.get('tab')).toBe('fav')
    expect(written.get('q')).toBe('ignored')
    expect(parseFourDimSearchParams(written)).toStrictEqual(picked)

    // 重置回默认态：删除四维参数但保留 tab=fav
    const reset = writeFourDimSearchParams(written, defaultFourDimState())
    expect(reset.toString()).toBe('tab=fav&q=ignored')
    expect(parseFourDimSearchParams(reset)).toStrictEqual(defaultFourDimState())
  })

  it('非法 URL 值安全回退到默认态', () => {
    const bad = new URLSearchParams('partition=evil&mediaType=audio')
    expect(parseFourDimSearchParams(bad)).toStrictEqual(defaultFourDimState())
  })
})
