/**
 * 单组同指纹重复资产卡片：展示分组指纹/容量/库类型徽章、D-11 跨库隔离警示、
 * 组内资产明细与合并触发按钮。
 */
import { useMemo, useState } from 'react'
import { AlertTriangle, GitMerge } from 'lucide-react'
import type { DuplicateGroup } from '@/api/generated'
import {
  DUPLICATE_KIND_LABELS,
  mergeSelectionReclaimableBytes,
  reconcileGroupSelection,
  selectKeepAsset,
  shortSha256,
  toggleMergeAsset,
  type DuplicateGroupSelection,
} from '@/lib/duplicates'
import { formatBytes } from '@/lib/format'
import { DuplicateAssetRow } from './DuplicateAssetRow'

export function DuplicateGroupCard({
  group,
  busy,
  onRequestMerge,
}: {
  group: DuplicateGroup
  busy: boolean
  onRequestMerge: (group: DuplicateGroup, keepAssetId: string, mergeAssetIds: string[]) => void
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
            onSelectKeep={(assetId) => setSelection(selectKeepAsset(group, assetId))}
            onToggleMerge={(assetId) => setSelection(toggleMergeAsset(group, resolved, assetId))}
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
      </footer>
    </section>
  )
}
