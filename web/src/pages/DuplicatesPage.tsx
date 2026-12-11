/**
 * 重复文件体检页（/app/maintenance/duplicates，Phase 4 D-11 / Phase 6 D-13）：
 * - 「同指纹重复（SHA-256）」：按非空 content_sha256 分组，严守常规库与 COS 库隔离，经二次确认守恒合并并移入回收站；
 * - 「相似图候选（dHash/pHash）」：基于 1024px 缩略图感知哈希执行只读视觉相似审阅，严禁自动删除或跨指纹合并；
 * - 双标签页与 URL ?tab=exact|similar 同步（保留既有 from=service 来源参数）。
 */
import { useRef, useState, type KeyboardEvent } from 'react'
import { useSearchParams } from 'react-router'
import { CopyCheck, Image as ImageIcon } from 'lucide-react'
import { toast } from 'sonner'
import type { DuplicateGroup, DuplicateGroupItem, MergeDuplicatesResult } from '@/api/generated'
import { DuplicateGroupCard } from '@/components/maintenance/DuplicateGroupCard'
import { DuplicateMergeReceipt } from '@/components/maintenance/DuplicateMergeReceipt'
import { SimilarDuplicatesPanel } from '@/components/maintenance/SimilarDuplicatesPanel'
import { ManagePageHeader, ManageQueryError } from '@/components/manage/ManagePageHeader'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { LoadingHint } from '@/components/ui/loading-hint'
import { Pill } from '@/components/ui/pill'
import {
  useDuplicateGroups,
  useMergeDuplicateAssets,
  useSimilarDuplicateGroups,
} from '@/hooks/use-duplicates'
import { batchFailureReason } from '@/lib/batch'
import {
  DUPLICATES_PAGE_LIMIT,
  DUPLICATE_FILTER_OPTIONS,
  buildMergeConfirmDescription,
  createMergeIdempotencyKey,
  type DuplicateKindFilter,
} from '@/lib/duplicates'
import { formatBytes } from '@/lib/format'
import {
  DEFAULT_SIMILAR_FILTERS,
  DUPLICATES_TAB_EXACT,
  DUPLICATES_TAB_SIMILAR,
  parseDuplicatesTab,
  writeDuplicatesTabParam,
  type DuplicatesTab,
  type SimilarDuplicatesFilterState,
} from '@/lib/similar-duplicates'

interface PendingMergeState {
  keepItem: DuplicateGroupItem
  mergeItems: DuplicateGroupItem[]
  idempotencyKey: string
}

const DUPLICATES_TABS = [
  { key: DUPLICATES_TAB_EXACT, label: '同指纹重复（SHA-256）', Icon: CopyCheck },
  { key: DUPLICATES_TAB_SIMILAR, label: '相似图候选（dHash/pHash）', Icon: ImageIcon },
] as const

