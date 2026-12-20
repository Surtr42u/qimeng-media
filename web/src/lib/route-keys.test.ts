import { describe, expect, it } from 'vitest'
import {
  ALBUMS_PATH,
  MAINTENANCE_DUPLICATES_PATH,
  MINE_PATH,
  SEARCH_PATH,
  assetDetail,
  assetDetailNavState,
  assetDetailWithSearch,
  buildAssetNavContext,
  collectionPath,
  authorCollectionPath,
  isAssetDetailPath,
  listKeyFromPath,
  readAssetNavState,
  readBackdropKey,
} from './route-keys'

describe('assetDetail', () => {
  it('由 id 生成 /app/asset/:assetId 路径', () => {
    expect(assetDetail('abc123')).toBe('/app/asset/abc123')
  })
})

describe('isAssetDetailPath', () => {
  it('命中：/app/asset/:assetId', () => {
    expect(isAssetDetailPath('/app/asset/x')).toBe(true)
  })

  it('不命中：首页 / 缺 id 段 / 详情后多段 / 根路径', () => {
    expect(isAssetDetailPath('/app/home')).toBe(false)
    expect(isAssetDetailPath('/app/asset')).toBe(false)
    expect(isAssetDetailPath('/app/asset/x/extra')).toBe(false)
    expect(isAssetDetailPath('/')).toBe(false)
  })
})

describe('listKeyFromPath', () => {
  it('组内列表路径返回自身（键=pathname，与 backdrop 写入侧同一口径）', () => {
    expect(listKeyFromPath('/app/home')).toBe('/app/home')
    expect(listKeyFromPath(ALBUMS_PATH)).toBe('/app/albums')
    expect(listKeyFromPath(MINE_PATH)).toBe('/app/mine')
    expect(listKeyFromPath(SEARCH_PATH)).toBe('/app/search')
    expect(listKeyFromPath(MAINTENANCE_DUPLICATES_PATH)).toBe('/app/maintenance/duplicates')
  })

  it('详情 / 组外页面 / 根路径 → null（都不是底衬列表）', () => {
    expect(listKeyFromPath('/app/asset/x')).toBeNull()
    expect(listKeyFromPath('/app/settings')).toBeNull()
    expect(listKeyFromPath('/app/data')).toBeNull()
    expect(listKeyFromPath('/app/collection/author/x')).toBeNull()
    expect(listKeyFromPath('/')).toBeNull()
  })

  it('带查询串的 pathname 不命中（本函数只吃 pathname，search 由调用方剥离）', () => {
    expect(listKeyFromPath('/app/home?tab=cos')).toBeNull()
  })
})

describe('readBackdropKey', () => {
  it('合法 backdrop（已登记组内列表键）原样返回；与同级 nav 快照字段共存', () => {
    expect(readBackdropKey({ ids: ['a'], index: 0, backdrop: '/app/albums' })).toBe('/app/albums')
    expect(readBackdropKey({ ids: ['a'], index: 0, backdrop: '/app/mine' })).toBe('/app/mine')
    expect(readBackdropKey({ ids: ['a'], index: 0, backdrop: SEARCH_PATH })).toBe('/app/search')
    expect(readBackdropKey({ ids: ['a'], index: 0, backdrop: MAINTENANCE_DUPLICATES_PATH })).toBe(
      '/app/maintenance/duplicates',
    )
    expect(readBackdropKey({ ids: ['a'], index: 0, backdrop: '/app/home' })).toBe('/app/home')
  })

  it('未携带 → null（布局侧缺省 home；写入侧不写该字段，home 链零回归）', () => {
    expect(readBackdropKey({ ids: ['a'], index: 0 })).toBeNull()
    expect(readBackdropKey({})).toBeNull()
  })

  it('state 非 object（null / 原始值 / undefined）→ null', () => {
    expect(readBackdropKey(null)).toBeNull()
    expect(readBackdropKey(undefined)).toBeNull()
    expect(readBackdropKey('x')).toBeNull()
    expect(readBackdropKey(42)).toBeNull()
  })

  it('不合法（非字符串 / 非组内列表键）→ null，不猜', () => {
    expect(readBackdropKey({ backdrop: 'albums' })).toBeNull()
    expect(readBackdropKey({ backdrop: '/app/data' })).toBeNull()
    expect(readBackdropKey({ backdrop: '/app/asset/x' })).toBeNull()
    expect(readBackdropKey({ backdrop: 42 })).toBeNull()
    expect(readBackdropKey({ backdrop: null })).toBeNull()
  })
})

describe('collectionPath', () => {
  it('kind/name 拼段：作者与标签两种 kind', () => {
    expect(collectionPath('author', '测试作者二')).toBe(
      '/app/collection/author/%E6%B5%8B%E8%AF%95%E4%BD%9C%E8%80%85%E4%BA%8C',
    )
    expect(collectionPath('tag', '深链测试')).toBe(
      '/app/collection/tag/%E6%B7%B1%E9%93%BE%E6%B5%8B%E8%AF%95',
    )
  })

  it('name 内 URL 结构字符被编码（generatePath 内部 encode，调用方不得预编码）', () => {
    expect(collectionPath('author', 'a/b?c#d')).toBe('/app/collection/author/a%2Fb%3Fc%23d')
  })
})

