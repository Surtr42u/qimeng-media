import { useMemo, useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import {
  Activity,
  Clock3,
  Database,
  Eye,
  Flame,
  FolderOpen,
  Heart,
  History,
  Play,
  Repeat2,
  ShieldCheck,
  Tags,
  Users,
} from 'lucide-react'
import { ReviewMetrics } from '@/components/data/BrowsingReviewContent'
import { DonutCard } from '@/components/data/DonutCard'
import { RankRowList } from '@/components/data/RankRowList'
import { StatsQueryContent } from '@/components/data/StatsQueryContent'
import { TrendChart } from '@/components/data/TrendChart'
import { PageHeading } from '@/components/ui/page-heading'
import { QueryNotice } from '@/components/ui/query-notice'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { useBrowsingReview } from '@/hooks/use-browsing-review'
import { useDataDashboard } from '@/hooks/use-data-dashboard'
import type { MostViewedMetric } from '@/hooks/use-stats'
import { LOCALE_ZH } from '@/lib/constants'
import { formatBytes, formatDurationSeconds } from '@/lib/format'
import {
  AUTHORS_PATH,
  BROWSING_REVIEW_PATH,
  COLLECTION_AUTHOR,
  COLLECTION_TAG,
  MAINTENANCE_FILES_PATH,
  RANK_AUTHORS,
  RANK_TAGS,
  assetDetail,
  assetDetailNavState,
  buildAssetNavContext,
  collectionPath,
  rankPath,
  tagCollectionPath,
} from '@/lib/route-keys'
import { STATS_RANK_LIMIT, STATS_SEGMENTS, statsReadMessage } from '@/lib/stats-contract'
import {
  computeCoveragePercent,
  computePeriodDelta,
  mediaTypeShortLabel,
  type DonutDimension,
  type InventoryDimension,
  type InventoryMetric,
  type TagScopeFilter,
  type TrendViewMode,
} from '@/lib/stats-dashboard'

const METRIC_ICONS: Record<string, typeof Eye> = { views: Eye, plays: Play, time: Clock3, average: Repeat2 }

const RANGE_OPTIONS = STATS_SEGMENTS.map(segment => ({ value: segment.trends, label: segment.label }))

const TREND_MODE_OPTIONS: ReadonlyArray<{ value: TrendViewMode; label: string }> = [
  { value: 'activity', label: '浏览与播放' },
  { value: 'type', label: '按类型' },
  { value: 'source', label: '常规 / COS' },
  { value: 'seconds', label: '停留时长' },
]

const INVENTORY_DIM_OPTIONS: ReadonlyArray<{ value: InventoryDimension; label: string }> = [
  { value: 'type', label: '按类型' },
  { value: 'source', label: '按来源' },
]

const INVENTORY_METRIC_OPTIONS: ReadonlyArray<{ value: InventoryMetric; label: string }> = [
  { value: 'count', label: '按数量' },
  { value: 'bytes', label: '按空间' },
]

const DONUT_DIM_OPTIONS: ReadonlyArray<{ value: DonutDimension; label: string }> = [
  { value: 'type', label: '按类型' },
  { value: 'source', label: '按来源' },
]

const MOST_VIEWED_OPTIONS: ReadonlyArray<{ value: MostViewedMetric; label: string }> = [
  { value: 'views', label: '按次数' },
  { value: 'seconds', label: '按时长' },
]

const TAG_SCOPE_OPTIONS: ReadonlyArray<{ value: TagScopeFilter; label: string }> = [
  { value: 'all', label: '全部' },
  { value: 'video', label: '视频' },
  { value: 'image', label: '图集' },
]

function CoverageMeter({ label, count, total, note }: { label: string; count: number; total: number; note: string }) {
  const pct = computeCoveragePercent(count, total)
  return (
    <div className="data-health-row">
      <div className="data-health-head">
        <span>{label}</span>
        <strong>{pct.toFixed(1)}%</strong>
      </div>
      <div className="data-health-bar" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Number(pct.toFixed(1))}>
        <i style={{ width: `${pct}%` }} />
      </div>
      <small>{note}</small>
    </div>
  )
}

