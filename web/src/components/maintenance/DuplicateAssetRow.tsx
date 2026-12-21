/**
 * 重复组内单条资产行：展示缩略图（经既有 useAssetDetail 懒获取签名 thumbUrl）、
 * 所属库/路径/统计/外挂字幕信息，以及主保留单选与同库类型副本勾选。
 */
import { useEffect, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { CheckCheck, ExternalLink, Film, Heart, Image as ImageIcon, Subtitles } from 'lucide-react'
import type { DuplicateGroup, DuplicateGroupItem } from '@/api/generated'
import { useAssetDetail } from '@/hooks/use-assets'
import {
  DUPLICATE_KIND_LABELS,
  DUPLICATE_MEDIA_TYPE_LABELS,
  canSelectAsKeep,
  formatBrowseDuration,
  formatDuplicateTimestamp,
  isCrossKindItem,
} from '@/lib/duplicates'
import { formatBytes, formatCount } from '@/lib/format'
import { assetDetailWithSearch, type OverlayDetailState } from '@/lib/route-keys'

function DuplicateAssetThumb({ item }: { item: DuplicateGroupItem }) {
  const ref = useRef<HTMLDivElement>(null)
  const [visible, setVisible] = useState(() => typeof IntersectionObserver === 'undefined')
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    if (typeof IntersectionObserver === 'undefined') return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setVisible(true)
          observer.disconnect()
        }
      },
      { rootMargin: '120px' },
    )
    if (ref.current) observer.observe(ref.current)
    return () => observer.disconnect()
  }, [])

  const detail = useAssetDetail(visible ? item.assetId : undefined)
  const thumbUrl = !failed ? detail.data?.thumbUrl : undefined

  return (
    <div ref={ref} className="dup-thumb">
      {thumbUrl ? (
        <img
          src={thumbUrl}
          alt={item.fileName}
          loading="lazy"
          decoding="async"
          onError={() => setFailed(true)}
        />
      ) : (
        <span className="dup-thumb-placeholder" aria-hidden="true">
          {item.mediaType === 'video' ? <Film /> : <ImageIcon />}
        </span>
      )}
    </div>
  )
}

export function DuplicateAssetRow({
  group,
  item,
  keepAssetId,
  checkedForMerge,
  busy,
  ignoreBusy = false,
  navState,
  onSelectKeep,
  onToggleMerge,
  onAllowPair,
}: {
  group: DuplicateGroup
  item: DuplicateGroupItem
  keepAssetId: string | null
  checkedForMerge: boolean
  busy: boolean
  ignoreBusy?: boolean
  navState?: OverlayDetailState
  onSelectKeep: (assetId: string) => void
  onToggleMerge: (assetId: string) => void
  onAllowPair?: () => void
}) {
  const { search } = useLocation()
  const isKeep = keepAssetId === item.assetId
  const canKeep = canSelectAsKeep(group, item)
  const crossKindIsolated = !isKeep && isCrossKindItem(group, keepAssetId, item)
  const mergeDisabled = busy || !group.mergeable || isKeep || crossKindIsolated
  const detailPath = assetDetailWithSearch(item.assetId, search)

  return (
    <div className={`dup-item${isKeep ? ' dup-item--keep' : ''}${crossKindIsolated ? ' dup-item--isolated' : ''}`}>
      <div className="dup-item-select">
        <label className="dup-control" title={canKeep ? '选为主保留原件' : '当前库类型在该组不足 2 条，不可作为合并主原件'}>
          <input
            type="radio"
            name={`dup-keep-${group.contentSha256}`}
            checked={isKeep}
            disabled={busy || !canKeep}
            onChange={() => onSelectKeep(item.assetId)}
          />
          <span>保留</span>
        </label>
        <label
          className="dup-control"
          title={
            isKeep
              ? '主保留项不会移入回收站'
              : crossKindIsolated
                ? '跨库类型不可合并，将保持不动'
                : '勾选后将并入主保留项并移入回收站'
          }
        >
          <input
            type="checkbox"
            checked={!isKeep && !crossKindIsolated && checkedForMerge}
            disabled={mergeDisabled}
            onChange={() => onToggleMerge(item.assetId)}
          />
          <span>合并</span>
        </label>
      </div>

      <Link className="dup-thumb-link" to={detailPath} state={navState} title={`查看「${item.fileName}」详情`}>
        <DuplicateAssetThumb item={item} />
      </Link>

      <div className="dup-item-body">
        <div className="dup-item-head">
          <Link className="dup-item-title" to={detailPath} state={navState} title={item.fileName}>
            {item.fileName}
            <ExternalLink aria-hidden="true" />
          </Link>
          <span className={`dup-kind-badge dup-kind-badge--${item.libraryKind}`}>
            {item.libraryName} · {DUPLICATE_KIND_LABELS[item.libraryKind]}
          </span>
          <span className="dup-meta-chip">{DUPLICATE_MEDIA_TYPE_LABELS[item.mediaType]}</span>
          {isKeep && <span className="dup-role-badge dup-role-badge--keep">主保留项</span>}
          {crossKindIsolated && (
            <span className="dup-role-badge dup-role-badge--isolated">跨类型不可合并（将保持不动）</span>
          )}
        </div>

        <p className="dup-item-path" title={item.relPath}>{item.relPath}</p>

        <div className="dup-item-stats">
          <span>{formatBytes(item.sizeBytes)}</span>
          <span>修改 {formatDuplicateTimestamp(item.mtime)}</span>
          <span>{formatCount(item.tagCount)} 标签</span>
          <span>
            作者 {item.authorNames.length > 0 ? item.authorNames.join('、') : '未关联'}
          </span>
          <span>{formatCount(item.likeCount)} 赞</span>
          {item.favorited && (
            <span className="dup-fav-chip"><Heart aria-hidden="true" /> 已收藏</span>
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
          {onAllowPair && (
            <button
              className="pill dup-inline-action"
              type="button"
              disabled={busy || ignoreBusy}
              title="仅忽略此文件与主项之间的重复命中"
              onClick={onAllowPair}
            >
              <CheckCheck aria-hidden="true" />
              仅允许此对
            </button>
          )}
        </div>
      </div>
    </div>
  )
}
