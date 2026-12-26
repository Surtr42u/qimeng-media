/**
 * 筛选面板双域层级标签树（ADR-0060 / T-03）：
 * - 视频标签 / 图集标签 作用域切换胶囊（已限定 mediaType 时自动锁定）；
 * - 右上角「显示隐藏」开关（默认隐藏 hidden=true）；
 * - 树形渐进展示：默认只铺开一级根标签，带子集标签附展开角标与后代计数，
 *   点击展开二/三级子标签（避免全量图集标签占满整屏）。
 * 纯渲染 + 回调，不直接调用 API。
 */

import { useMemo, useState } from 'react'
import { ChevronDown, ChevronRight, Eye, EyeOff, Lock } from 'lucide-react'
import type { Tag, TagScope } from '@/api/generated'
import { Pill } from '@/components/ui/pill'
import { SegmentedControl } from '@/components/ui/segmented-control'
import { buildTagTree, type TagTreeNode } from '@/lib/tag-tree'

const TAG_NAME_MAX_LENGTH = 12

export interface PanelTagTreeProps {
  tagPool: Tag[]
  tagScope: TagScope
  scopeLocked: boolean
  showHidden: boolean
  selected: string[]
  inputOpen: boolean
  onChangeScope: (scope: TagScope) => void
  onToggleShowHidden: () => void
  onToggle: (tagId: string) => void
  onRemove: (tagId: string) => void
  onOpenInput: () => void
  onCloseInput: () => void
  onAdd: (raw: string) => void
}

function TreeChip({
  node,
  selected,
  expanded,
  onToggle,
  onRemove,
  onToggleExpand,
}: {
  node: TagTreeNode
  selected: boolean
  expanded: boolean
  onToggle: (tagId: string) => void
  onRemove: (tagId: string) => void
  onToggleExpand: (tagId: string) => void
}) {
  return (
    <span className={`tag-tree-chip${node.hidden ? ' is-hidden' : ''}`}>
      <Pill
        className={`pill-tag${node.hidden ? ' pill-tag--hidden' : ''}`}
        active={selected}
        title={node.hidden ? `${node.name}（隐标签）` : node.name}
        onClick={() => onToggle(node.id)}
      >
        {node.hidden ? <EyeOff className="tag-hidden-icon" aria-hidden="true" /> : null}
        {node.name}
        <span
          className="tag-x"
          title="移除该标签筛选"
          onClick={(e) => {
            e.stopPropagation()
            onRemove(node.id)
          }}
        >
          ×
        </span>
      </Pill>
      {node.hasChildren ? (
        <button
          type="button"
          className={`tag-tree-expand${expanded ? ' open' : ''}`}
          aria-expanded={expanded}
          aria-label={expanded ? `收起「${node.name}」子标签` : `展开「${node.name}」${node.descendantCount} 个子标签`}
          onClick={() => onToggleExpand(node.id)}
        >
          {expanded ? <ChevronDown aria-hidden="true" /> : <ChevronRight aria-hidden="true" />}
          <span>{node.descendantCount}</span>
        </button>
      ) : null}
    </span>
  )
}

function ExpandedBranches({
  nodes,
  selected,
  expandedIds,
  onToggle,
  onRemove,
  onToggleExpand,
}: {
  nodes: readonly TagTreeNode[]
  selected: readonly string[]
  expandedIds: ReadonlySet<string>
  onToggle: (tagId: string) => void
  onRemove: (tagId: string) => void
  onToggleExpand: (tagId: string) => void
}) {
  const expanded = nodes.filter((node) => node.hasChildren && expandedIds.has(node.id))
  if (expanded.length === 0) return null

  return (
    <div className="tag-tree-branches">
      {expanded.map((parent) => (
        <div className="tag-tree-branch" key={parent.id}>
          <span className="tag-tree-branch-label">{parent.name}</span>
          <div className="tag-tree-branch-body">
            <div className="f-opts">
              {parent.children.map((child) => (
                <TreeChip
                  key={child.id}
                  node={child}
                  selected={selected.includes(child.id)}
                  expanded={expandedIds.has(child.id)}
                  onToggle={onToggle}
                  onRemove={onRemove}
                  onToggleExpand={onToggleExpand}
                />
              ))}
            </div>
            <ExpandedBranches
              nodes={parent.children}
              selected={selected}
              expandedIds={expandedIds}
              onToggle={onToggle}
              onRemove={onRemove}
              onToggleExpand={onToggleExpand}
            />
          </div>
        </div>
      ))}
    </div>
  )
}