export default function DuplicatesPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab: DuplicatesTab = parseDuplicatesTab(searchParams.get('tab'))
  const tabButtons = useRef<Array<HTMLButtonElement | null>>([])

  const [kindFilter, setKindFilter] = useState<DuplicateKindFilter>('all')
  const [pendingMerge, setPendingMerge] = useState<PendingMergeState | null>(null)
  const [lastReceipt, setLastReceipt] = useState<MergeDuplicatesResult | null>(null)
  const [similarFilters, setSimilarFilters] = useState<SimilarDuplicatesFilterState>(
    () => ({ ...DEFAULT_SIMILAR_FILTERS }),
  )

  const exactQuery = useDuplicateGroups(kindFilter, DUPLICATES_PAGE_LIMIT, activeTab === DUPLICATES_TAB_EXACT)
  const similarQuery = useSimilarDuplicateGroups(similarFilters, {
    enabled: activeTab === DUPLICATES_TAB_SIMILAR,
  })
  const mergeMutation = useMergeDuplicateAssets()

  const isRefreshing = activeTab === DUPLICATES_TAB_SIMILAR ? similarQuery.isFetching : exactQuery.isFetching
  const { groups, totalGroups, reclaimableBytes } = exactQuery

  const handleRefresh = (): void => {
    if (activeTab === DUPLICATES_TAB_SIMILAR) {
      void similarQuery.refetch()
    } else {
      void exactQuery.refetch()
    }
  }

  const handleTabChange = (nextTab: DuplicatesTab): void => {
    if (mergeMutation.isPending || nextTab === activeTab) return
    setSearchParams((prev) => writeDuplicatesTabParam(prev, nextTab), { replace: true })
  }

  const handleTabKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number): void => {
    const nextIndex =
      event.key === 'Home'
        ? 0
        : event.key === 'End'
          ? DUPLICATES_TABS.length - 1
          : event.key === 'ArrowRight'
            ? (index + 1) % DUPLICATES_TABS.length
            : event.key === 'ArrowLeft'
              ? (index - 1 + DUPLICATES_TABS.length) % DUPLICATES_TABS.length
              : null
    if (nextIndex === null) return
    event.preventDefault()
    handleTabChange(DUPLICATES_TABS[nextIndex].key)
    tabButtons.current[nextIndex]?.focus()
  }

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
        description={
          activeTab === DUPLICATES_TAB_SIMILAR
            ? '基于 1024px 缩略图感知哈希（dHash/pHash）执行只读视觉相似审阅，核对画质后前往详情页人工替换或移入回收站'
            : '按非空内容指纹（SHA-256）检视重复文件；人工确认后守恒合并关联并安全移入回收站'
        }
        actions={
          <Pill onClick={handleRefresh} disabled={isRefreshing}>
            {isRefreshing ? '刷新中…' : '刷新'}
          </Pill>
        }
      />

      <div className="dup-tabs" role="tablist" aria-label="重复文件体检模式">
        {DUPLICATES_TABS.map(({ key, label, Icon }, index) => (
          <button
            key={key}
            ref={(el) => { tabButtons.current[index] = el }}
            id={`dup-tab-${key}`}
            type="button"
            role="tab"
            className={activeTab === key ? 'active' : ''}
            aria-selected={activeTab === key}
            aria-controls={`dup-panel-${key}`}
            tabIndex={activeTab === key ? 0 : -1}
            disabled={mergeMutation.isPending}
            onClick={() => handleTabChange(key)}
            onKeyDown={(event) => handleTabKeyDown(event, index)}
          >
            <Icon aria-hidden="true" />
            {label}
          </button>
        ))}
      </div>

      {activeTab === DUPLICATES_TAB_EXACT ? (
        <div
          className="dup-tab-panel"
          role="tabpanel"
          id="dup-panel-exact"
          aria-labelledby="dup-tab-exact"
        >
          <div className="manage-summary">
            <span>{exactQuery.data ? `共 ${totalGroups} 组重复` : '重复组数待读取'}</span>
            <span>{exactQuery.data ? `预计可回收 ${formatBytes(reclaimableBytes)}` : '可回收空间待读取'}</span>
            {exactQuery.data && <span>已加载 {groups.length} 组</span>}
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

          {exactQuery.isError && (
            <ManageQueryError retry={() => { void exactQuery.refetch() }} busy={exactQuery.isFetching}>
              重复文件列表读取失败{exactQuery.data ? '，以下保留上次读取结果' : '，无法确认是否存在重复文件'}
            </ManageQueryError>
          )}

          {exactQuery.isLoading && !exactQuery.data ? (
            <LoadingHint>正在读取重复文件分组…</LoadingHint>
          ) : exactQuery.isError && !exactQuery.data ? (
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

          {exactQuery.data && groups.length > 0 && (
            <div className="dup-pager">
              {exactQuery.hasNextPage ? (
                <Pill
                  onClick={() => { void exactQuery.fetchNextPage() }}
                  disabled={exactQuery.isFetchingNextPage}
                >
                  {exactQuery.isFetchingNextPage
                    ? '加载中…'
                    : `加载更多（已显示 ${groups.length} / ${totalGroups} 组）`}
                </Pill>
              ) : (
                <span className="rank-note">已显示全部 {groups.length} 组重复</span>
              )}
            </div>
          )}
        </div>
      ) : (
        <div
          className="dup-tab-panel"
          role="tabpanel"
          id="dup-panel-similar"
          aria-labelledby="dup-tab-similar"
        >
          <SimilarDuplicatesPanel
            filters={similarFilters}
            onChangeFilters={setSimilarFilters}
            query={similarQuery}
            onSwitchToExact={() => handleTabChange(DUPLICATES_TAB_EXACT)}
          />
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
