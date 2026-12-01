/**
 * 重复文件体检页（/app/maintenance/duplicates，Phase 4 D-11）：
 * 展示按非空 content_sha256 分组的重复文件、支持按库类型筛选与有界分页加载，
 * 严守常规库与 COS 库隔离规则；合并前经二次确认，成功后展示结构化回执并刷新缓存。
 */
import { useState } from 'react'
import { toast } from 'sonner'
import type { DuplicateGroup, DuplicateGroupItem, MergeDuplicatesResult } from '@/api/generated'
import { DuplicateGroupCard } from '@/components/maintenance/DuplicateGroupCard'
import { DuplicateMergeReceipt } from '@/components/maintenance/DuplicateMergeReceipt'
import { ManagePageHeader, ManageQueryError } from '@/components/manage/ManagePageHeader'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { LoadingHint } from '@/components/ui/loading-hint'
import { Pill } from '@/components/ui/pill'
import { useDuplicateGroups, useMergeDuplicateAssets } from '@/hooks/use-duplicates'
import { batchFailureReason } from '@/lib/batch'
import {
  DUPLICATE_FILTER_OPTIONS,
  buildMergeConfirmDescription,
  createMergeIdempotencyKey,
  type DuplicateKindFilter,
} from '@/lib/duplicates'
import { formatBytes } from '@/lib/format'

interface PendingMergeState {
  keepItem: DuplicateGroupItem
  mergeItems: DuplicateGroupItem[]
  idempotencyKey: string
}

export default function DuplicatesPage() {
  const [kindFilter, setKindFilter] = useState<DuplicateKindFilter>('all')
  const [pendingMerge, setPendingMerge] = useState<PendingMergeState | null>(null)
  const [lastReceipt, setLastReceipt] = useState<MergeDuplicatesResult | null>(null)

  const query = useDuplicateGroups(kindFilter)
  const mergeMutation = useMergeDuplicateAssets()
  const { groups, totalGroups, reclaimableBytes } = query

  const handleRequestMerge = (
    group: DuplicateGroup,
    keepAssetId: string,
    mergeAssetIds: string[],
  ): void => {
    if (mergeMutation.isPending) return
    const keepItem = group.items.find((item) => item.assetId === keepAssetId)
    const mergeSet = new Set(mergeAssetIds)
    const mergeItems = group.items.filter((item) => mergeSet.has(item.assetId))
    if (!keepItem || mergeItems.length === 0) return
    setPendingMerge({
      keepItem,
      mergeItems,
      idempotencyKey: createMergeIdempotencyKey(),
    })
  }

  const handleConfirmMerge = (): void => {
    if (!pendingMerge || mergeMutation.isPending) return
    mergeMutation.mutate(
      {
        keepAssetId: pendingMerge.keepItem.assetId,
        mergeAssetIds: pendingMerge.mergeItems.map((item) => item.assetId),
        idempotencyKey: pendingMerge.idempotencyKey,
      },
      {
        onSuccess: (result) => {
          setLastReceipt(result)
          setPendingMerge(null)
          if (result.warnings.length > 0) {
            toast.warning(`已合并 ${result.mergedAssetIds.length} 份副本（含 ${result.warnings.length} 条提示）`)
          } else {
            toast.success(`已合并 ${result.mergedAssetIds.length} 份副本，原件已移入回收站`)
          }
        },
        onError: (err) => {
          toast.error(`合并失败：${batchFailureReason(err)}`)
        },
      },
    )
  }

  const confirmDescription = pendingMerge
    ? buildMergeConfirmDescription(pendingMerge.keepItem, pendingMerge.mergeItems)
    : ''

  return (
    <div className="page manage-workspace" id="page-maintenance-duplicates">
      <ManagePageHeader
        title="重复文件体检"
        description="按非空内容指纹（SHA-256）检视重复文件；人工确认后守恒合并关联并安全移入回收站"
        actions={
          <Pill onClick={() => { void query.refetch() }} disabled={query.isFetching}>
            {query.isFetching ? '刷新中…' : '刷新'}
          </Pill>
        }
      />

      <div className="manage-summary">
        <span>{query.data ? `共 ${totalGroups} 组重复` : '重复组数待读取'}</span>
        <span>{query.data ? `预计可回收 ${formatBytes(reclaimableBytes)}` : '可回收空间待读取'}</span>
        {query.data && <span>已加载 {groups.length} 组</span>}
        <span>常规库与 COS 库严格隔离</span>
      </div>

      <div className="dup-filter-bar" role="group" aria-label="按库类型筛选">
        {DUPLICATE_FILTER_OPTIONS.map((option) => (
          <Pill
            key={option.value}
            active={kindFilter === option.value}
            disabled={mergeMutation.isPending}
            onClick={() => setKindFilter(option.value)}
          >
            {option.label}
          </Pill>
        ))}
        <span className="dup-filter-hint">
          仍在后台低优补算 SHA-256 的文件会在算完后陆续出现
        </span>
      </div>

      {lastReceipt && (
        <DuplicateMergeReceipt
          result={lastReceipt}
          onDismiss={() => setLastReceipt(null)}
        />
      )}

      {query.isError && (
        <ManageQueryError retry={() => { void query.refetch() }} busy={query.isFetching}>
          重复文件列表读取失败{query.data ? '，以下保留上次读取结果' : '，无法确认是否存在重复文件'}
        </ManageQueryError>
      )}

      {query.isLoading && !query.data ? (
        <LoadingHint>正在读取重复文件分组…</LoadingHint>
      ) : query.isError && !query.data ? (
        <p className="grid-empty">请重新读取重复文件体检列表。</p>
      ) : groups.length === 0 ? (
        <EmptyState
          title="当前筛选下未发现重复文件"
          description="所有已完成内容指纹计算的启用库资产均无重复。仍在后台低优补算 SHA-256 的文件会在计算完成后陆续出现，可稍后点击刷新查看。"
          action={
            kindFilter !== 'all' ? (
              <Pill onClick={() => setKindFilter('all')}>查看全部库类型</Pill>
            ) : undefined
          }
        />
      ) : (
        <div className="dup-group-list">
          {groups.map((group) => (
            <DuplicateGroupCard
              key={group.contentSha256}
              group={group}
              busy={mergeMutation.isPending}
              onRequestMerge={handleRequestMerge}
            />
          ))}
        </div>
      )}

      {query.data && groups.length > 0 && (
        <div className="dup-pager">
          {query.hasNextPage ? (
            <Pill
              onClick={() => { void query.fetchNextPage() }}
              disabled={query.isFetchingNextPage}
            >
              {query.isFetchingNextPage
                ? '加载中…'
                : `加载更多（已显示 ${groups.length} / ${totalGroups} 组）`}
            </Pill>
          ) : (
            <span className="rank-note">已显示全部 {groups.length} 组重复</span>
          )}
        </div>
      )}

      <ConfirmDialog
        open={pendingMerge !== null}
        title="确认合并重复资产？"
        description={confirmDescription}
        confirmText={mergeMutation.isPending ? '正在合并…' : '确认合并并移入回收站'}
        cancelText="取消"
        busy={mergeMutation.isPending}
        keepOpenOnConfirm
        onConfirm={handleConfirmMerge}
        onOpenChange={(open) => {
          if (!open && !mergeMutation.isPending) setPendingMerge(null)
        }}
      />
    </div>
  )
}
