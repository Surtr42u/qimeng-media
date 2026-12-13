/**
 * 单组视觉相似候选卡片（Phase 6 D-13 只读审阅）：
 * 展示汉明距离范围、跨库类型隔离提示、组内同指纹快捷跳转引导与候选成员对比列表；
 * 严禁自动删除，严禁对不同 SHA-256 资产触发合并接口。
 */
import { useMemo } from 'react'
import { AlertTriangle, CopyCheck } from 'lucide-react'
import type { SimilarDuplicateGroup } from '@/api/generated'
import { Pill } from '@/components/ui/pill'
import { DUPLICATE_KIND_LABELS, shortSha256 } from '@/lib/duplicates'
import {
  findSharedExactSha256,
  formatSimilarGroupDistanceSummary,
  sortSimilarGroupItems,
} from '@/lib/similar-duplicates'
import { SimilarDuplicateAssetRow } from './SimilarDuplicateAssetRow'

export function SimilarDuplicateGroupCard({
  group,
  onSwitchToExact,
}: {
  group: SimilarDuplicateGroup
  onSwitchToExact: () => void
}) {
  const orderedItems = useMemo(() => sortSimilarGroupItems(group), [group])
  const sharedExactHashes = useMemo(() => findSharedExactSha256(group.items), [group.items])
  const sharedExactSet = useMemo(() => new Set(sharedExactHashes), [sharedExactHashes])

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
            />
          )
        })}
      </div>

      <footer className="dup-group-footer">
        <span className="dup-group-selection-note">
          只读审阅：不同指纹的相似图不会自动删除或直接合并，请点成员「查看详情 / 替换原件」核对后人工处理
        </span>
      </footer>
    </section>
  )
}
