/**
 * 已允许（忽略列表）标签页面板（BL-DUP-3）：
 * 展示当前生效的成对忽略记录，支持按作用域筛选、跳转详情连续翻看与一键撤销恢复命中。
 */
import { useState } from 'react'
import { Link, useLocation } from 'react-router'
import { ExternalLink, Film, Image as ImageIcon, Undo2 } from 'lucide-react'
import type { DuplicateIgnoreAssetSummary, DuplicateIgnoreItem } from '@/api/generated'
import { ManageQueryError } from '@/components/manage/ManagePageHeader'
import { EmptyState } from '@/components/ui/empty-state'
import { LoadingHint } from '@/components/ui/loading-hint'
import { Pill } from '@/components/ui/pill'
import type { useDuplicateIgnores } from '@/hooks/use-duplicates'
import {
  DUPLICATE_IGNORE_FILTER_OPTIONS,
  DUPLICATE_IGNORE_SCOPE_LABELS,
  DUPLICATE_KIND_LABELS,
  DUPLICATE_MEDIA_TYPE_LABELS,
  duplicateIgnorePairKey,
  formatDuplicateTimestamp,
  type DuplicateIgnoreScopeFilter,
} from '@/lib/duplicates'
import { formatBytes } from '@/lib/format'
import {
  MAINTENANCE_DUPLICATES_PATH,
  assetDetailNavState,
  assetDetailWithSearch,
  buildAssetNavContext,
  type OverlayDetailState,
} from '@/lib/route-keys'

type IgnoresQuery = ReturnType<typeof useDuplicateIgnores>

function IgnoredAssetSummaryCard({
  asset,
  navState,
}: {
  asset: DuplicateIgnoreAssetSummary
  navState?: OverlayDetailState
}) {
  const { search } = useLocation()
  const [failedUrl, setFailedUrl] = useState<string | null>(null)
  const showThumb = Boolean(asset.thumbUrl) && failedUrl !== asset.thumbUrl
  const detailPath = assetDetailWithSearch(asset.assetId, search)

  return (
    <div className="dup-ignored-asset">
      <Link className="dup-thumb-link" to={detailPath} state={navState} title={`查看「${asset.fileName}」详情`}>
        <div className="dup-thumb">
          {showThumb ? (
            <img
              src={asset.thumbUrl}
              alt={asset.fileName}
              loading="lazy"
              decoding="async"
              onError={() => setFailedUrl(asset.thumbUrl)}
            />
          ) : (
            <span className="dup-thumb-placeholder" aria-hidden="true">
              {asset.mediaType === 'video' ? <Film /> : <ImageIcon />}
            </span>
          )}
        </div>
      </Link>
      <div className="dup-item-body">
        <div className="dup-item-head">
          <Link className="dup-item-title" to={detailPath} state={navState} title={asset.fileName}>
            {asset.fileName}
            <ExternalLink aria-hidden="true" />
          </Link>
        </div>
        <div className="dup-item-head">
          <span className={`dup-kind-badge dup-kind-badge--${asset.libraryKind}`}>
            {asset.libraryName} · {DUPLICATE_KIND_LABELS[asset.libraryKind]}
          </span>
          <span className="dup-meta-chip">{DUPLICATE_MEDIA_TYPE_LABELS[asset.mediaType]}</span>
          <span className="dup-meta-chip">{formatBytes(asset.sizeBytes)}</span>
        </div>
        <p className="dup-item-path" title={asset.relPath}>{asset.relPath}</p>
      </div>
    </div>
  )
}

