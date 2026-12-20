/**
 * 单组视觉相似候选卡片（Phase 6 D-13 只读审阅）：
 * 展示汉明距离范围、跨库类型隔离提示、组内同指纹快捷跳转引导与候选成员对比列表；
 * 严禁自动删除，严禁对不同 SHA-256 资产触发合并接口。
 */
import { useMemo } from 'react'
import { AlertTriangle, CheckCheck, Columns2, CopyCheck } from 'lucide-react'
import type { SimilarDuplicateGroup } from '@/api/generated'
import { Pill } from '@/components/ui/pill'
import {
  DUPLICATE_KIND_LABELS,
  buildSimilarCompareItem,
  shortSha256,
  type DuplicateCompareItem,
} from '@/lib/duplicates'
import {
  MAINTENANCE_DUPLICATES_PATH,
  assetDetailNavState,
  buildAssetNavContext,
} from '@/lib/route-keys'
import {
  findSharedExactSha256,
  formatSimilarGroupDistanceSummary,
  sortSimilarGroupItems,
} from '@/lib/similar-duplicates'
import { SimilarDuplicateAssetRow } from './SimilarDuplicateAssetRow'

export function SimilarDuplicateGroupCard({
  group,
  ignoreBusy,
  onSwitchToExact,
  onCompare,
  onAllowGroup,
  onAllowPair,
}: {
  group: SimilarDuplicateGroup
  ignoreBusy: boolean
  onSwitchToExact: () => void
  onCompare: (items: DuplicateCompareItem[], title: string) => void
  onAllowGroup: (assetIds: string[]) => void
  onAllowPair: (assetIdA: string, assetIdB: string) => void
}) {
  const orderedItems = useMemo(() => sortSimilarGroupItems(group), [group])
  const sharedExactHashes = useMemo(() => findSharedExactSha256(group.items), [group.items])
  const sharedExactSet = useMemo(() => new Set(sharedExactHashes), [sharedExactHashes])
  const navContext = useMemo(
    () => buildAssetNavContext(orderedItems.map((entry) => ({ id: entry.assetId }))),
    [orderedItems],
  )
  const pairAnchorId = orderedItems[0]?.assetId ?? null
  const showPairIgnore = orderedItems.length > 2 && pairAnchorId !== null

  return (
    <section
      className="chart-card dup-group-card"
      aria-label={`相似候选组 ${group.groupId.slice(0, 8)}`}
    >
      <header className="dup-group-head">
        <div className="dup-group-title">
          <code className="dup-sha" title={group.groupId}>
            相似组 #{group.groupId.slice(0, 8)}
          </code>
          <span>共 {group.items.length} 项候选</span>
          <span>{formatSimilarGroupDistanceSummary(group)}</span>
        </div>
        <div className="dup-group-kinds">
          {group.libraryKinds.map((kind) => (
            <span className={`dup-kind-badge dup-kind-badge--${kind}`} key={kind}>
              {DUPLICATE_KIND_LABELS[kind]}
            </span>
          ))}
        </div>
      </header>

      {group.crossKind && (
        <div className="manage-notice manage-notice--warning dup-cross-notice" role="status">
          <span className="dup-cross-text">
            <AlertTriangle aria-hidden="true" />
            跨库类型相似候选仅作只读对比（常规库与 COS 库严格隔离，禁止跨类型合并）
          </span>
        </div>
      )}

      {sharedExactHashes.length > 0 && (
        <div className="manage-notice dup-exact-hint" role="status">
          <span className="dup-cross-text">
            <CopyCheck aria-hidden="true" />
            检测到组内存在共享同一 SHA-256 的精确副本（
            {sharedExactHashes.map((hash) => shortSha256(hash)).join('、')}
            ），如需安全合并请切至「同指纹重复」处理
          </span>
          <Pill onClick={onSwitchToExact}>切至「同指纹重复」</Pill>
        </div>
      )}

      <div className="dup-item-list">
        {orderedItems.map((item) => {
          const sha = item.contentSha256?.trim() ?? ''
          return (
            <SimilarDuplicateAssetRow
              key={item.assetId}
              item={item}
              isRecommendedKeep={item.assetId === group.recommendedKeepAssetId}
              isSharedExactSha={Boolean(sha && sharedExactSet.has(sha))}
              navState={assetDetailNavState(navContext, item.assetId, MAINTENANCE_DUPLICATES_PATH)}
              ignoreBusy={ignoreBusy}
              onAllowPair={
                showPairIgnore && pairAnchorId !== null && item.assetId !== pairAnchorId
                  ? () => onAllowPair(pairAnchorId, item.assetId)
                  : undefined
              }
            />
          )
        })}
      </div>

      <footer className="dup-group-footer">
        <span className="dup-group-selection-note">
          只读审阅：不同指纹的相似图不会自动删除或直接合并，请核对画质后人工处理或允许忽略
        </span>
        <div className="dup-group-actions">
          {orderedItems.length >= 2 && (
            <button
              className="pill"
              type="button"
              onClick={() => {
                const compareItems = orderedItems.map((item) =>
                  buildSimilarCompareItem(item, item.assetId === group.recommendedKeepAssetId),
                )
                onCompare(compareItems, `并排对比 · 相似组 #${group.groupId.slice(0, 8)}`)
              }}
            >
              <Columns2 aria-hidden="true" />
              并排对比
            </button>
          )}
          <button
            className="pill"
            type="button"
            disabled={ignoreBusy || orderedItems.length < 2}
            onClick={() => onAllowGroup(orderedItems.map((item) => item.assetId))}
          >
            <CheckCheck aria-hidden="true" />
            允许整组（忽略）
          </button>
        </div>
      </footer>
    </section>
  )
}
