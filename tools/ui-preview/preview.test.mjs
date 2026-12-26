import test from 'node:test'
import assert from 'node:assert/strict'
import { createPreviewApi } from './api.mjs'
import { authors, createCatalog, FIXTURE_COUNT } from './fixtures/catalog.mjs'
import { assetPage, facets } from './browse.mjs'

const now = Date.UTC(2026, 9, 27, 4)

test('合成目录身份稳定，分页守恒；日期计数使用全筛选结果', () => {
  const catalog = createCatalog(now)
  assert.equal(catalog.length, FIXTURE_COUNT)
  assert.deepEqual(catalog, createCatalog(now))
  const first = assetPage(catalog, new URLSearchParams('includeCos=true&limit=60&dateCounts=true&tzOffsetMinutes=-480'))
  assert.equal(first.totalMatched, FIXTURE_COUNT)
  assert.equal(first.dateCounts.reduce((sum, bucket) => sum + bucket.fileCount, 0), FIXTURE_COUNT)
  const second = assetPage(catalog, new URLSearchParams({ includeCos: 'true', limit: '60', cursor: first.nextCursor }))
  const third = assetPage(catalog, new URLSearchParams({ includeCos: 'true', limit: '60', cursor: second.nextCursor }))
  assert.equal(third.nextCursor, null)
  assert.equal(new Set([...first.items, ...second.items, ...third.items].map(asset => asset.id)).size, FIXTURE_COUNT)
  assert.throws(() => assetPage(catalog, new URLSearchParams('cursor=unknown')))
})

test('分区与类型共同筛选，facets排自身且候选kind可回传', () => {
  const catalog = createCatalog(now)
  const params = new URLSearchParams('partition=cos&mediaType=video')
  const buckets = facets(catalog, params, authors)
  assert.equal(buckets.types.find(bucket => bucket.key === 'all').fileCount, catalog.filter(asset => asset.cos).length)
  assert.ok(buckets.authors.every(bucket => bucket.kind === 'author'))
  const picked = buckets.authors[0]
  const selected = assetPage(catalog, new URLSearchParams({ cosOnly: 'true', authorId: picked.key, mediaType: 'video' }))
  assert.ok(selected.items.length > 0)
  assert.ok(selected.items.every(asset => asset.cos && asset.authorId === picked.key && asset.mediaType === 'video'))
})

test('推荐遵守offset头；换seed保留集合并且普通与COS隔离', () => {
  const api = createPreviewApi(now)
  const first = api('/api/v1/recommendations', 'GET', new URLSearchParams('limit=60'))
  const next = api('/api/v1/recommendations', 'GET', new URLSearchParams({ limit: '60', offset: first.headers['X-Qimeng-Next-Offset'] }))
  assert.equal(new Set([...first.body, ...next.body].map(asset => asset.id)).size, 96)
  assert.equal(next.headers['X-Qimeng-Next-Offset'], '-1')
  assert.ok(first.body.every(asset => !asset.cos))
  const cos = api('/api/v1/recommendations', 'GET', new URLSearchParams('cosOnly=true'))
  assert.ok(cos.body.every(asset => asset.cos))
  const reordered = api('/api/v1/recommendations', 'GET', new URLSearchParams('seed=1'))
  assert.notEqual(reordered.body[0].id, first.body[0].id)
})

test('写入只影响当前演示实例，未知与危险操作明确拒绝', () => {
  const api = createPreviewApi(now), other = createPreviewApi(now)
  const asset = api('/api/v1/assets').body.items[0]
  api(`/api/v1/assets/${asset.id}/favorite`, 'PUT', new URLSearchParams(), { favorite: !asset.isFavorite })
  assert.notEqual(api(`/api/v1/assets/${asset.id}`).body.isFavorite, other(`/api/v1/assets/${asset.id}`).body.isFavorite)
  assert.equal(api(`/api/v1/assets/${asset.id}`, 'DELETE').status, 405)
  assert.equal(api('/api/v1/assets/upload', 'POST').status, 405)
  assert.equal(api('/api/v1/not-implemented').status, 404)
  assert.equal(api('/api/v1/stats/overview').body.totalFiles, FIXTURE_COUNT)
})

