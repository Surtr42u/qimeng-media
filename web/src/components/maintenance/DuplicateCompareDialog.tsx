/**
 * 重复/相似组内并排对比弹层（BL-DUP-2）：
 * - 接入统一 LIFO 关闭栈（useOverlayDismiss），不私自监听 Escape；
 * - 同指纹组（fetchDetail=true）懒读两份详情以补齐缩略图/原图入口与宽高；
 * - 相似图组（fetchDetail=false）直接消费服务端签名 thumbUrl 与宽高，严守 D-13 不发冗余详情请求。
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Link, useLocation } from 'react-router'
import { ExternalLink, Film, Heart, Image as ImageIcon, Subtitles, X } from 'lucide-react'
import { useAssetDetail } from '@/hooks/use-assets'
import { useOverlayDismiss } from '@/hooks/use-overlay-dismiss'
import { blockWindowMaximize } from '@/lib/desktop-window'
import {
  DUPLICATE_KIND_LABELS,
  DUPLICATE_MEDIA_TYPE_LABELS,
  formatBrowseDuration,
  formatDuplicateTimestamp,
  shortSha256,
  type DuplicateCompareItem,
} from '@/lib/duplicates'
import { formatBytes, formatCount } from '@/lib/format'
import {
  MAINTENANCE_DUPLICATES_PATH,
  assetDetailNavState,
  assetDetailWithSearch,
  buildAssetNavContext,
  type OverlayDetailState,
} from '@/lib/route-keys'
import { formatResolution } from '@/lib/similar-duplicates'

interface ComparePaneProps {
  sideLabel: string
  items: DuplicateCompareItem[]
  selectedIndex: number
  fetchDetail: boolean
  navState?: OverlayDetailState
  onSelectIndex: (index: number) => void
  onOpenDetail: () => void
}

function ComparePane({
  sideLabel,
  items,
  selectedIndex,
  fetchDetail,
  navState,
  onSelectIndex,
  onOpenDetail,
}: ComparePaneProps) {
  const { search } = useLocation()
  const item = items[selectedIndex]
  const detail = useAssetDetail(fetchDetail && item ? item.assetId : undefined)
  const [failedUrl, setFailedUrl] = useState<string | null>(null)

  if (!item) return null

  const thumbUrl = fetchDetail ? (detail.data?.thumbUrl ?? null) : (item.thumbUrl ?? null)
  const origUrl = fetchDetail ? (detail.data?.origUrl ?? null) : null
  const width = fetchDetail ? (detail.data?.width ?? item.width) : item.width
  const height = fetchDetail ? (detail.data?.height ?? item.height) : item.height
  const showThumb = Boolean(thumbUrl) && failedUrl !== thumbUrl
  const detailHref = assetDetailWithSearch(item.assetId, search)
  const sha = item.contentSha256?.trim() ?? ''

  return (
    <article className="dup-compare-pane" aria-label={`${sideLabel}：${item.fileName}`}>
      <div className="dup-compare-pane-head">
        <span className="dup-compare-side-tag">{sideLabel}</span>
        {items.length > 2 ? (
          <select
            className="dup-compare-select"
            aria-label={`选择${sideLabel}对比文件`}
            value={selectedIndex}
            onChange={(event) => onSelectIndex(Number(event.target.value))}
          >
            {items.map((candidate, idx) => (
              <option key={candidate.assetId} value={idx}>
                {idx + 1}. {candidate.fileName}
              </option>
            ))}
          </select>
        ) : (
          <span className="dup-compare-file-label" title={item.fileName}>
            {item.fileName}
          </span>
        )}
      </div>

      <div className="dup-compare-stage">
        {showThumb && thumbUrl ? (
          <img
            src={thumbUrl}
            alt={item.fileName}
            loading="eager"
            decoding="async"
            onError={() => setFailedUrl(thumbUrl)}
          />
        ) : (
          <span className="dup-thumb-placeholder" aria-hidden="true">
            {item.mediaType === 'video' ? <Film /> : <ImageIcon />}
          </span>
        )}
      </div>

      <div className="dup-compare-actions">
        <Link className="pill dup-similar-action" to={detailHref} state={navState} onClick={onOpenDetail}>
          打开详情 / 连看
          <ExternalLink aria-hidden="true" />
        </Link>
        {origUrl && item.mediaType !== 'video' && (
          <a
            className="pill dup-similar-action"
            href={origUrl}
            target="_blank"
            rel="noreferrer"
          >
            原图直链
            <ExternalLink aria-hidden="true" />
          </a>
        )}
      </div>

      <div className="dup-compare-badges">
        {item.badgeLabel && (
          <span className="dup-role-badge dup-role-badge--keep">{item.badgeLabel}</span>
        )}
        <span className={`dup-kind-badge dup-kind-badge--${item.libraryKind}`}>
          {item.libraryName} · {DUPLICATE_KIND_LABELS[item.libraryKind]}
        </span>
        <span className="dup-meta-chip">{DUPLICATE_MEDIA_TYPE_LABELS[item.mediaType]}</span>
      </div>

      <dl className="dup-compare-meta">
        <div>
          <dt>文件名</dt>
          <dd title={item.fileName}>{item.fileName}</dd>
        </div>
        <div>
          <dt>路径</dt>
          <dd title={item.relPath}>{item.relPath}</dd>
        </div>
        <div>
          <dt>分辨率 / 大小</dt>
          <dd>
            {formatResolution(width, height)} · {formatBytes(item.sizeBytes)}
          </dd>
        </div>
        <div>
          <dt>修改时间</dt>
          <dd>{formatDuplicateTimestamp(item.mtime)}</dd>
        </div>
        {sha && (
          <div>
            <dt>SHA-256</dt>
            <dd>
              <code className="dup-sha-inline" title={sha}>{shortSha256(sha)}</code>
            </dd>
          </div>
        )}
        <div>
          <dt>互动与关联</dt>
          <dd className="dup-compare-stats">
            <span>{formatCount(item.tagCount)} 标签</span>
            <span>作者 {item.authorNames.length > 0 ? item.authorNames.join('、') : '未关联'}</span>
            <span>{formatCount(item.likeCount)} 赞</span>
            {item.favorited && (
              <span className="dup-fav-chip">
                <Heart aria-hidden="true" /> 已收藏
              </span>
            )}
            <span>{formatCount(item.viewCount)} 浏览</span>
            <span>{formatCount(item.playCount)} 播放</span>
            {item.browseSeconds > 0 && <span>停留 {formatBrowseDuration(item.browseSeconds)}</span>}
          </dd>
        </div>
        <div>
          <dt>外挂字幕</dt>
          <dd className="dup-item-subtitles">
            <span className="dup-sub-label">
              <Subtitles aria-hidden="true" />
              {item.subtitleCount > 0 ? `${item.subtitleCount} 轨` : '无'}
            </span>
            {item.subtitleLanguages.map((lang, idx) => (
              <span className="dup-meta-chip" key={`${lang}-${idx}`}>{lang}</span>
            ))}
          </dd>
        </div>
      </dl>
    </article>
  )
}

export function DuplicateCompareDialog({
  open,
  title,
  items,
  fetchDetail,
  onClose,
}: {
  open: boolean
  title: string
  items: DuplicateCompareItem[]
  fetchDetail: boolean
  onClose: () => void
}) {
  const active = open && items.length >= 2
  const itemsKey = items.map((item) => item.assetId).join('|')
  const [selection, setSelection] = useState<{
    key: string
    open: boolean
    left: number
    right: number
  }>({
    key: itemsKey,
    open,
    left: 0,
    right: 1,
  })
  // 切换分组或开关状态时立即复位左右下标，避免从 3+ 项组切到 2 项组后锁死同一文件
  if (selection.open !== open || selection.key !== itemsKey) {
    setSelection({ key: itemsKey, open, left: 0, right: 1 })
  }
  const closeBtnRef = useRef<HTMLButtonElement>(null)

  useOverlayDismiss(active, () => {
    blockWindowMaximize()
    onClose()
    return true
  })

  useEffect(() => {
    if (!active) return
    const prev = document.activeElement
    closeBtnRef.current?.focus({ preventScroll: true })
    return () => {
      if (prev instanceof HTMLElement) prev.focus({ preventScroll: true })
    }
  }, [active])

  const navContext = useMemo(
    () => buildAssetNavContext(items.map((item) => ({ id: item.assetId }))),
    [items],
  )

  if (!active) return null

  const rawLeft = selection.open === open && selection.key === itemsKey ? selection.left : 0
  const rawRight = selection.open === open && selection.key === itemsKey ? selection.right : 1
  const maxIndex = Math.max(0, items.length - 1)
  const clampedLeft = Math.min(Math.max(0, rawLeft), maxIndex)
  const clampedRight = Math.min(Math.max(0, rawRight), maxIndex)
  const sameItem = clampedLeft === clampedRight && items.length >= 2
  const safeLeft = sameItem ? 0 : clampedLeft
  const safeRight = sameItem ? 1 : clampedRight
  const leftItem = items[safeLeft]
  const rightItem = items[safeRight]

  return createPortal(
    <div
      className="confirm-overlay"
      onClick={(event) => {
        if (event.target === event.currentTarget) {
          blockWindowMaximize()
          onClose()
        }
      }}
    >
      <div
        className="detail-dialog dup-compare-dialog"
        role="dialog"
        aria-modal="true"
        aria-label={title}
      >
        <header className="dup-compare-header">
          <div>
            <h3 className="detail-dialog-title">{title}</h3>
            <p className="detail-dialog-desc">
              共 {items.length} 项候选 · 支持并排核对画质与关联，或打开详情页连续翻看（Esc 关闭）
            </p>
          </div>
          <button
            ref={closeBtnRef}
            type="button"
            className="pill dup-compare-close"
            data-no-maximize="true"
            onClick={() => {
              blockWindowMaximize()
              onClose()
            }}
            aria-label="关闭并排对比"
          >
            <X size={16} aria-hidden="true" />
            关闭
          </button>
        </header>

        <div className="dup-compare-grid">
          <ComparePane
            key={`left:${leftItem.assetId}`}
            sideLabel="左侧"
            items={items}
            selectedIndex={safeLeft}
            fetchDetail={fetchDetail}
            navState={assetDetailNavState(navContext, leftItem.assetId, MAINTENANCE_DUPLICATES_PATH)}
            onSelectIndex={(index) =>
              setSelection({ key: itemsKey, open, left: index, right: safeRight })
            }
            onOpenDetail={onClose}
          />
          <ComparePane
            key={`right:${rightItem.assetId}`}
            sideLabel="右侧"
            items={items}
            selectedIndex={safeRight}
            fetchDetail={fetchDetail}
            navState={assetDetailNavState(navContext, rightItem.assetId, MAINTENANCE_DUPLICATES_PATH)}
            onSelectIndex={(index) =>
              setSelection({ key: itemsKey, open, left: safeLeft, right: index })
            }
            onOpenDetail={onClose}
          />
        </div>
      </div>
    </div>,
    document.body,
  )
}
