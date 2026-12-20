/**
 * 重复文件体检页（/app/maintenance/duplicates，Phase 4 D-11 / Phase 6 D-13 / BL-DUP-1~3）：
 * - 已纳入 AssetOverlayGroupLayout 叠加组：进详情再返回时保留滚动位置、标签页、筛选与已加载页数；
 * - 「同指纹重复（SHA-256）」：守恒合并（常规/COS 严格隔离）、组内连看、并排对比与成对允许忽略；
 * - 「相似图候选（dHash/pHash）」：只读视觉相似审阅、组内连看、并排对比与成对允许忽略；
 * - 「已允许（忽略列表）」：查阅当前生效成对记录并一键撤销恢复命中；
 * - 三标签页与 URL ?tab=exact|similar|ignored 同步（保留 from=service 来源参数）。
 */
import { useRef, useState, type KeyboardEvent } from 'react'
import { useSearchParams } from 'react-router'
import { CopyCheck, Image as ImageIcon, ShieldCheck } from 'lucide-react'
import { toast } from 'sonner'
import type {
  DuplicateGroup,
  DuplicateGroupItem,
  DuplicateIgnoreItem,
  DuplicateIgnoreScope,
  MergeDuplicatesResult,
} from '@/api/generated'
import { DuplicateCompareDialog } from '@/components/maintenance/DuplicateCompareDialog'
import { DuplicateGroupCard } from '@/components/maintenance/DuplicateGroupCard'
import { DuplicateMergeReceipt } from '@/components/maintenance/DuplicateMergeReceipt'
import { IgnoredDuplicatesPanel } from '@/components/maintenance/IgnoredDuplicatesPanel'
import { SimilarDuplicatesPanel } from '@/components/maintenance/SimilarDuplicatesPanel'
import { ManagePageHeader, ManageQueryError } from '@/components/manage/ManagePageHeader'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { EmptyState } from '@/components/ui/empty-state'
import { LoadingHint } from '@/components/ui/loading-hint'
import { Pill } from '@/components/ui/pill'
import {
  useCreateDuplicateIgnores,
  useDeleteDuplicateIgnore,
  useDuplicateGroups,
  useDuplicateIgnores,
  useMergeDuplicateAssets,
  useSimilarDuplicateGroups,
} from '@/hooks/use-duplicates'
import { batchFailureReason } from '@/lib/batch'
import {
  DUPLICATES_PAGE_LIMIT,
  DUPLICATE_FILTER_OPTIONS,
  DUPLICATE_IGNORES_PAGE_LIMIT,
  DUPLICATE_IGNORE_MAX_GROUP_ASSETS,
  buildMergeConfirmDescription,
  createMergeIdempotencyKey,
  duplicateIgnorePairKey,
  type DuplicateCompareItem,
  type DuplicateIgnoreScopeFilter,
  type DuplicateKindFilter,
} from '@/lib/duplicates'
import { formatBytes } from '@/lib/format'
import {
  DEFAULT_SIMILAR_FILTERS,
  DUPLICATES_TAB_EXACT,
  DUPLICATES_TAB_IGNORED,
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

interface CompareDialogState {
  title: string
  items: DuplicateCompareItem[]
  fetchDetail: boolean
}

const DUPLICATES_TABS = [
  { key: DUPLICATES_TAB_EXACT, label: '同指纹重复（SHA-256）', Icon: CopyCheck },
  { key: DUPLICATES_TAB_SIMILAR, label: '相似图候选（dHash/pHash）', Icon: ImageIcon },
  { key: DUPLICATES_TAB_IGNORED, label: '已允许（忽略列表）', Icon: ShieldCheck },
] as const

export default function DuplicatesPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const activeTab: DuplicatesTab = parseDuplicatesTab(searchParams.get('tab'))
  const tabButtons = useRef<Array<HTMLButtonElement | null>>([])

  const [kindFilter, setKindFilter] = useState<DuplicateKindFilter>('all')
  const [ignoreScopeFilter, setIgnoreScopeFilter] = useState<DuplicateIgnoreScopeFilter>('all')
  const [pendingMerge, setPendingMerge] = useState<PendingMergeState | null>(null)
  const [lastReceipt, setLastReceipt] = useState<MergeDuplicatesResult | null>(null)
  const [compareState, setCompareState] = useState<CompareDialogState | null>(null)
  const [removingKey, setRemovingKey] = useState<string | null>(null)
  const [similarFilters, setSimilarFilters] = useState<SimilarDuplicatesFilterState>(
    () => ({ ...DEFAULT_SIMILAR_FILTERS }),
  )

  const exactQuery = useDuplicateGroups(kindFilter, DUPLICATES_PAGE_LIMIT, activeTab === DUPLICATES_TAB_EXACT)
  const similarQuery = useSimilarDuplicateGroups(similarFilters, {
    enabled: activeTab === DUPLICATES_TAB_SIMILAR,
  })
  const ignoresQuery = useDuplicateIgnores(
    ignoreScopeFilter,
    DUPLICATE_IGNORES_PAGE_LIMIT,
    activeTab === DUPLICATES_TAB_IGNORED,
  )
  const mergeMutation = useMergeDuplicateAssets()
  const createIgnoreMutation = useCreateDuplicateIgnores()
  const deleteIgnoreMutation = useDeleteDuplicateIgnore()

  const isRefreshing =
    activeTab === DUPLICATES_TAB_SIMILAR
      ? similarQuery.isFetching
      : activeTab === DUPLICATES_TAB_IGNORED
        ? ignoresQuery.isFetching
        : exactQuery.isFetching
  const { groups, totalGroups, reclaimableBytes } = exactQuery

  const handleRefresh = (): void => {
    if (activeTab === DUPLICATES_TAB_SIMILAR) {
      void similarQuery.refetch()
    } else if (activeTab === DUPLICATES_TAB_IGNORED) {
      void ignoresQuery.refetch()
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

  const handleAllowGroup = (scope: DuplicateIgnoreScope, assetIds: string[]): void => {
    if (createIgnoreMutation.isPending || assetIds.length < 2) return
    if (assetIds.length > DUPLICATE_IGNORE_MAX_GROUP_ASSETS) {
      toast.warning(`单次整组最多允许 ${DUPLICATE_IGNORE_MAX_GROUP_ASSETS} 项资产，请改用逐对允许`)
      return
    }
    createIgnoreMutation.mutate(
      { scope, assetIds },
      {
        onSuccess: (res) => {
          toast.success(`已允许整组（写入或刷新 ${res.createdOrUpdated} 对忽略记录）`)
        },
        onError: (err) => {
          toast.error(`允许整组失败：${batchFailureReason(err)}`)
        },
      },
    )
  }

  const handleAllowPair = (scope: DuplicateIgnoreScope, assetIdA: string, assetIdB: string): void => {
    if (createIgnoreMutation.isPending || assetIdA === assetIdB) return
    createIgnoreMutation.mutate(
      { scope, pairs: [{ assetIdA, assetIdB }] },
      {
        onSuccess: () => {
          toast.success('已允许该对文件（后续可于「已允许」标签页撤销）')
        },
        onError: (err) => {
          toast.error(`允许此对失败：${batchFailureReason(err)}`)
        },
      },
    )
  }

  const handleRevokeIgnore = (item: DuplicateIgnoreItem): void => {
    if (deleteIgnoreMutation.isPending) return
    const key = duplicateIgnorePairKey(item)
    setRemovingKey(key)
    deleteIgnoreMutation.mutate(
      { scope: item.scope, assetIdA: item.assetA.assetId, assetIdB: item.assetB.assetId },
      {
        onSuccess: () => {
          toast.success('已撤销允许，该对文件已恢复体检命中')
        },
        onError: (err) => {
          toast.error(`撤销允许失败：${batchFailureReason(err)}`)
        },
        onSettled: () => {
          setRemovingKey(null)
        },
      },
    )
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

  const headerDescription =
    activeTab === DUPLICATES_TAB_SIMILAR
      ? '基于 1024px 缩略图感知哈希（dHash/pHash）执行只读视觉相似审阅，支持组内并排对比与成对允许忽略'
      : activeTab === DUPLICATES_TAB_IGNORED
        ? '查看当前生效的成对允许（忽略）记录；任一方原件替换或删除后自动失效，也可随时撤销恢复'
        : '按非空内容指纹（SHA-256）检视重复文件；支持守恒合并、组内并排对比与成对允许忽略'

  return (
    <div className="page manage-workspace" id="page-maintenance-duplicates">
      <ManagePageHeader
        title="重复文件体检"
        description={headerDescription}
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
        <div className="dup-tab-panel" role="tabpanel" id="dup-panel-exact" aria-labelledby="dup-tab-exact">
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
            <DuplicateMergeReceipt result={lastReceipt} onDismiss={() => setLastReceipt(null)} />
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
              action={kindFilter !== 'all' ? <Pill onClick={() => setKindFilter('all')}>查看全部库类型</Pill> : undefined}
            />
          ) : (
            <div className="dup-group-list">
              {groups.map((group) => (
                <DuplicateGroupCard
                  key={group.contentSha256}
                  group={group}
                  busy={mergeMutation.isPending}
                  ignoreBusy={createIgnoreMutation.isPending}
                  onRequestMerge={handleRequestMerge}
                  onCompare={(items, title) => setCompareState({ items, title, fetchDetail: true })}
                  onAllowGroup={(assetIds) => handleAllowGroup('exact', assetIds)}
                  onAllowPair={(a, b) => handleAllowPair('exact', a, b)}
                />
              ))}
            </div>
          )}

          {exactQuery.data && groups.length > 0 && (
            <div className="dup-pager">
              {exactQuery.hasNextPage ? (
                <Pill onClick={() => { void exactQuery.fetchNextPage() }} disabled={exactQuery.isFetchingNextPage}>
                  {exactQuery.isFetchingNextPage ? '加载中…' : `加载更多（已显示 ${groups.length} / ${totalGroups} 组）`}
                </Pill>
              ) : (
                <span className="rank-note">已显示全部 {groups.length} 组重复</span>
              )}
            </div>
          )}
        </div>
      ) : activeTab === DUPLICATES_TAB_SIMILAR ? (
        <div className="dup-tab-panel" role="tabpanel" id="dup-panel-similar" aria-labelledby="dup-tab-similar">
          <SimilarDuplicatesPanel
            filters={similarFilters}
            onChangeFilters={setSimilarFilters}
            query={similarQuery}
            ignoreBusy={createIgnoreMutation.isPending}
            onSwitchToExact={() => handleTabChange(DUPLICATES_TAB_EXACT)}
            onCompare={(items, title) => setCompareState({ items, title, fetchDetail: false })}
            onAllowGroup={(assetIds) => handleAllowGroup('similar', assetIds)}
            onAllowPair={(a, b) => handleAllowPair('similar', a, b)}
          />
        </div>
      ) : (
        <div className="dup-tab-panel" role="tabpanel" id="dup-panel-ignored" aria-labelledby="dup-tab-ignored">
          <IgnoredDuplicatesPanel
            scopeFilter={ignoreScopeFilter}
            onChangeScopeFilter={setIgnoreScopeFilter}
            query={ignoresQuery}
            removingKey={removingKey}
            onRevoke={handleRevokeIgnore}
          />
        </div>
      )}

      {compareState !== null && (
        <DuplicateCompareDialog
          key={compareState.items.map((item) => item.assetId).join('|')}
          open
          title={compareState.title}
          items={compareState.items}
          fetchDetail={compareState.fetchDetail}
          onClose={() => setCompareState(null)}
        />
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
