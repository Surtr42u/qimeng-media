/**
 * 「相似图候选（dHash/pHash）」标签页内容面板（纯渲染组件，数据由页面经 useSimilarDuplicateGroups 注入）。
 */
import { ManageQueryError } from '@/components/manage/ManagePageHeader'
import { EmptyState } from '@/components/ui/empty-state'
import { LoadingHint } from '@/components/ui/loading-hint'
import { Pill } from '@/components/ui/pill'
import { Switch } from '@/components/ui/switch'
import type { useSimilarDuplicateGroups } from '@/hooks/use-duplicates'
import { LOCALE_ZH } from '@/lib/constants'
import { DUPLICATE_FILTER_OPTIONS, type DuplicateCompareItem } from '@/lib/duplicates'
import {
  DEFAULT_SIMILAR_FILTERS,
  SIMILAR_MEDIA_TYPE_OPTIONS,
  SIMILAR_THRESHOLD_PRESETS,
  hasActiveSimilarFilters,
  type SimilarDuplicatesFilterState,
} from '@/lib/similar-duplicates'
import { PerceptualHashProgressCard } from './PerceptualHashProgressCard'
import { SimilarDuplicateGroupCard } from './SimilarDuplicateGroupCard'

type SimilarQuery = ReturnType<typeof useSimilarDuplicateGroups>

export function SimilarDuplicatesPanel({
  filters,
  onChangeFilters,
  query,
  ignoreBusy,
  onSwitchToExact,
  onCompare,
  onAllowGroup,
  onAllowPair,
}: {
  filters: SimilarDuplicatesFilterState
  onChangeFilters: (next: SimilarDuplicatesFilterState) => void
  query: SimilarQuery
  ignoreBusy: boolean
  onSwitchToExact: () => void
  onCompare: (items: DuplicateCompareItem[], title: string) => void
  onAllowGroup: (assetIds: string[]) => void
  onAllowPair: (assetIdA: string, assetIdB: string) => void
}) {
  const { groups, totalGroups, scannedAssets, truncated, progress } = query
  const hasFilter = hasActiveSimilarFilters(filters)

  return (
    <>
      <div className="manage-summary">
        <span>{query.data ? `共 ${totalGroups} 组相似候选` : '相似候选待读取'}</span>
        <span>
          {query.data
            ? `已聚类 ${scannedAssets.toLocaleString(LOCALE_ZH)} 项资产`
            : '已聚类数待读取'}
        </span>
        {query.data && <span>已加载 {groups.length} 组</span>}
        <span>只读审阅 · 不自动删除</span>
      </div>

      <PerceptualHashProgressCard
        progress={progress}
        scannedAssets={scannedAssets}
        truncated={truncated}
        hasData={Boolean(query.data)}
      />

      <section className="chart-card dup-similar-filters" aria-label="相似图候选筛选">
        <div className="dup-filter-row" role="group" aria-label="按库类型筛选">
          <span className="dup-filter-label">库类型</span>
          {DUPLICATE_FILTER_OPTIONS.map((option) => (
            <Pill
              key={option.value}
              active={filters.kind === option.value}
              onClick={() => onChangeFilters({ ...filters, kind: option.value })}
            >
              {option.label}
            </Pill>
          ))}
        </div>

        <div className="dup-filter-row" role="group" aria-label="按媒体类型筛选">
          <span className="dup-filter-label">媒体类型</span>
          {SIMILAR_MEDIA_TYPE_OPTIONS.map((option) => (
            <Pill
              key={option.value}
              active={filters.mediaType === option.value}
              onClick={() => onChangeFilters({ ...filters, mediaType: option.value })}
            >
              {option.label}
            </Pill>
          ))}
        </div>

        <div className="dup-filter-row" role="group" aria-label="相似度档位">
          <span className="dup-filter-label">相似度</span>
          {SIMILAR_THRESHOLD_PRESETS.map((preset) => (
            <Pill
              key={preset.key}
              active={filters.preset === preset.key}
              title={`最大允许距离：${preset.detail}`}
              onClick={() => onChangeFilters({ ...filters, preset: preset.key })}
            >
              {preset.label}
              <span className="dup-preset-meta">（{preset.detail}）</span>
            </Pill>
          ))}
        </div>

        <div className="dup-filter-row dup-filter-row--options">
          <label className="settings-switch dup-switch-field">
            <Switch
              checked={filters.includeExact}
              onCheckedChange={(checked) => onChangeFilters({ ...filters, includeExact: checked })}
              aria-label="包含同指纹精确重复"
            />
            <span>包含同指纹精确重复（SHA-256 相同）</span>
          </label>
          {hasFilter && (
            <Pill onClick={() => onChangeFilters({ ...DEFAULT_SIMILAR_FILTERS })}>
              重置筛选
            </Pill>
          )}
        </div>
      </section>

      {query.isError && (
        <ManageQueryError retry={() => { void query.refetch() }} busy={query.isFetching}>
          相似图候选列表读取失败{query.data ? '，以下保留上次读取结果' : '，无法确认是否存在视觉相似资产'}
        </ManageQueryError>
      )}

      {query.isLoading && !query.data ? (
        <LoadingHint>正在聚类视觉相似候选…</LoadingHint>
      ) : query.isError && !query.data ? (
        <p className="grid-empty">请重新读取相似图候选列表。</p>
      ) : groups.length === 0 ? (
        <EmptyState
          title="当前筛选下未发现视觉相似候选"
          description={
            progress && progress.pendingAssets > 0
              ? `当前仍有 ${progress.pendingAssets.toLocaleString(LOCALE_ZH)} 项资产待补算感知哈希，补算完成后可点击刷新或适当放宽相似度档位查看。`
              : '已完成感知哈希索引的资产在当前阈值下无视觉相似组，可切换宽松档位或调整筛选条件重试。'
          }
          action={
            hasFilter ? (
              <Pill onClick={() => onChangeFilters({ ...DEFAULT_SIMILAR_FILTERS })}>
                恢复默认筛选
              </Pill>
            ) : undefined
          }
        />
      ) : (
        <div className="dup-group-list">
          {groups.map((group) => (
            <SimilarDuplicateGroupCard
              key={group.groupId}
              group={group}
              ignoreBusy={ignoreBusy}
              onSwitchToExact={onSwitchToExact}
              onCompare={onCompare}
              onAllowGroup={onAllowGroup}
              onAllowPair={onAllowPair}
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
            <span className="rank-note">已显示全部 {groups.length} 组相似候选</span>
          )}
        </div>
      )}
    </>
  )
}
