/**
 * 「更多筛选」面板（搜索页/相册页共用组件；2026-09-17 用户拍板两页面板内容
 * 对齐同构，自 pages/SearchFilters.tsx 迁入 components/filters）。首行=排序
 * 三档，其后 顺位/播放次数/文件大小/时间范围/标签模式/标签；纯渲染 + 状态回调，
 * 不调 API（铁律 7：数据一律经 usePanelFilters hook 传入）。
 * 类名与原型逐字一致（styles/prototype.css 消费），布局数值不动。
 */

import type { Tag, TagScope } from '@/api/generated'
import {
  ORDER_OPTIONS,
  PLAYS_OPTIONS,
  SEARCH_YEARS,
  SIZE_OPTIONS,
  SORT_OPTIONS,
  TAG_MODE_OPTIONS,
  TIME_OPTIONS,
  type PanelFilterState,
} from '@/lib/panel-filters'
import { Pill } from '@/components/ui/pill'
import { Select, SelectContent, SelectItem, SelectTrigger } from '@/components/ui/select'
import { PanelTagTree } from './PanelTagTree'

function FilterRow({
  label,
  wide = false,
  children,
}: {
  label: string
  wide?: boolean
  children: React.ReactNode
}) {
  return (
    <div className={`f-row${wide ? ' f-row--wide' : ''}`}>
      <span className="f-label">{label}</span>
      <div className="f-opts">{children}</div>
    </div>
  )
}

/** 年份区间下拉：切到「按年份区间」档时显示，真实参与 yearFrom/yearTo 查询参数 */
function YearRange({
  from,
  to,
  onChange,
}: {
  from: string
  to: string
  onChange: (key: 'yearFrom' | 'yearTo', value: string) => void
}) {
  return (
    <span className="f-years">
      <Select value={from} onValueChange={(v) => onChange('yearFrom', v)}>
        <SelectTrigger aria-label="起始年份" />
        <SelectContent>
          {SEARCH_YEARS.map((y) => (
            <SelectItem key={y} value={y}>
              {y} 年
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <span className="f-years-sep">至</span>
      <Select value={to} onValueChange={(v) => onChange('yearTo', v)}>
        <SelectTrigger aria-label="结束年份" />
        <SelectContent>
          {SEARCH_YEARS.map((y) => (
            <SelectItem key={y} value={y}>
              {y} 年
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </span>
  )
}

export interface PanelFiltersProps {
  /** 面板折叠开关（父组件「更多筛选」按钮驱动，照原型 hidden 语义） */
  hidden: boolean
  /** 嵌入统一玻璃筛选条第 2 行时去掉外框和重复模糊 */
  inline?: boolean
  state: PanelFilterState
  /** 当前作用域标签池（经 buildTagTree 按中文拼音与数字自然序建树） */
  tagPool: Tag[]
  tagScope: TagScope
  scopeLocked: boolean
  showHidden: boolean
  tagInputOpen: boolean
  setFilter: <K extends keyof PanelFilterState>(key: K, value: PanelFilterState[K]) => void
  onChangeTagScope: (scope: TagScope) => void
  onToggleShowHidden: () => void
  onToggleTag: (tagId: string) => void
  onRemoveTag: (tagId: string) => void
  onOpenTagInput: () => void
  onCloseTagInput: () => void
  onAddTag: (raw: string) => void
}

/** 「更多筛选」面板：排序/顺位/播放次数/大小/时间/标签模式/双域层级标签树（面板折叠由父组件控制 hidden） */
export function PanelFilters({
  hidden,
  inline = false,
  state,
  tagPool,
  tagScope,
  scopeLocked,
  showHidden,
  tagInputOpen,
  setFilter,
  onChangeTagScope,
  onToggleShowHidden,
  onToggleTag,
  onRemoveTag,
  onOpenTagInput,
  onCloseTagInput,
  onAddTag,
}: PanelFiltersProps) {
  return (
    <div className={`search-filters${inline ? ' search-filters--inline' : ''}`} hidden={hidden}>
      <div className="f-grid">
        <FilterRow label="排序">
          {SORT_OPTIONS.map((v) => (
            <Pill key={v} active={state.sort === v} onClick={() => setFilter('sort', v)}>
              {v}
            </Pill>
          ))}
        </FilterRow>
        <FilterRow label="顺位">
          {ORDER_OPTIONS.map((v) => (
            <Pill key={v} active={state.order === v} onClick={() => setFilter('order', v)}>
              {v}
            </Pill>
          ))}
        </FilterRow>
        <FilterRow label="播放次数">
          {PLAYS_OPTIONS.map((v) => (
            <Pill key={v} active={state.plays === v} onClick={() => setFilter('plays', v)}>
              {v}
            </Pill>
          ))}
        </FilterRow>
        <FilterRow label="文件大小">
          {SIZE_OPTIONS.map((v) => (
            <Pill key={v} active={state.size === v} onClick={() => setFilter('size', v)}>
              {v}
            </Pill>
          ))}
        </FilterRow>
        <FilterRow label="时间范围" wide={state.time === '按年份区间'}>
          {TIME_OPTIONS.map((v) => (
            <Pill key={v} active={state.time === v} onClick={() => setFilter('time', v)}>
              {v}
            </Pill>
          ))}
          {state.time === '按年份区间' ? (
            <YearRange
              from={state.yearFrom}
              to={state.yearTo}
              onChange={(key, value) => setFilter(key, value)}
            />
          ) : null}
        </FilterRow>
        <FilterRow label="标签模式">
          {TAG_MODE_OPTIONS.map((v) => (
            <Pill key={v} active={state.tagMode === v} onClick={() => setFilter('tagMode', v)}>
              {v}
            </Pill>
          ))}
        </FilterRow>
      </div>
      <div className="f-tags-divider">
        <PanelTagTree
          tagPool={tagPool}
          tagScope={tagScope}
          scopeLocked={scopeLocked}
          showHidden={showHidden}
          selected={state.tags}
          inputOpen={tagInputOpen}
          onChangeScope={onChangeTagScope}
          onToggleShowHidden={onToggleShowHidden}
          onToggle={onToggleTag}
          onRemove={onRemoveTag}
          onOpenInput={onOpenTagInput}
          onCloseInput={onCloseTagInput}
          onAdd={onAddTag}
        />
      </div>
    </div>
  )
}