export function PanelTagTree({
  tagPool,
  tagScope,
  scopeLocked,
  showHidden,
  selected,
  inputOpen,
  onChangeScope,
  onToggleShowHidden,
  onToggle,
  onRemove,
  onOpenInput,
  onCloseInput,
  onAdd,
}: PanelTagTreeProps) {
  const [expandedIds, setExpandedIds] = useState<Set<string>>(() => new Set())
  const tree = useMemo(
    () => buildTagTree(tagPool, { scope: tagScope, includeHidden: showHidden }),
    [tagPool, tagScope, showHidden],
  )
  const visibleIds = useMemo(() => new Set(tagPool.map((t) => t.id).filter((id): id is string => Boolean(id))), [tagPool])
  const otherSelectedCount = useMemo(
    () => selected.filter((id) => !visibleIds.has(id)).length,
    [selected, visibleIds],
  )

  const toggleExpand = (id: string) => {
    setExpandedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const scopeOptions = useMemo(
    () => [
      {
        value: 'video' as const,
        label: '视频标签',
        disabled: scopeLocked && tagScope !== 'video',
        title: scopeLocked && tagScope !== 'video' ? '已随当前媒体类型锁定为图集标签' : undefined,
        icon: scopeLocked && tagScope !== 'video' ? <Lock className="seg-ctrl__lock" aria-hidden="true" /> : undefined,
      },
      {
        value: 'image' as const,
        label: '图集标签',
        disabled: scopeLocked && tagScope !== 'image',
        title: scopeLocked && tagScope !== 'image' ? '已随当前媒体类型锁定为视频标签' : undefined,
        icon: scopeLocked && tagScope !== 'image' ? <Lock className="seg-ctrl__lock" aria-hidden="true" /> : undefined,
      },
    ],
    [scopeLocked, tagScope],
  )

  return (
    <div className="f-row f-row--tags">
      <span className="f-label">标签</span>
      <div className="tag-tree-panel">
        <div className="tag-tree-toolbar">
          <div className="tag-scope-tabs">
            <SegmentedControl
              size="sm"
              role="group"
              ariaLabel="标签作用域"
              options={scopeOptions}
              value={tagScope}
              onChange={onChangeScope}
            />
            {scopeLocked ? <span className="tag-scope-lock">已随媒体类型联动</span> : null}
          </div>
          <div className="tag-tree-toolbar-right">
            {otherSelectedCount > 0 ? (
              <span className="tag-hidden-count">另有 {otherSelectedCount} 个已选标签</span>
            ) : null}
            <button
              type="button"
              className={`tag-hidden-toggle${showHidden ? ' active' : ''}`}
              aria-pressed={showHidden}
              onClick={onToggleShowHidden}
            >
              {showHidden ? <Eye aria-hidden="true" /> : <EyeOff aria-hidden="true" />}
              显示隐藏
            </button>
          </div>
        </div>
        <div className="f-opts">
          {tree.map((node) => (
            <TreeChip
              key={node.id}
              node={node}
              selected={selected.includes(node.id)}
              expanded={expandedIds.has(node.id)}
              onToggle={onToggle}
              onRemove={onRemove}
              onToggleExpand={toggleExpand}
            />
          ))}
          {inputOpen ? (
            <input
              className="tag-input"
              type="text"
              placeholder="新标签，回车添加"
              maxLength={TAG_NAME_MAX_LENGTH}
              autoFocus
              onKeyDown={(e) => {
                if (e.key === 'Enter') onAdd(e.currentTarget.value)
                if (e.key === 'Enter' || e.key === 'Escape') onCloseInput()
              }}
              onBlur={(e) => {
                if (e.currentTarget.value.trim()) onAdd(e.currentTarget.value)
                onCloseInput()
              }}
            />
          ) : (
            <Pill className="pill-add" onClick={onOpenInput}>
              + 添加
            </Pill>
          )}
        </div>
        <ExpandedBranches
          nodes={tree}
          selected={selected}
          expandedIds={expandedIds}
          onToggle={onToggle}
          onRemove={onRemove}
          onToggleExpand={toggleExpand}
        />
      </div>
    </div>
  )
}