export function IgnoredDuplicatesPanel({
  scopeFilter,
  onChangeScopeFilter,
  query,
  removingKey,
  onRevoke,
}: {
  scopeFilter: DuplicateIgnoreScopeFilter
  onChangeScopeFilter: (next: DuplicateIgnoreScopeFilter) => void
  query: IgnoresQuery
  removingKey: string | null
  onRevoke: (item: DuplicateIgnoreItem) => void
}) {
  const { items, total } = query

  return (
    <>
      <div className="manage-summary">
        <span>{query.data ? `共 ${total} 对已允许` : '已允许记录待读取'}</span>
        {query.data && <span>已加载 {items.length} 对</span>}
        <span>任意一方替换原件（版本递增）或删除后自动失效</span>
      </div>

      <div className="dup-filter-bar" role="group" aria-label="按作用域筛选已允许记录">
        {DUPLICATE_IGNORE_FILTER_OPTIONS.map((option) => (
          <Pill
            key={option.value}
            active={scopeFilter === option.value}
            disabled={removingKey !== null}
            onClick={() => onChangeScopeFilter(option.value)}
          >
            {option.label}
          </Pill>
        ))}
        <span className="dup-filter-hint">
          撤销允许后，该对文件会立即恢复到对应体检列表中
        </span>
      </div>

      {query.isError && (
        <ManageQueryError retry={() => { void query.refetch() }} busy={query.isFetching}>
          已允许列表读取失败{query.data ? '，以下保留上次读取结果' : '，无法确认当前忽略记录'}
        </ManageQueryError>
      )}

      {query.isLoading && !query.data ? (
        <LoadingHint>正在读取已允许记录…</LoadingHint>
      ) : query.isError && !query.data ? (
        <p className="grid-empty">请重新读取已允许记录列表。</p>
      ) : items.length === 0 ? (
        <EmptyState
          title="当前筛选下暂无已允许记录"
          description="在「同指纹重复」或「相似图候选」中点击「允许整组（忽略）」或「仅允许此对」后，记录会显示在这里以便随时撤销。"
          action={
            scopeFilter !== 'all' ? (
              <Pill onClick={() => onChangeScopeFilter('all')}>查看全部作用域</Pill>
            ) : undefined
          }
        />
      ) : (
        <div className="dup-group-list">
          {items.map((item) => {
            const pairKey = duplicateIgnorePairKey(item)
            const busy = removingKey === pairKey
            const navCtx = buildAssetNavContext([
              { id: item.assetA.assetId },
              { id: item.assetB.assetId },
            ])
            return (
              <section className="chart-card dup-group-card" key={pairKey} aria-label={`已允许记录 ${item.assetA.fileName} 与 ${item.assetB.fileName}`}>
                <header className="dup-group-head">
                  <div className="dup-group-title">
                    <span className={`dup-kind-badge dup-kind-badge--${item.scope === 'similar' ? 'cos' : 'normal'}`}>
                      {DUPLICATE_IGNORE_SCOPE_LABELS[item.scope]}
                    </span>
                    <span>允许于 {formatDuplicateTimestamp(item.createdAt)}</span>
                  </div>
                  <button
                    className="pill dup-inline-action"
                    type="button"
                    disabled={removingKey !== null}
                    onClick={() => onRevoke(item)}
                  >
                    <Undo2 aria-hidden="true" />
                    {busy ? '撤销中…' : '撤销允许'}
                  </button>
                </header>
                <div className="dup-ignored-pair">
                  <IgnoredAssetSummaryCard
                    asset={item.assetA}
                    navState={assetDetailNavState(navCtx, item.assetA.assetId, MAINTENANCE_DUPLICATES_PATH)}
                  />
                  <IgnoredAssetSummaryCard
                    asset={item.assetB}
                    navState={assetDetailNavState(navCtx, item.assetB.assetId, MAINTENANCE_DUPLICATES_PATH)}
                  />
                </div>
              </section>
            )
          })}
        </div>
      )}

      {query.data && items.length > 0 && (
        <div className="dup-pager">
          {query.hasNextPage ? (
            <Pill
              onClick={() => { void query.fetchNextPage() }}
              disabled={query.isFetchingNextPage}
            >
              {query.isFetchingNextPage
                ? '加载中…'
                : `加载更多（已显示 ${items.length} / ${total} 对）`}
            </Pill>
          ) : (
            <span className="rank-note">已显示全部 {items.length} 对已允许记录</span>
          )}
        </div>
      )}
    </>
  )
}