test('合成窗口扩大保留已有活动，全量与覆盖全部夹具日期的窗口一致', () => {
  const api = createPreviewApi(now)
  const views = range => api('/api/v1/stats/overview', 'GET', new URLSearchParams({ range })).body.windowTotals.viewCount
  assert.ok(views('7d') < views('day'))
  assert.equal(views('day'), views('90d'))
  assert.equal(views('all'), views('90d'))
})

test('趋势分类字段完整，分类计数与窗口汇总同源守恒', () => {
  const api = createPreviewApi(now)
  for (const range of ['7d', 'day', '90d', 'all']) {
    const params = new URLSearchParams({ range })
    const points = api('/api/v1/stats/trends', 'GET', params).body
    const overview = api('/api/v1/stats/overview', 'GET', params).body
    for (const metric of ['viewCount', 'playCount', 'seconds']) {
      assert.equal(points.reduce((sum, point) => sum + point[metric], 0), overview.windowTotals[metric])
      for (const point of points) {
        assert.deepEqual(Object.keys(point.mediaTypes).sort(), ['animated_image', 'image', 'video'])
        assert.deepEqual(Object.keys(point.sources).sort(), ['cos', 'normal'])
        assert.equal(Object.values(point.mediaTypes).reduce((sum, value) => sum + value[metric], 0), point[metric])
        assert.equal(Object.values(point.sources).reduce((sum, value) => sum + value[metric], 0), point[metric])
      }
      for (const key of ['image', 'video', 'animated_image']) assert.equal(points.reduce((sum, point) => sum + point.mediaTypes[key][metric], 0), overview.mediaTypeWindowTotals[key][metric])
      for (const key of ['normal', 'cos']) assert.equal(points.reduce((sum, point) => sum + point.sources[key][metric], 0), overview.sourceWindowTotals[key][metric])
    }
  }
})

test('总览新字段、分类型/分来源大小、健康度/互动/增长与 top-tags 协议守恒', () => {
  const api = createPreviewApi(now)
  const overviews = Object.fromEntries(['7d', 'day', '90d', 'all'].map(range => [range, api('/api/v1/stats/overview', 'GET', new URLSearchParams({ range })).body]))

  for (const [range, ov] of Object.entries(overviews)) {
    assert.equal(ov.sourceNormalCount + ov.sourceCosCount, ov.totalFiles, `${range} source count conservation`)
    assert.deepEqual(Object.keys(ov.per_type_size_bytes).sort(), ['animated_image', 'image', 'video'])
    assert.equal(
      ov.per_type_size_bytes.image + ov.per_type_size_bytes.video + ov.per_type_size_bytes.animated_image,
      ov.totalSizeBytes,
      `${range} per_type_size_bytes conservation`,
    )
    assert.deepEqual(Object.keys(ov.per_source_size_bytes).sort(), ['cos', 'normal'])
    assert.equal(ov.per_source_size_bytes.normal + ov.per_source_size_bytes.cos, ov.totalSizeBytes, `${range} per_source_size_bytes conservation`)
    assert.equal(
      ov.libraryHealth.everViewedFilesCount + ov.libraryHealth.neverViewedFilesCount,
      ov.totalFiles,
      `${range} libraryHealth conservation`,
    )
    assert.deepEqual(ov.libraryHealth, overviews.all.libraryHealth, `${range} libraryHealth must remain static across ranges`)
    for (const key of ['everViewedFilesCount', 'neverViewedFilesCount', 'authoredFilesCount', 'taggedFilesCount', 'unorganizedFilesCount']) {
      assert.ok(Number.isInteger(ov.libraryHealth[key]) && ov.libraryHealth[key] >= 0)
    }
    for (const key of ['favoriteFilesCount', 'windowFavoritesCount', 'totalLikesCount', 'likedFilesCount', 'windowLikesCount']) {
      assert.ok(Number.isInteger(ov.engagement[key]) && ov.engagement[key] >= 0)
    }
    for (const key of ['windowAddedFilesCount', 'windowAddedSizeBytes']) {
      assert.ok(Number.isInteger(ov.libraryGrowth[key]) && ov.libraryGrowth[key] >= 0)
    }
  }

  assert.ok(overviews['7d'].engagement.windowFavoritesCount < overviews.day.engagement.windowFavoritesCount)
  assert.ok(overviews['7d'].engagement.windowLikesCount < overviews.day.engagement.windowLikesCount)
  assert.ok(overviews['7d'].libraryGrowth.windowAddedFilesCount < overviews.day.libraryGrowth.windowAddedFilesCount)
  assert.ok(overviews['7d'].libraryGrowth.windowAddedSizeBytes < overviews.day.libraryGrowth.windowAddedSizeBytes)
  assert.equal(overviews.all.engagement.windowFavoritesCount, overviews.all.engagement.favoriteFilesCount)
  assert.equal(overviews.all.engagement.windowLikesCount, overviews.all.engagement.totalLikesCount)
  assert.equal(overviews.all.libraryGrowth.windowAddedFilesCount, overviews.all.totalFiles)
  assert.equal(overviews.all.libraryGrowth.windowAddedSizeBytes, overviews.all.totalSizeBytes)

  const topTags = api('/api/v1/stats/top-tags', 'GET', new URLSearchParams({ range: 'all' }))
  assert.equal(topTags.status, 200)
  assert.ok(topTags.body.length > 0)
  for (const item of topTags.body) {
    assert.ok(typeof item.tagId === 'string' && item.tagId.length > 0)
    assert.ok(typeof item.tag === 'string' && item.tag.length > 0)
    assert.ok(item.scope === 'video' || item.scope === 'image')
    assert.ok(Number.isInteger(item.views) && item.views >= 0)
  }
  assert.ok(topTags.body.some(item => item.scope === 'video'))
  assert.ok(topTags.body.some(item => item.scope === 'image'))
})

