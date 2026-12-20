/**
 * 单组同指纹重复资产卡片：展示分组指纹/容量/库类型徽章、D-11 跨库隔离警示、
 * 组内资产明细与合并触发按钮。
 */
import { useMemo, useState } from 'react'
import { AlertTriangle, CheckCheck, Columns2, GitMerge } from 'lucide-react'
import type { DuplicateGroup } from '@/api/generated'
import {
  DUPLICATE_KIND_LABELS,
  buildExactCompareItem,
  mergeSelectionReclaimableBytes,
  reconcileGroupSelection,
  selectKeepAsset,
  shortSha256,
  toggleMergeAsset,
  type DuplicateCompareItem,
  type DuplicateGroupSelection,
} from '@/lib/duplicates'
import { formatBytes } from '@/lib/format'
import {
  MAINTENANCE_DUPLICATES_PATH,
  assetDetailNavState,
  buildAssetNavContext,
} from '@/lib/route-keys'
import { DuplicateAssetRow } from './DuplicateAssetRow'

export function DuplicateGroupCard({
  group,
  busy,
  ignoreBusy,
  onRequestMerge,
  onCompare,
  onAllowGroup,
  onAllowPair,
}: {
  group: DuplicateGroup
  busy: boolean
  ignoreBusy: boolean
  onRequestMerge: (group: DuplicateGroup, keepAssetId: string, mergeAssetIds: string[]) => void
  onCompare: (items: DuplicateCompareItem[], title: string) => void
  onAllowGroup: (assetIds: string[]) => void
  onAllowPair: (assetIdA: string, assetIdB: string) => void
}) {
  const [selection, setSelection] = useState<DuplicateGroupSelection>(() =>
    reconcileGroupSelection(group, null, []),
  )

  const resolved = useMemo(
    () => reconcileGroupSelection(group, selection.keepAssetId, selection.mergeAssetIds),
    [group, selection],
  )

  const selectedBytes = useMemo(
    () => mergeSelectionReclaimableBytes(group, resolved.mergeAssetIds),
    [group, resolved.mergeAssetIds],
  )
  const navContext = useMemo(
    () => buildAssetNavContext(group.items.map((entry) => ({ id: entry.assetId }))),
    [group.items],
  )
  const pairAnchorId = resolved.keepAssetId ?? group.items[0]?.assetId ?? null
  const showPairIgnore = group.items.length > 2 && pairAnchorId !== null

  const canSubmit =
    group.mergeable &&
    resolved.keepAssetId !== null &&
    resolved.mergeAssetIds.length > 0 &&
    !busy

  return (
    <section className="chart-card dup-group-card" aria-label={`重复组 ${shortSha256(group.contentSha256)}`}>
      <header className="dup-group-head">
        <div className="dup-group-title">
          <code className="dup-sha" title={group.contentSha256}>
            SHA-256: {shortSha256(group.contentSha256)}
          </code>
          <span>单文件 {formatBytes(group.sizeBytes)}</span>
          <span>共 {group.items.length} 份副本</span>
          <span>组内冗余 {formatBytes(group.reclaimableBytes)}</span>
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
            跨库类型重复仅作体检提示，禁止合并（常规库与 COS 库必须隔离）
          </span>
        </div>
      )}

      <div className="dup-item-list">
        {group.items.map((item) => (
          <DuplicateAssetRow
            key={item.assetId}
            group={group}
            item={item}
            keepAssetId={resolved.keepAssetId}
            checkedForMerge={resolved.mergeAssetIds.includes(item.assetId)}
            busy={busy}
            ignoreBusy={ignoreBusy}
            navState={assetDetailNavState(navContext, item.assetId, MAINTENANCE_DUPLICATES_PATH)}
            onSelectKeep={(assetId) => setSelection(selectKeepAsset(group, assetId))}
            onToggleMerge={(assetId) => setSelection(toggleMergeAsset(group, resolved, assetId))}
            onAllowPair={
              showPairIgnore && pairAnchorId !== null && item.assetId !== pairAnchorId
                ? () => onAllowPair(pairAnchorId, item.assetId)
                : undefined
            }
          />
        ))}
      </div>

      <footer className="dup-group-footer">
        <span className="dup-group-selection-note">
          {!group.mergeable
            ? '组内同类型资产不足 2 条，仅作只读体检展示'
            : resolved.mergeAssetIds.length === 0
              ? '请勾选至少 1 份同库类型副本以执行合并'
              : `已选 ${resolved.mergeAssetIds.length} 份同库类型副本 · 预计释放 ${formatBytes(selectedBytes)}`}
        </span>
        <div className="dup-group-actions">
          {group.items.length >= 2 && (
            <button
              className="pill"
              type="button"
              disabled={busy}
              onClick={() => {
                const compareItems = group.items.map((item) =>
                  buildExactCompareItem(item, group.contentSha256, resolved.keepAssetId === item.assetId),
                )
                onCompare(compareItems, `并排对比 · SHA-256 ${shortSha256(group.contentSha256)}`)
              }}
            >
              <Columns2 aria-hidden="true" />
              并排对比
            </button>
          )}
          <button
            className="pill"
            type="button"
            disabled={busy || ignoreBusy || group.items.length < 2}
            onClick={() => onAllowGroup(group.items.map((item) => item.assetId))}
          >
            <CheckCheck aria-hidden="true" />
            允许整组（忽略）
          </button>
          <button
            className={`pill${canSubmit ? ' active' : ''}`}
            type="button"
            disabled={!canSubmit}
            onClick={() => {
              if (!resolved.keepAssetId || resolved.mergeAssetIds.length === 0) return
              onRequestMerge(group, resolved.keepAssetId, resolved.mergeAssetIds)
            }}
          >
            <GitMerge aria-hidden="true" />
            {group.mergeable ? '合并选中副本（移入回收站）' : '跨类型不可合并'}
          </button>
        </div>
      </footer>
    </section>
  )
}
