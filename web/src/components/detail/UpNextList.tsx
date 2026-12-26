import { useLayoutEffect, useRef, useState, type MouseEvent } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { Shuffle } from 'lucide-react'
import type { AssetSummary } from '@/api/generated'
import { usePrefetchAssetDetail, useUpNextList, type MediaType } from '@/hooks/use-assets'
import { formatDuration } from '@/lib/format'
import { resolveUpNextNavigation } from '@/lib/navigation-back'
import { assetDetailWithSearch, readBackdropKey, type OverlayDetailState } from '@/lib/route-keys'
import { QueryNotice } from '@/components/ui/query-notice'

/**
 * 详情页「接下来播放」推荐栏（B站式右栏下部）：同类型推荐流（推荐算法 +
 * mediaType 收窄；协议无相似推荐参数，用户拍板口径），排除当前资产，
 * 换一批 = 换 seed 重取（同 seed 可复现，DOMAIN_RULES §1.1 禁纯随机）。
 * 行式列表 = 小缩略图（16:9 + 视频时长角标）+ 两行标题 + 作者副行，
 * 字段映射与列表卡 assetToCard 同口径（标题 cosWork 优先）。
 */
export function UpNextList({
  assetId,
  mediaType,
  cosWork,
}: {
  assetId: string
  mediaType?: MediaType
  cosWork?: string | null
}) {
  const [seed, setSeed] = useState(0)
  const listRef = useRef<HTMLDivElement>(null)
  const prefetch = usePrefetchAssetDetail()
  const navigate = useNavigate()
  // P1（E1 返工）：行跳转原样携带当前查询串（?tab/?period）——叠加组导航
  // 统一走 assetDetailWithSearch，否则详情→详情丢查询串，底衬 HomePage 翻回
  // recommend、CosRecommendTab 卸载（换一批 seed 丢失），返回时流已重置
  const { search, state: locationState } = useLocation()
  // F5 底衬透传：行的详情→详情换件要延续当前详情的底衬归属（相册进的详情
  // 换件后返回仍回相册，否则布局按缺省 home 重挂底衬）。null = home 链入口
  // 未携带该字段 → 不写，state 与 E1 现状逐字节一致（零回归）
  const backdrop = readBackdropKey(locationState)
  const { data, isFetching, isPending, isError, refetch } = useUpNextList({
    mediaType,
    // COS 资产的推荐流同区收窄（与首页 cos tab 同参数语义）
    cosOnly: !!cosWork,
    seed,
  })
  // 换批/换资产时立即中止键盘 End/Home 在途平滑滚动，并在新批次渲染及下一帧双保险归顶；
  // 避免拉取中列表暂缩为空导致 isFetching=false 时 scrollTo(0) 成为 0→0 no-op、随后被
  // Chromium 合成线程残余平滑滚动帧覆盖回底端。
  useLayoutEffect(() => {
    const el = listRef.current
    if (!el) return
    el.scrollTo({ top: 0, behavior: 'instant' })
    if (isFetching) return
    const raf = window.requestAnimationFrame(() => {
      listRef.current?.scrollTo({ top: 0, behavior: 'instant' })
    })
    return () => window.cancelAnimationFrame(raf)
  }, [assetId, seed, data, isFetching])
  // 类型谓词收窄 id：协议 AssetSummary.id 可空，但本列表行必须有 id 才可跳详情
  const items = (data ?? []).filter((a): a is AssetSummary & { id: string } => !!a.id && a.id !== assetId)
  // E5 批次导航快照：本列表（排除当前资产后）的 id 序即流快照，行下标即所点
  // 位置，经 location.state 交详情页渲染上一件/下一件；AssetSummary 无 origUrl
  // 字段故不传 origUrls（邻项不预载，切换走详情接口 origUrl——拍板允许）
  const navIds = items.map((a) => a.id)

  return (
    <div className="rank-card upnext-card">
      <div className="upnext-head">
        <h3>接下来播放</h3>
        <button
          className="shuffle-btn"
          onClick={() => {
            listRef.current?.scrollTo({ top: 0, behavior: 'instant' })
            setSeed(Date.now())
          }}
          disabled={isFetching}
        >
          <Shuffle size={13} className={isFetching ? 'spin' : undefined} />
          换一批
        </button>
      </div>
      {isError && <QueryNotice message="推荐读取失败" retained={items.length > 0} busy={isFetching} onRetry={() => { void refetch() }} />}
      <div key={`${assetId}:${seed}`} className="upnext-list" ref={listRef} tabIndex={0} role="region" aria-label="接下来播放列表" aria-busy={isFetching}>
        {items.map((a, i) => {
          const targetTo = assetDetailWithSearch(a.id, search)
          const linkState: OverlayDetailState = { ids: navIds, index: i, ...(backdrop ? { backdrop } : {}) }
          const onRowClick = (event: MouseEvent<HTMLAnchorElement>): void => {
            if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return
            const action = resolveUpNextNavigation(targetTo)
            if (action.kind === 'pop') {
              event.preventDefault()
              navigate(action.delta)
            } else if (action.kind === 'replace') {
              event.preventDefault()
              navigate(targetTo, { state: linkState, replace: true })
            }
          }
          return (
            <Link
              className="upnext-row"
              key={a.id}
              to={targetTo}
              state={linkState}
              onClick={onRowClick}
              onPointerDown={(event) => prefetch(a.id, event.pointerType, event.button)}
            >
              <span className="upnext-thumb">
                {a.thumbUrl ? <img src={a.thumbUrl} alt={a.fileName ?? ''} loading="lazy" /> : null}
                {a.mediaType === 'video' && a.durationMs ? (
                  <i className="upnext-dur">{formatDuration(a.durationMs)}</i>
                ) : null}
              </span>
              <span className="upnext-info">
                <span className="upnext-title" title={a.cosWork ?? a.fileName}>{a.cosWork ?? a.fileName}</span>
                <span className="upnext-up">{a.authorNames?.[0] ?? a.source ?? ''}</span>
              </span>
            </Link>
          )
        })}
        {items.length === 0 && !isError ? <p className="grid-empty">{isPending ? '推荐加载中…' : '暂无推荐'}</p> : null}
      </div>
    </div>
  )
}