test('most-viewed 支持 views/seconds 指标、limit 钳制与目录守恒', () => {
  const api = createPreviewApi(now)
  const catalogIds = new Set(createCatalog(now).map(asset => asset.id))

  const def = api('/api/v1/stats/most-viewed', 'GET', new URLSearchParams())
  assert.equal(def.status, 200)
  assert.equal(def.body.length, 20)

  const clampedHigh = api('/api/v1/stats/most-viewed', 'GET', new URLSearchParams({ metric: 'views', limit: '99' }))
  assert.equal(clampedHigh.status, 200)
  assert.equal(clampedHigh.body.length, 50)

  const clampedLow = api('/api/v1/stats/most-viewed', 'GET', new URLSearchParams({ metric: 'views', limit: '0' }))
  assert.equal(clampedLow.status, 200)
  assert.equal(clampedLow.body.length, 20)

  const bySeconds = api('/api/v1/stats/most-viewed', 'GET', new URLSearchParams({ metric: 'seconds', limit: '10' }))
  assert.equal(bySeconds.status, 200)
  assert.equal(bySeconds.body.length, 10)

  for (const list of [def.body, clampedHigh.body, bySeconds.body]) {
    for (let i = 0; i < list.length; i++) {
      const item = list[i]
      assert.ok(catalogIds.has(item.assetId))
      assert.ok(typeof item.fileName === 'string' && item.fileName.length > 0)
      assert.ok(['image', 'video', 'animated_image'].includes(item.mediaType))
      assert.ok(typeof item.thumbUrl === 'string' && item.thumbUrl.length > 0)
      assert.ok(Number.isInteger(item.value) && item.value > 0)
      if (i > 0) {
        const prev = list[i - 1]
        assert.ok(prev.value > item.value || (prev.value === item.value && prev.assetId.localeCompare(item.assetId) < 0))
      }
    }
  }

  assert.notDeepEqual(
    def.body.slice(0, 10).map(item => item.value),
    bySeconds.body.map(item => item.value),
  )
  assert.equal(api('/api/v1/stats/most-viewed', 'GET', new URLSearchParams({ metric: 'invalid' })).status, 400)
})