/** 窗口活动与当前库存明确分区；任何板块失败均不遮住其余内容。 */
export default function DataPage() {
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const current = STATS_SEGMENTS.find(segment => segment.trends === params.get('range')) ?? STATS_SEGMENTS[0]
  const [trendMode, setTrendMode] = useState<TrendViewMode>('activity')
  const [inventoryDim, setInventoryDim] = useState<InventoryDimension>('type')
  const [inventoryMetric, setInventoryMetric] = useState<InventoryMetric>('count')
  const [donutDim, setDonutDim] = useState<DonutDimension>('type')
  const [mostViewedMetric, setMostViewedMetric] = useState<MostViewedMetric>('views')
  const [tagScope, setTagScope] = useState<TagScopeFilter>('all')

  const data = useDataDashboard(current, {
    inventoryDim,
    inventoryMetric,
    donutDim,
    tagScope,
    mostViewedMetric,
  })
  const { overviewQuery, overview, trendQuery, tagQuery, authorQuery, mostViewedQuery, authorsQuery } = data
  const reviewQuery = useBrowsingReview(current.trends)
  const viewsDelta = computePeriodDelta(reviewQuery.data)
  const selectRange = (range: string) => setParams(previous => {
    const next = new URLSearchParams(previous)
    next.set('range', range)
    return next
  }, { replace: true })

  const mostViewedItems = useMemo(() => mostViewedQuery.data ?? [], [mostViewedQuery.data])
  const mostViewedNav = useMemo(
    () => buildAssetNavContext(mostViewedItems.map(item => ({ id: item.assetId }))),
    [mostViewedItems],
  )
  const health = overview?.libraryHealth
  const engagement = overview?.engagement
  const growth = overview?.libraryGrowth
  const healthTotal = health
    ? Math.max(overview?.totalFiles ?? 0, health.everViewedFilesCount + health.neverViewedFilesCount)
    : 0

  return <div className="page personal-workspace data-workspace" id="page-data">
    <PageHeading
      title="数据"
      description="浏览习惯、内容热度与媒体库概况"
      actions={<Link className="workspace-link" to={MAINTENANCE_FILES_PATH}><FolderOpen aria-hidden="true" />数据管理</Link>}
    />
    <div className="data-window-bar">
      <SegmentedControl
        size="sm"
        role="group"
        ariaLabel="统计时段"
        value={current.trends}
        onChange={selectRange}
        options={RANGE_OPTIONS}
      />
      <span>{current.note}</span>
    </div>
    {overviewQuery.isError && (
      <QueryNotice
        message={statsReadMessage(overviewQuery.error, '统计概览')}
        retained={!!overview}
        busy={overviewQuery.isFetching}
        onRetry={() => { void overviewQuery.refetch() }}
      />
    )}
    <div className="data-metrics" role="group" aria-label="所选时段指标">
      {data.metrics.map(metric => {
        const Icon = METRIC_ICONS[metric.key] ?? Activity
        return (
          <section className={`metric-card data-metric data-metric--${metric.key}`} key={metric.key}>
            <div className="data-metric-label">
              <Icon aria-hidden="true" />
              <span>{metric.label}</span>
              {metric.key === 'views' && overview && viewsDelta ? (
                <em className={`data-delta-badge is-${viewsDelta.tone}`}>{viewsDelta.label}</em>
              ) : null}
            </div>
            <strong>{metric.value}</strong>
            <small>{metric.note}</small>
          </section>
        )
      })}
    </div>
    <div className="data-primary-grid">
      <section className="chart-card data-trend-panel" aria-label="浏览与播放趋势">
        <div className="workspace-card-head data-card-head-wrap">
          <h3><Activity aria-hidden="true" />浏览与播放趋势</h3>
          <SegmentedControl
            size="sm"
            role="group"
            ariaLabel="趋势图视角"
            value={trendMode}
            onChange={setTrendMode}
            options={TREND_MODE_OPTIONS}
          />
        </div>
        <p className="rank-note">浏览和播放分别统计 · {current.note}</p>
        {overview && (
          <div className="data-coverage">
            <span>看过 <b>{overview.viewedFilesCount.toLocaleString(LOCALE_ZH)}</b> 个文件</span>
            <span>涉及 <b>{overview.viewedAuthorsCount.toLocaleString(LOCALE_ZH)}</b> 位作者</span>
            <span><b>{overview.viewedTagsCount.toLocaleString(LOCALE_ZH)}</b> 个标签</span>
          </div>
        )}
        <StatsQueryContent query={trendQuery} label="浏览趋势">
          {data.trendAllZero
            ? <p className="workspace-empty-note">暂无趋势数据</p>
            : <TrendChart buckets={trendQuery.data ?? []} mode={trendMode} />}
        </StatsQueryContent>
      </section>
      <section className="chart-card data-inventory-panel" aria-label="媒体库概况">
        <div className="workspace-card-head">
          <h3><Database aria-hidden="true" />媒体库概况</h3>
          <span>当前库存</span>
        </div>
        <p className="rank-note">不随上方统计时段改变</p>
        <dl className="data-inventory-metrics">
          <div><dt>总文件</dt><dd>{data.inventoryFiles}</dd></div>
          <div><dt>总容量</dt><dd>{data.inventoryBytes}</dd></div>
        </dl>
        <div className="data-inventory-controls">
          <SegmentedControl
            size="sm"
            role="group"
            ariaLabel="库存分布维度"
            value={inventoryDim}
            onChange={setInventoryDim}
            options={INVENTORY_DIM_OPTIONS}
          />
          <SegmentedControl
            size="sm"
            role="group"
            ariaLabel="库存度量方式"
            value={inventoryMetric}
            onChange={setInventoryMetric}
            options={INVENTORY_METRIC_OPTIONS}
          />
        </div>
        {data.inventorySlices && data.inventorySlices.length > 0 ? (
          <>
            <div className="data-type-bar" aria-hidden="true">
              {data.inventorySlices.map(slice => <i key={slice.name} className={slice.dot} style={{ width: `${slice.pct}%` }} />)}
            </div>
            <ul className="legend data-inventory-types">
              {data.inventorySlices.map(slice => (
                <li key={slice.name}>
                  <i className={`dot ${slice.dot}`} />
                  <span>{slice.name}</span>
                  <b>{slice.value}</b>
                  <small>{slice.pct.toFixed(1)}%</small>
                </li>
              ))}
            </ul>
          </>
        ) : (
          <p className="rank-note">
            {overviewQuery.isPending
              ? '正在读取库存…'
              : overview?.totalFiles === 0
                ? '暂无库存文件'
                : data.inventorySlices === null && overview
                  ? (inventoryMetric === 'bytes' ? '按空间分布需新版服务端' : '来源分布需新版服务端')
                  : '分类信息暂不可用'}
          </p>
        )}
      </section>
    </div>
    <div className="data-secondary-grid">
      <section className="rank-card data-content-panel" aria-label="浏览回顾">
        <div className="workspace-card-head">
          <h3><History aria-hidden="true" />浏览回顾</h3>
          <Link to={`${BROWSING_REVIEW_PATH}?range=${current.trends}`}>查看回顾</Link>
        </div>
        <p className="rank-note">探索与回访 · 兴趣变化 · 浏览习惯</p>
        <StatsQueryContent query={reviewQuery} label="浏览回顾">
          {reviewQuery.data && <ReviewMetrics review={reviewQuery.data} />}
        </StatsQueryContent>
      </section>
      {overview || overviewQuery.isPending ? (
        <DonutCard
          title="浏览量占比"
          sub={`${donutDim === 'source' ? '按来源' : '按类型'}的浏览次数 · ${current.label}`}
          slices={data.viewSlices}
          loading={overviewQuery.isPending}
          emptyText="此窗口暂无浏览记录"
          centerValue={overview?.windowTotals.viewCount.toLocaleString(LOCALE_ZH)}
          centerLabel="浏览次数"
          actions={
            <SegmentedControl
              size="sm"
              role="group"
              ariaLabel="浏览量占比维度"
              value={donutDim}
              onChange={setDonutDim}
              options={DONUT_DIM_OPTIONS}
            />
          }
        />
      ) : (
        <section className="donut-card">
          <h3>浏览量占比</h3>
          <p className="rank-note">统计概览尚不可用，恢复读取后显示。</p>
        </section>
      )}
    </div>
    <div className="data-insights-grid">
      <section className="chart-card data-health-panel" aria-label="库健康与整理度">
        <div className="workspace-card-head">
          <h3><ShieldCheck aria-hidden="true" />库健康与整理度</h3>
          <Link to={MAINTENANCE_FILES_PATH}>前往数据管理</Link>
        </div>
        <p className="rank-note">当前现存库存静态口径 · 帮助发现未看与待整理内容</p>
        {health ? (
          <div className="data-health-body">
            <CoverageMeter
              label="历史已看率"
              count={health.everViewedFilesCount}
              total={healthTotal}
              note={`已看 ${health.everViewedFilesCount.toLocaleString(LOCALE_ZH)} · 未看吃灰 ${health.neverViewedFilesCount.toLocaleString(LOCALE_ZH)}`}
            />
            <CoverageMeter
              label="作者覆盖率"
              count={health.authoredFilesCount}
              total={healthTotal}
              note={`已关联作者 ${health.authoredFilesCount.toLocaleString(LOCALE_ZH)} / ${healthTotal.toLocaleString(LOCALE_ZH)}`}
            />
            <CoverageMeter
              label="标签覆盖率"
              count={health.taggedFilesCount}
              total={healthTotal}
              note={`已打标签 ${health.taggedFilesCount.toLocaleString(LOCALE_ZH)} / ${healthTotal.toLocaleString(LOCALE_ZH)}`}
            />
            <div className="data-unorganized-box">
              <span>待整理文件（无作者且无标签）</span>
              <strong>{health.unorganizedFilesCount.toLocaleString(LOCALE_ZH)}</strong>
            </div>
          </div>
        ) : (
          <p className="rank-note">{overviewQuery.isPending ? '正在读取库健康指标…' : '当前服务端未返回库健康指标，升级后显示'}</p>
        )}
      </section>
      <section className="chart-card data-engagement-panel" aria-label="互动与入库增长">
        <div className="workspace-card-head">
          <h3><Heart aria-hidden="true" />互动与入库增长</h3>
          <span>{current.label}</span>
        </div>
        <p className="rank-note">收藏与点赞兼含全量及窗口增量 · 入库按创建时间统计</p>
        {engagement || growth ? (
          <div className="data-engagement-grid">
            <div className="data-engagement-tile">
              <span>收藏总数</span>
              <strong>{engagement ? engagement.favoriteFilesCount.toLocaleString(LOCALE_ZH) : '—'}</strong>
              <small>
                {engagement
                  ? current.trends === 'all'
                    ? '全部现存收藏'
                    : `本窗口 +${engagement.windowFavoritesCount.toLocaleString(LOCALE_ZH)}`
                  : '待服务端返回'}
              </small>
            </div>
            <div className="data-engagement-tile">
              <span>累计点赞</span>
              <strong>{engagement ? engagement.totalLikesCount.toLocaleString(LOCALE_ZH) : '—'}</strong>
              <small>
                {engagement
                  ? `获赞 ${engagement.likedFilesCount.toLocaleString(LOCALE_ZH)} 件${current.trends === 'all' ? '' : ` · 本窗口 +${engagement.windowLikesCount.toLocaleString(LOCALE_ZH)}`}`
                  : '待服务端返回'}
              </small>
            </div>
            <div className="data-engagement-tile is-wide">
              <span>{current.trends === 'all' ? '累计入库规模' : '本窗口新入库'}</span>
              <strong>{growth ? `${growth.windowAddedFilesCount.toLocaleString(LOCALE_ZH)} 个文件` : '—'}</strong>
              <small>{growth ? `新增占用容量 ${formatBytes(growth.windowAddedSizeBytes)}` : '待服务端返回'}</small>
            </div>
          </div>
        ) : (
          <p className="rank-note">{overviewQuery.isPending ? '正在读取互动与增长…' : '当前服务端未返回互动与增长指标，升级后显示'}</p>
        )}
      </section>
    </div>
    <section className="rank-card data-most-viewed-card" aria-label="常看作品">
      <div className="workspace-card-head data-card-head-wrap">
        <h3><Flame aria-hidden="true" />常看作品</h3>
        <SegmentedControl
          size="sm"
          role="group"
          ariaLabel="常看作品指标"
          value={mostViewedMetric}
          onChange={setMostViewedMetric}
          options={MOST_VIEWED_OPTIONS}
        />
      </div>
      <p className="rank-note">Top 5 · {mostViewedMetric === 'seconds' ? '有效停留时长' : '窗口浏览次数'}</p>
      <StatsQueryContent query={mostViewedQuery} label="常看作品">
        {mostViewedItems.length === 0 ? (
          <p className="workspace-empty-note">当前窗口暂无常看作品记录</p>
        ) : (
          <div className="data-most-viewed-list">
            {mostViewedItems.map((item, idx) => (
              <button
                key={item.assetId}
                type="button"
                className="data-most-viewed-item"
                onClick={() => {
                  const state = assetDetailNavState(mostViewedNav, item.assetId)
                  navigate(assetDetail(item.assetId), state ? { state } : undefined)
                }}
              >
                <span className="data-most-viewed-rank">{idx + 1}</span>
                <div className="data-most-viewed-thumb">
                  {item.thumbUrl ? <img src={item.thumbUrl} alt="" loading="lazy" decoding="async" /> : null}
                  <em className={`data-type-badge is-${item.mediaType}`}>{mediaTypeShortLabel(item.mediaType)}</em>
                </div>
                <span className="data-most-viewed-name">{item.fileName}</span>
                <strong className="data-most-viewed-val">
                  {mostViewedMetric === 'seconds'
                    ? formatDurationSeconds(item.value)
                    : `${item.value.toLocaleString(LOCALE_ZH)} 次`}
                </strong>
              </button>
            ))}
          </div>
        )}
      </StatsQueryContent>
    </section>
    <div className="data-rank-grid">
      <section className="rank-card" aria-label="标签榜">
        <div className="workspace-card-head">
          <h3><Tags aria-hidden="true" />标签榜</h3>
          <Link to={rankPath(RANK_TAGS, current.trends)}>查看全部</Link>
        </div>
        <div className="data-tag-rank-meta">
          <p className="rank-note">
            {tagScope === 'all'
              ? 'Top 5 · 窗口浏览次数'
              : `前 ${STATS_RANK_LIMIT} 榜筛选 · 最多 5 项`}
          </p>
          <SegmentedControl
            size="sm"
            role="group"
            ariaLabel="标签榜作用域"
            value={tagScope}
            onChange={setTagScope}
            options={TAG_SCOPE_OPTIONS}
          />
        </div>
        <StatsQueryContent query={tagQuery} label="标签榜">
          {tagScope !== 'all' && data.tagRows.length === 0 && (tagQuery.data?.length ?? 0) > 0
            ? <p className="workspace-empty-note">当前前 {STATS_RANK_LIMIT} 榜单暂无{tagScope === 'video' ? '视频' : '图集'}标签</p>
            : (
              <RankRowList
                rows={data.tagRows}
                onSelectRow={row => navigate(row.id ? tagCollectionPath(row.id, row.name) : collectionPath(COLLECTION_TAG, row.name))}
              />
            )}
        </StatsQueryContent>
      </section>
      <section className="rank-card" aria-label="作者榜">
        <div className="workspace-card-head">
          <h3><Users aria-hidden="true" />作者榜</h3>
          <Link to={rankPath(RANK_AUTHORS, current.trends)}>查看全部</Link>
        </div>
        <p className="rank-note">Top 5 · 窗口浏览次数</p>
        <StatsQueryContent query={authorQuery} label="作者榜">
          <RankRowList rows={data.authorRows} onSelect={name => navigate(collectionPath(COLLECTION_AUTHOR, name))} />
        </StatsQueryContent>
      </section>
      <section className="rank-card" aria-label="作者总览">
        <div className="workspace-card-head">
          <h3><Users aria-hidden="true" />作者总览</h3>
          <Link to={AUTHORS_PATH}>管理作者</Link>
        </div>
        <p className="rank-note">{authorsQuery.data ? `${authorsQuery.data.length} 位作者 · 已关注 ${data.followedCount}` : '作者管理预览'}</p>
        <StatsQueryContent query={authorsQuery} label="作者总览">
          <RankRowList rows={data.authorOverviewRows} onSelect={name => navigate(collectionPath(COLLECTION_AUTHOR, name))} />
        </StatsQueryContent>
      </section>
    </div>
  </div>
}