describe('readAssetNavState', () => {
  it('合法快照（无 origUrls）通过：返回对象恒携带 origUrls 键（未传为显式 undefined）', () => {
    expect(readAssetNavState({ ids: ['a', 'b'], index: 1 })).toStrictEqual({
      ids: ['a', 'b'],
      index: 1,
      origUrls: undefined,
    })
  })

  it('合法快照（origUrls 全 string）原样保留；元素允许 undefined（与 ids 对齐的可选直链）', () => {
    expect(
      readAssetNavState({ ids: ['a', 'b', 'c'], index: 2, origUrls: ['u1', undefined, 'u3'] }),
    ).toStrictEqual({ ids: ['a', 'b', 'c'], index: 2, origUrls: ['u1', undefined, 'u3'] })
  })

  it('state 非 object（null / 原始值 / undefined）→ null（按无上下文处理）', () => {
    expect(readAssetNavState(null)).toBeNull()
    expect(readAssetNavState('x')).toBeNull()
    expect(readAssetNavState(42)).toBeNull()
    expect(readAssetNavState(undefined)).toBeNull()
  })

  it('ids 非数组或缺失 → null（整包拒绝，不降级部分保留）', () => {
    expect(readAssetNavState({ ids: 'a,b', index: 0 })).toBeNull()
    expect(readAssetNavState({ index: 0 })).toBeNull()
  })

  it('ids 含非 string 元素 → null', () => {
    expect(readAssetNavState({ ids: ['a', 2], index: 0 })).toBeNull()
    expect(readAssetNavState({ ids: ['a', null], index: 0 })).toBeNull()
  })

  it('index 非整数 → null（小数 / 字符串 / NaN）', () => {
    expect(readAssetNavState({ ids: ['a'], index: 1.5 })).toBeNull()
    expect(readAssetNavState({ ids: ['a'], index: '0' })).toBeNull()
    expect(readAssetNavState({ ids: ['a'], index: Number.NaN })).toBeNull()
  })

  it('index 越界（负数 / ≥length）→ null', () => {
    expect(readAssetNavState({ ids: ['a'], index: -1 })).toBeNull()
    expect(readAssetNavState({ ids: ['a', 'b'], index: 2 })).toBeNull()
  })

  it('空 ids 数组 → null（index 0 也满足 ≥length 越界判定，空流无上下文）', () => {
    expect(readAssetNavState({ ids: [], index: 0 })).toBeNull()
  })

  it('origUrls 混型（非 string|undefined）或非数组 → null', () => {
    expect(readAssetNavState({ ids: ['a'], index: 0, origUrls: ['u1', 2] })).toBeNull()
    expect(readAssetNavState({ ids: ['a'], index: 0, origUrls: ['u1', null] })).toBeNull()
    expect(readAssetNavState({ ids: ['a'], index: 0, origUrls: 'u1' })).toBeNull()
  })
})

describe('assetDetailWithSearch', () => {
  it('search 空串不加 ?（无查询时结尾就是纯路径）', () => {
    expect(assetDetailWithSearch('a1', '')).toBe('/app/asset/a1')
  })

  it('带查询串原样拼接不重写（?tab/?period 随行使叠加底衬全程保持同一条流）', () => {
    expect(assetDetailWithSearch('a1', '?tab=cos&period=week')).toBe(
      '/app/asset/a1?tab=cos&period=week',
    )
  })

  it('id 不做合法性校验，generatePath 直拼（空 id 吃掉 :assetId 段；特殊字符走 percent-encode）', () => {
    // 实测 react-router 8 generatePath：空参产出无尾斜杠的 /app/asset（函数层不拦截）
    expect(assetDetailWithSearch('', '?tab=cos')).toBe('/app/asset?tab=cos')
    expect(assetDetailWithSearch('a b', '')).toBe('/app/asset/a%20b')
  })
})


describe('authorCollectionPath', () => {
  it('普通与COS同名主页保留各自身份，特殊字符不会拆散查询串', () => {
    const regular = new URL(authorCollectionPath('a&b', '同名'), 'https://example.org')
    const cos = new URL(authorCollectionPath('cos_a', '同名'), 'https://example.org')
    expect(regular.pathname).toBe(cos.pathname)
    expect(regular.searchParams.get('authorId')).toBe('a&b')
    expect(cos.searchParams.get('authorId')).toBe('cos_a')
  })
})

describe('buildAssetNavContext', () => {
  it('按可视顺序收集 id 与下标并跳过缺失 id 的条目', () => {
    const ctx = buildAssetNavContext([{ id: 'a' }, {}, { id: 'b' }, { id: 'c' }])
    expect(ctx.ids).toEqual(['a', 'b', 'c'])
    expect(ctx.indexAt.get('a')).toBe(0)
    expect(ctx.indexAt.get('b')).toBe(1)
    expect(ctx.indexAt.get('c')).toBe(2)
  })
})

describe('assetDetailNavState', () => {
  it('命中时组装批次上下文，仅传 backdrop 时携带 backdrop；未命中或空流返回 undefined', () => {
    const ctx = buildAssetNavContext([{ id: 'a' }, { id: 'b' }])
    expect(assetDetailNavState(ctx, 'b', SEARCH_PATH)).toStrictEqual({
      ids: ['a', 'b'],
      index: 1,
      backdrop: '/app/search',
    })
    expect(assetDetailNavState(ctx, 'a')).toStrictEqual({ ids: ['a', 'b'], index: 0 })
    expect(assetDetailNavState(ctx, 'missing', SEARCH_PATH)).toBeUndefined()
    expect(assetDetailNavState(buildAssetNavContext([]), 'a')).toBeUndefined()
  })
})
