import { describe, expect, it } from 'vitest'
import { parseCollectionFilterParams, writeCollectionFilterParams } from './collection-state'

describe('collection-state URL 筛选保态', () => {
  it('常规作者：角色（含 D-12 消歧出处）与类型读写并保留 authorId/section', () => {
    const base = new URLSearchParams('authorId=one&section=updates')
    const picked = {
      attrSel: { value: '红莲', sourceName: '胜利女神' },
      mediaType: 'video' as const,
    }
    const written = writeCollectionFilterParams(base, picked, false)
    expect(written.get('authorId')).toBe('one')
    expect(written.get('section')).toBe('updates')
    expect(written.get('character')).toBe('红莲')
    expect(written.get('characterSource')).toBe('胜利女神')
    expect(written.get('work')).toBeNull()
    expect(written.get('mediaType')).toBe('video')

    // 进详情返回后从 URL 重建筛选状态（含消歧 sourceName）
    expect(parseCollectionFilterParams(written, false)).toStrictEqual(picked)

    // 取消筛选后清除筛选键但保留既有参数
    const cleared = writeCollectionFilterParams(written, { attrSel: null, mediaType: null }, false)
    expect(cleared.toString()).toBe('authorId=one&section=updates')
  })

  it('COS 作者：作品与类型读写并保留 authorId', () => {
    const base = new URLSearchParams('authorId=cos_one')
    const picked = {
      attrSel: { value: 'Fate/Stay:Night' },
      mediaType: 'animated_image' as const,
    }
    const written = writeCollectionFilterParams(base, picked, true)
    expect(written.get('authorId')).toBe('cos_one')
    expect(written.get('work')).toBe('Fate/Stay:Night')
    expect(written.get('character')).toBeNull()
    expect(written.get('characterSource')).toBeNull()
    expect(written.get('mediaType')).toBe('animated_image')

    expect(parseCollectionFilterParams(written, true)).toStrictEqual(picked)
  })

  it('切作者/标签进入干净路由时不继承旧参数；错区参数与非法类型安全忽略', () => {
    expect(parseCollectionFilterParams(new URLSearchParams('authorId=two'), false)).toStrictEqual({
      attrSel: null,
      mediaType: null,
    })
    // 常规作者忽略 work，COS 作者忽略 character，非法 mediaType 回落 null
    expect(
      parseCollectionFilterParams(new URLSearchParams('work=Fate&mediaType=audio'), false),
    ).toStrictEqual({ attrSel: null, mediaType: null })
    expect(
      parseCollectionFilterParams(
        new URLSearchParams('character=雷姆&characterSource=ReZero&mediaType=image'),
        true,
      ),
    ).toStrictEqual({ attrSel: null, mediaType: 'image' })
    // 空白 characterSource 不生成空出处字段
    expect(
      parseCollectionFilterParams(
        new URLSearchParams('character=雷姆&characterSource=%20%20'),
        false,
      ),
    ).toStrictEqual({ attrSel: { value: '雷姆' }, mediaType: null })
  })
})
