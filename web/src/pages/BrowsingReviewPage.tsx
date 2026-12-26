import { useSearchParams } from 'react-router'
import { BrowsingReviewContent } from '@/components/data/BrowsingReviewContent'
import { StatsQueryContent } from '@/components/data/StatsQueryContent'
import { ManagePageHeader } from '@/components/manage/ManagePageHeader'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { useBrowsingReview } from '@/hooks/use-browsing-review'
import { useTrends } from '@/hooks/use-stats'
import { DATA_PATH } from '@/lib/route-keys'
import { STATS_SEGMENTS } from '@/lib/stats-contract'

const RANGE_OPTIONS = STATS_SEGMENTS.map(segment => ({
  value: segment.trends,
  label: segment.label,
}))

export default function BrowsingReviewPage() {
  const [params, setParams] = useSearchParams()
  const current = STATS_SEGMENTS.find(segment => segment.trends === params.get('range')) ?? STATS_SEGMENTS[0]
  const query = useBrowsingReview(current.trends)
  const heatmapQuery = useTrends('90d')
  return <div className="page personal-workspace data-workspace">
    <ManagePageHeader
      title="浏览回顾"
      description="看看自己如何探索、回访，以及兴趣如何变化"
      backTo={`${DATA_PATH}?range=${current.trends}`}
      backLabel="数据"
    />
    <div className="data-window-bar">
      <SegmentedControl
        size="sm"
        role="group"
        ariaLabel="回顾时段"
        value={current.trends}
        onChange={range => setParams({ range }, { replace: true })}
        options={RANGE_OPTIONS}
      />
      <span>{current.note}</span>
    </div>
    <StatsQueryContent query={query} label="浏览回顾">
      {query.data && (
        <BrowsingReviewContent
          key={query.data.range}
          review={query.data}
          heatmapBuckets={heatmapQuery.data}
          heatmapLoading={heatmapQuery.isPending}
          heatmapError={heatmapQuery.isError}
          onRetryHeatmap={() => { void heatmapQuery.refetch() }}
        />
      )}
    </StatsQueryContent>
  </div>
}
