import { useMemo, type MouseEvent } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router'
import { ContentRankGrid } from '@/components/data/ContentRankGrid'
import { RankRowList } from '@/components/data/RankRowList'
import { StatsQueryContent } from '@/components/data/StatsQueryContent'
import { PageHeading } from '@/components/ui/page-heading'
import { useRankings, useStatsTopAuthors, useStatsTopTags } from '@/hooks/use-stats'
import { STATS_SEGMENTS, STATS_RANK_LIMIT } from '@/lib/stats-contract'
import { MAX_PAGE_SIZE } from '@/lib/constants'
import { authorRankRows, tagRankRows } from '@/lib/rank-rows'
import { performAppBack } from '@/lib/navigation-back'
import {
  assetDetail,
  assetDetailNavState,
  buildAssetNavContext,
  DATA_PATH,
  COLLECTION_AUTHOR,
  COLLECTION_TAG,
  RANK_AUTHORS,
  RANK_CONTENT,
  RANK_PAGE_TITLES,
  RANK_TAGS,
  collectionPath,
  tagCollectionPath,
} from '@/lib/route-keys'

type RankKey = typeof RANK_CONTENT | typeof RANK_TAGS | typeof RANK_AUTHORS

const RANK_KEYS: readonly string[] = [RANK_CONTENT, RANK_TAGS, RANK_AUTHORS]

/**
 * 完整榜单页（原型 #page-ranks 移植，阶段 B 已接真实数据）：数据页排行卡「查看全部」
 * 按榜进入，只渲染点进的那一个榜（原型 data-panel 匹配语义），非法 rank 按 content 处理。
 * 沿用入口时间窗口；榜单使用服务端排序与上限，不把有限结果标为全量。
 * F7（2026-09-08）：删内层 .rank-card 的 .rank-head 重复标题（h3 与 page-head h2
 * 双框双标题，用户反馈）——page-head 大标题为唯一标题，内层只留框体（承担列表
 * 布局/底色，保留）+ 口径注 + 列表，节奏对齐集合子页「page-head + 单框内容区」。
 */
export default function RanksPage() {
  const { rank } = useParams()
  const { pathname, search: locationSearch, state: locationState } = useLocation()
  const navigate = useNavigate()
  const key: RankKey = RANK_KEYS.includes(rank ?? '') ? (rank as RankKey) : RANK_CONTENT

  const [search] = useSearchParams()
  const segment = STATS_SEGMENTS.find((item) => item.trends === search.get('range')) ?? STATS_SEGMENTS[3]
  const fallbackDataPath = `${DATA_PATH}?${new URLSearchParams({ range: segment.trends })}`

  const handleBackClick = (event: MouseEvent<HTMLAnchorElement>): void => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return
    event.preventDefault()
    performAppBack({ navigate, pathname, search: locationSearch, state: locationState, fallbackPath: fallbackDataPath })
  }
  const contentRank = useRankings(segment.period, MAX_PAGE_SIZE)
  const tagsQuery = useStatsTopTags(segment.trends, STATS_RANK_LIMIT)
  const authorsQuery = useStatsTopAuthors(segment.trends, STATS_RANK_LIMIT)
  const active = key === RANK_CONTENT ? contentRank : key === RANK_TAGS ? tagsQuery : authorsQuery

  // 标签/作者行加工口径单源在 lib/rank-rows.ts（DOMAIN_RULES 口径）；完整榜单页按协议上限展示
  const contentItems = useMemo(() => contentRank.data ?? [], [contentRank.data])
  const contentNav = useMemo(() => buildAssetNavContext(contentItems), [contentItems])
  const tagRows = useMemo(() => tagRankRows(tagsQuery.data ?? []), [tagsQuery.data])
  const authorRows = useMemo(() => authorRankRows(authorsQuery.data ?? []), [authorsQuery.data])

  return (
    <div className="page personal-workspace data-workspace" id="page-ranks">
      <PageHeading title={RANK_PAGE_TITLES[key]} description={`${segment.label} · ${key === RANK_CONTENT ? `前 ${MAX_PAGE_SIZE}` : `前 ${STATS_RANK_LIMIT}`} 项`} actions={<Link className="workspace-link" to={fallbackDataPath} onClick={handleBackClick}>返回数据</Link>} />
      <StatsQueryContent query={active} label={RANK_PAGE_TITLES[key]}>{key === RANK_CONTENT ? (
        <div className="rank-card">
          <p className="rank-note">按热度</p>
          <ContentRankGrid
            items={contentItems}
            onOpen={(a) => {
              if (!a.id) return
              const state = assetDetailNavState(contentNav, a.id)
              navigate(assetDetail(a.id), state ? { state } : undefined)
            }}
          />
        </div>
      ) : (
        <div className="rank-card">
          <p className="rank-note">按窗口浏览</p>
          <RankRowList
            rows={key === RANK_TAGS ? tagRows : authorRows}
            onSelectRow={(row) =>
              navigate(
                key === RANK_TAGS
                  ? row.id
                    ? tagCollectionPath(row.id, row.name)
                    : collectionPath(COLLECTION_TAG, row.name)
                  : collectionPath(COLLECTION_AUTHOR, row.name),
              )
            }
          />
        </div>
      )}</StatsQueryContent>
    </div>
  )
}
