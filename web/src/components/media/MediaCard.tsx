/**
 * 媒体卡（首页卡片流 / 相册网格 / 收藏 / 搜索结果共用）。
 *
 * 合并原型 app.js 的 renderCard 与 mediaCardHtml（两者输出结构相同，
 * 移植进 web 前抽共享函数——本组件即合并结果；原型出处历史见 CHANGELOG）。
 * 类名与原型逐字一致（styles/prototype.css 消费），阶段 B 接真实数据时
 * props 增加 assetId 等字段，展示结构保持不变。
 *
 * 搜索结果额外需要「文件名可辨认」：标题固定用完整文件名（作品编号/组图页码
 * 都在文件名里），单行省略避免撑破网格，完整文本经 title/fullTitle 提示。
 * 这两项为可选 props，其他页面保持原两行 clamp 与 cosWork 标题口径。
 */

import { memo, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { usePrefetchAssetDetail } from '@/hooks/use-assets'
import { observeNearViewport } from '@/lib/scroll-preload'

export interface MediaCardProps {
  /** 资产标识（阶段 A mock 传视频 id；阶段 B 换 assetId，用于点击跳详情） */
  id?: string
  cover: string
  title: string
  /** 标题完整文本（原生 title 提示与 aria-label）；缺省=title。搜索结果用于承载完整文件名。 */
  fullTitle?: string
  /** 标题单行省略（缺省两行 clamp）。搜索结果用于让编号/页码在首行即可辨认。 */
  singleLineTitle?: boolean
  /** 时长角标（右下角，仅视频传 m:ss / h:mm:ss；图片/动图不传不渲染） */
  duration?: string
  /** 作者行（第一行，作者名/「名 等N」/出处回退值由调用方经 formatCardUp 组装） */
  up?: string
  /** 日期（次行，浅色） */
  date?: string
  onClick?: () => void
  /** 稳定打开回调（列表热点场景用它替代 onClick）：本组件已 memo 化，只认
   *  浅等 props——onClick 每渲染新建闭包会让 memo 形同虚设；onOpen 由调用方
   *  useCallback 稳定后 id 绑定移进卡片内部，兄弟 state 变化（面板开合/
   *  进度 tick 等）不再引发数百张卡片全量重渲染（2026-09-20 全库审查）。 */
  onOpen?: (id?: string) => void
}

function MediaCardImpl({ id, cover, title, fullTitle, singleLineTitle, duration, up, date, onClick, onOpen }: MediaCardProps) {
  const prefetch = usePrefetchAssetDetail()
  const cardRef = useRef<HTMLDivElement>(null)
  const [preloadCover, setPreloadCover] = useState(() => typeof IntersectionObserver === 'undefined')

  useEffect(() => {
    if (preloadCover) return
    const el = cardRef.current
    if (!el) return
    // 内滚容器 `.content` 下原生 loading="lazy" 提前量会被裁成 0px；
    // 进入滚动容器下方 1600px 提前区后单向切为 eager，滚入视口即刻成图。
    return observeNearViewport(el, () => setPreloadCover(true))
  }, [preloadCover])

  const handleClick = onClick ?? (onOpen ? () => onOpen(id) : undefined)
  const accessibleTitle = fullTitle ?? title
  const handlePointerDown = handleClick && id
    ? (event: ReactPointerEvent<HTMLDivElement>) => prefetch(id, event.pointerType, event.button)
    : undefined
  return (
    <div
      ref={cardRef}
      className="card"
      data-id={id}
      onPointerDown={handlePointerDown}
      onClick={handleClick}
      role={handleClick ? 'button' : undefined}
      tabIndex={handleClick ? 0 : undefined}
      aria-label={handleClick ? accessibleTitle : undefined}
      onKeyDown={event => { if (handleClick && (event.key === 'Enter' || event.key === ' ')) { event.preventDefault(); handleClick() } }}
    >
      <div className="card--cover">
        {/* decoding=async：缩略图解码移出主线程（滚动中大量卡片时避免掉帧） */}
        <img src={cover} alt={accessibleTitle} loading={preloadCover ? 'eager' : 'lazy'} decoding="async" />
        {duration ? <span className="card--duration">{duration}</span> : null}
      </div>
      <div
        className="card--title"
        title={accessibleTitle}
        style={singleLineTitle ? { WebkitLineClamp: 1 } : undefined}
      >
        {title}
      </div>
      {up || date ? (
        <div className="card--meta">
          {up ? <span className="card--up">{up}</span> : null}
          {date ? <span className="card--date">{date}</span> : null}
        </div>
      ) : null}
    </div>
  )
}

/** memo 隔离：大列表（无限滚动数百卡）中任一兄弟 state 变化只重渲染变化源，
 *  卡片按 props 浅等跳过（生效前提=调用方 onOpen/onClick 引用稳定）。 */
export const MediaCard = memo(MediaCardImpl)
