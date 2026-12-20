/**
 * 视觉相似候选组内的单条资产只读审阅行（Phase 6 D-13 / D-19）：
 * - 直接消费服务端下发的签名 1024px thumbUrl，绝不额外请求 useAssetDetail；
 * - 展示建议保留徽章、相对锚点 dHash/pHash 距离、分辨率、体积、短 SHA-256、
 *   统计与外挂字幕轨信息，并提供跳转详情页手动无损替换/移入回收站入口。
 */
import { useState } from 'react'
import { Link, useLocation } from 'react-router'
import { CheckCheck, ExternalLink, Film, Heart, Image as ImageIcon, ShieldCheck, Subtitles } from 'lucide-react'
import type { SimilarDuplicateGroupItem } from '@/api/generated'
import {
  DUPLICATE_KIND_LABELS,
  DUPLICATE_MEDIA_TYPE_LABELS,
  formatBrowseDuration,
  formatDuplicateTimestamp,
  shortSha256,
} from '@/lib/duplicates'
import { formatBytes, formatCount } from '@/lib/format'
import { assetDetailWithSearch, type OverlayDetailState } from '@/lib/route-keys'
import { formatResolution } from '@/lib/similar-duplicates'

export function SimilarDuplicateAssetRow({
  item,
  isRecommendedKeep,
  isSharedExactSha,
  navState,
  ignoreBusy = false,
  onAllowPair,
}: {
  item: SimilarDuplicateGroupItem
  isRecommendedKeep: boolean
  isSharedExactSha: boolean
  navState?: OverlayDetailState
  ignoreBusy?: boolean
  onAllowPair?: () => void
}) {
  const { search } = useLocation()
  const [failedUrl, setFailedUrl] = useState<string | null>(null)
  const showThumb = Boolean(item.thumbUrl) && failedUrl !== item.thumbUrl
  const detailPath = assetDetailWithSearch(item.assetId, search)
  const sha = item.contentSha256?.trim() ?? ''

  return (
    <div className={`dup-item dup-similar-item${isRecommendedKeep ? ' dup-item--keep' : ''}`}>
      <Link className="dup-thumb-link" to={detailPath} state={navState} title={`查看「${item.fileName}」详情`}>
        <div className="dup-thumb">
          {showThumb ? (
            <img
              src={item.thumbUrl}
              alt={item.fileName}
              loading="lazy"
              decoding="async"
              onError={() => setFailedUrl(item.thumbUrl)}
            />
          ) : (
            <span className="dup-thumb-placeholder" aria-hidden="true">
              {item.mediaType === 'video' ? <Film /> : <ImageIcon />}
            </span>
          )}
        </div>
      </Link>

      <div className="dup-item-body">
        <div className="dup-item-head">
          <Link className="dup-item-title" to={detailPath} state={navState} title={item.fileName}>
            {item.fileName}
            <ExternalLink aria-hidden="true" />
          </Link>
          {isRecommendedKeep && (
            <span className="dup-role-badge dup-role-badge--keep dup-recommend-badge">
              <ShieldCheck aria-hidden="true" />
              建议保留
            </span>
          )}
          <span className={`dup-kind-badge dup-kind-badge--${item.libraryKind}`}>
            {item.libraryName} · {DUPLICATE_KIND_LABELS[item.libraryKind]}
          </span>
          <span className="dup-meta-chip">{DUPLICATE_MEDIA_TYPE_LABELS[item.mediaType]}</span>
          <span className={`dup-distance-badge${isRecommendedKeep ? ' dup-distance-badge--anchor' : ''}`}>
            {isRecommendedKeep
              ? '基准锚点 · dHash 0 · pHash 0'
              : `dHash ${item.dhashDistance} · pHash ${item.phashDistance}`}
          </span>
          {isSharedExactSha && (
            <span className="dup-role-badge dup-role-badge--isolated">组内同指纹</span>
          )}
        </div>

        <p className="dup-item-path" title={item.relPath}>{item.relPath}</p>

        <div className="dup-item-stats">
          <span>{formatResolution(item.width, item.height)}</span>
          <span>{formatBytes(item.sizeBytes)}</span>
          {sha && (
            <code className="dup-sha-inline" title={sha}>
              SHA-256 {shortSha256(sha)}
            </code>
          )}
          <span>修改 {formatDuplicateTimestamp(item.mtime)}</span>
          <span>{formatCount(item.tagCount)} 标签</span>
          <span>
            作者 {item.authorNames.length > 0 ? item.authorNames.join('、') : '未关联'}
          </span>
          <span>{formatCount(item.likeCount)} 赞</span>
          {item.favorited && (
            <span className="dup-fav-chip">
              <Heart aria-hidden="true" /> 已收藏
            </span>
          )}
          <span>{formatCount(item.viewCount)} 浏览</span>
          <span>{formatCount(item.playCount)} 播放</span>
          {item.browseSeconds > 0 && <span>停留 {formatBrowseDuration(item.browseSeconds)}</span>}
        </div>

        <div className="dup-similar-bottom">
          <div className="dup-item-subtitles">
            <span className="dup-sub-label">
              <Subtitles aria-hidden="true" />
              {item.subtitleCount > 0 ? `外挂字幕 ${item.subtitleCount} 轨` : '无外挂字幕'}
            </span>
            {item.subtitleLanguages.map((lang, idx) => (
              <span className="dup-meta-chip" key={`${lang}-${idx}`}>{lang}</span>
            ))}
          </div>

          <div className="dup-group-actions">
            {onAllowPair && (
              <button
                className="pill dup-inline-action"
                type="button"
                disabled={ignoreBusy}
                title="仅忽略此文件与建议保留项之间的相似命中"
                onClick={onAllowPair}
              >
                <CheckCheck aria-hidden="true" />
                仅允许此对
              </button>
            )}
            <Link className="pill dup-similar-action" to={detailPath} state={navState}>
              查看详情 / 替换原件
              <ExternalLink aria-hidden="true" />
            </Link>
          </div>
        </div>
      </div>
    </div>
  )
}
