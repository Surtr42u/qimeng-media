import { describe, expect, it } from 'vitest'
import {
  applyFourDimPick,
  defaultFourDimState,
  formatFacetOptions,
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

  it('D-12：仅同一角色在当前列表中跨 >= 2 个不同非空 sourceName 时显示「角色 (出处)」', () => {
    const options = formatFacetOptions([
      { key: '红莲', name: '红莲', sourceName: '胜利女神', fileCount: 3, kind: 'character' },
      { key: '红莲', name: '红莲', sourceName: '崩坏', fileCount: 2, kind: 'character' },
      { key: '雷姆', name: '雷姆', sourceName: 'Re:Zero', fileCount: 5, kind: 'character' },
      { key: '爱丽丝', name: '爱丽丝', sourceName: '蔚蓝档案', fileCount: 4, kind: 'character' },
      { key: '爱丽丝', name: '爱丽丝', sourceName: '', fileCount: 1, kind: 'character' },
      { key: 'Saber', name: 'Saber', sourceName: 'Fate', fileCount: 6, kind: 'work' },
    ])
    expect(options.map((o) => ({ label: o.label, disambiguated: !!o.disambiguated }))).toEqual([
      { label: '红莲 (胜利女神)', disambiguated: true },
      { label: '红莲 (崩坏)', disambiguated: true },
      { label: '雷姆', disambiguated: false },
      { label: '爱丽丝', disambiguated: false },
      { label: '爱丽丝', disambiguated: false },
      { label: 'Saber', disambiguated: false },
    ])
  })

  it('D-12：跨出处消歧胶囊选中准确区分 active，联动 source 与 character 且 URL 可逆', () => {
    const opts = formatFacetOptions([
      { key: '红莲', name: '红莲', sourceName: '胜利女神', fileCount: 3, kind: 'character' },
      { key: '红莲', name: '红莲', sourceName: '崩坏', fileCount: 2, kind: 'character' },
    ])
    const picked = applyFourDimPick(defaultFourDimState(), 'character', opts[0])
    expect(picked.authorSel).toBeNull()
    expect(picked.characterSel).toStrictEqual({
      kind: 'character',
      value: '红莲',
      sourceName: '胜利女神',
    })
    expect(isFourDimOptionActive(picked, 'character', opts[0])).toBe(true)
    expect(isFourDimOptionActive(picked, 'character', opts[1])).toBe(false)
    expect(fourDimListParams(picked)).toStrictEqual({
      includeCos: true,
      character: '红莲',
      source: '胜利女神',
    })

    const url = writeFourDimSearchParams(new URLSearchParams('tab=fav'), picked)
    expect(url.get('character')).toBe('红莲')
    expect(url.get('characterSource')).toBe('胜利女神')
    expect(url.get('source')).toBeNull()
    expect(parseFourDimSearchParams(url)).toStrictEqual(picked)

    // 切作者维度为其它出处时剥离原角色消歧出处避免冲突；点「全部」清空角色及出处
    const withOtherAuthor = applyFourDimPick(picked, 'author', { value: '原神', kind: 'source' })
    expect(withOtherAuthor.characterSel).toStrictEqual({ kind: 'character', value: '红莲' })
    const clearedChar = applyFourDimPick(picked, 'character', { value: '' })
    expect(clearedChar.characterSel).toBeNull()
    expect(fourDimListParams(clearedChar)).toStrictEqual({ includeCos: true })
  })
})
