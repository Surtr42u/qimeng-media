import type { ReactNode } from 'react'
import { Pill } from '@/components/ui/pill'
import { LOCALE_ZH } from '@/lib/constants'
import {
  DIM_LABELS,
  VALUE_COLLAPSE_THRESHOLD,
  isFourDimOptionActive,
  type DimKey,
  type FourDimFilterState,
  type FourDimOption,
} from '@/lib/four-dim-filters'

export interface FourDimFilterBarProps {
  valuesId: string
  filters: FourDimFilterState
  dim: DimKey
  filterOpen: boolean
  expanded: boolean
  dimValues: FourDimOption[]
  getBadgeCount: (dim: DimKey) => number | undefined
  onToggleDim: (dim: DimKey) => void
  onPickValue: (opt: FourDimOption) => void
  onToggleExpanded: () => void
  /** 紧凑两行筛选条的第 1 行控制条（滑动小胶囊 + 已选摘要芯片 + 折叠钮） */
  header?: ReactNode
  /** 切换至「更多筛选」子面板时隐藏四维行与选项行，保证同一时刻只渲染一个子面板 */
  hideDims?: boolean
  /** 维度行右侧扩展操作（如未启用统一控制条时的外部入口） */
  trailing?: ReactNode
  /** 筛选卡内部下方扩展面板（如相册页 PanelFilters） */
  children?: ReactNode
}

const DIM_KEYS = Object.keys(DIM_LABELS) as DimKey[]

/** 相册与「我的→收藏」共用的四维筛选胶囊栏（分区 / 作者 / 角色 / 类型）。 */
export function FourDimFilterBar({
  valuesId,
  filters,
  dim,
  filterOpen,
  expanded,
  dimValues,
  getBadgeCount,
  onToggleDim,
  onPickValue,
  onToggleExpanded,
  header,
  hideDims = false,
  trailing,
  children,
}: FourDimFilterBarProps) {
  const showBody = !hideDims || Boolean(children)
  return (
    <section className="filter-card">
      {header}
      {showBody ? (
        <div className={header ? 'filter-bar-body' : undefined}>
          {!hideDims ? (
            <>
              <div className="pill-row" role="group" aria-label="筛选维度">
                {DIM_KEYS.map((d, i) => (
                  <span key={d} className="pill-row-item">
                    {i > 0 ? <span className="pill-divider" aria-hidden="true" /> : null}
                    <Pill
                      active={dim === d}
                      expanded={dim === d && filterOpen}
                      controls={valuesId}
                      onClick={() => onToggleDim(d)}
                    >
                      {DIM_LABELS[d]} <span className="pill-count">{getBadgeCount(d)}</span>
                    </Pill>
                  </span>
                ))}
                {trailing}
              </div>
              {filterOpen ? (
                <>
                  <div
                    id={valuesId}
                    role="group"
                    aria-label={`${DIM_LABELS[dim]}选项`}
                    className={`pill-row value-row${expanded ? ' expanded' : ''}`}
                  >
                    {dimValues.map((opt) => (
                      <Pill
                        key={`${opt.kind ?? ''}:${opt.value}:${opt.sourceName ?? ''}`}
                        active={isFourDimOptionActive(filters, dim, opt)}
                        onClick={() => onPickValue(opt)}
                      >
                        {opt.label}
                        {opt.count !== undefined ? (
                          <span className="pill-count">{opt.count.toLocaleString(LOCALE_ZH)}</span>
                        ) : null}
                      </Pill>
                    ))}
                  </div>
                  {dimValues.length > VALUE_COLLAPSE_THRESHOLD ? (
                    <div className="expand-row">
                      <button className="expand-btn" type="button" onClick={onToggleExpanded}>
                        {expanded ? '收起 ⌃' : '展开 ⌄'}
                      </button>
                    </div>
                  ) : null}
                </>
              ) : null}
            </>
          ) : null}
          {children}
        </div>
      ) : null}
    </section>
  )
}
