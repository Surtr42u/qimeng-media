/**
 * 详情页标签管理弹窗的单节点递归行（T-03 / ADR-0060）：
 * 展示展开按钮、选中胶囊（含隐标签标识与后代计数）、⋯ 操作菜单与右键菜单。
 */

import { ChevronDown, ChevronRight, Eye, EyeOff, MoreHorizontal, Pencil, Plus, Trash2 } from 'lucide-react'
import { Pill } from '@/components/ui/pill'
import { Popover, PopoverAnchor, PopoverContent } from '@/components/ui/popover'
import { MAX_TAG_DEPTH, type TagTreeNode } from '@/lib/tag-tree'

export interface TagNodeRowProps {
  node: TagTreeNode
  selected: readonly string[]
  expandedIds: ReadonlySet<string>
  menuTagId: string | null
  busy: boolean
  onToggleSelect: (id: string) => void
  onToggleExpand: (id: string) => void
  onMenuOpenChange: (id: string | null) => void
  onStartCreateChild: (node: TagTreeNode) => void
  onToggleHidden: (node: TagTreeNode) => void
  onStartEdit: (node: TagTreeNode) => void
  onRequestDelete: (node: TagTreeNode) => void
}

export function TagNodeRow({
  node,
  selected,
  expandedIds,
  menuTagId,
  busy,
  onToggleSelect,
  onToggleExpand,
  onMenuOpenChange,
  onStartCreateChild,
  onToggleHidden,
  onStartEdit,
  onRequestDelete,
}: TagNodeRowProps) {
  const expanded = expandedIds.has(node.id)
  const isSelected = selected.includes(node.id)
  const menuOpen = menuTagId === node.id
  const canCreateChild = node.depth < MAX_TAG_DEPTH

  return (
    <div className="tag-mgr-item">
      <div
        className="tag-mgr-row"
        onContextMenu={(event) => {
          event.preventDefault()
          onMenuOpenChange(node.id)
        }}
      >
        <button
          type="button"
          className={`tag-mgr-expand${node.hasChildren ? '' : ' is-leaf'}`}
          disabled={!node.hasChildren}
          aria-label={node.hasChildren ? (expanded ? `收起「${node.name}」` : `展开「${node.name}」`) : undefined}
          aria-expanded={node.hasChildren ? expanded : undefined}
          onClick={() => node.hasChildren && onToggleExpand(node.id)}
        >
          {node.hasChildren ? (
            expanded ? <ChevronDown aria-hidden="true" /> : <ChevronRight aria-hidden="true" />
          ) : null}
        </button>

        <Popover open={menuOpen} onOpenChange={(next) => onMenuOpenChange(next ? node.id : null)}>
          <PopoverAnchor asChild>
            <span className="tag-mgr-anchor">
              <Pill
                className={`tag-mgr-pill${node.hidden ? ' pill-tag--hidden' : ''}`}
                active={isSelected}
                disabled={busy}
                onClick={() => onToggleSelect(node.id)}
              >
                {node.hidden ? <EyeOff className="tag-hidden-icon" aria-hidden="true" /> : null}
                <span>{node.name}</span>
                {node.hasChildren ? <em className="tag-mgr-count">{node.descendantCount}</em> : null}
              </Pill>
            </span>
          </PopoverAnchor>
          <PopoverContent
            className="tag-action-menu"
            align="start"
            sideOffset={4}
            onInteractOutside={(event) => {
              if (event.target instanceof Element && event.target.closest('.tag-mgr-more')) {
                event.preventDefault()
              }
            }}
          >
            <button
              type="button"
              className="tag-action-menu-item"
              disabled={!canCreateChild || busy}
              title={canCreateChild ? undefined : `最多支持 ${MAX_TAG_DEPTH} 级标签`}
              onClick={() => {
                onMenuOpenChange(null)
                onStartCreateChild(node)
              }}
            >
              <Plus aria-hidden="true" />
              <span>{canCreateChild ? '新建子标签' : `已达 ${MAX_TAG_DEPTH} 级上限`}</span>
            </button>
            <button
              type="button"
              className="tag-action-menu-item"
              disabled={busy}
              onClick={() => {
                onMenuOpenChange(null)
                onToggleHidden(node)
              }}
            >
              {node.hidden ? <Eye aria-hidden="true" /> : <EyeOff aria-hidden="true" />}
              <span>{node.hidden ? '取消隐标签' : '设为隐标签'}</span>
            </button>
            <button
              type="button"
              className="tag-action-menu-item"
              disabled={busy}
              onClick={() => {
                onMenuOpenChange(null)
                onStartEdit(node)
              }}
            >
              <Pencil aria-hidden="true" />
              <span>改名 / 调整父级</span>
            </button>
            <button
              type="button"
              className="tag-action-menu-item tag-action-menu-item--danger"
              disabled={busy}
              onClick={() => {
                onMenuOpenChange(null)
                onRequestDelete(node)
              }}
            >
              <Trash2 aria-hidden="true" />
              <span>删除</span>
            </button>
          </PopoverContent>
        </Popover>

        <button
          type="button"
          className="tag-mgr-more"
          aria-label={`操作标签「${node.name}」`}
          aria-expanded={menuOpen}
          disabled={busy}
          onClick={() => onMenuOpenChange(menuOpen ? null : node.id)}
        >
          <MoreHorizontal aria-hidden="true" />
        </button>
      </div>

      {node.hasChildren && expanded ? (
        <div className="tag-mgr-children">
          {node.children.map((child) => (
            <TagNodeRow
              key={child.id}
              node={child}
              selected={selected}
              expandedIds={expandedIds}
              menuTagId={menuTagId}
              busy={busy}
              onToggleSelect={onToggleSelect}
              onToggleExpand={onToggleExpand}
              onMenuOpenChange={onMenuOpenChange}
              onStartCreateChild={onStartCreateChild}
              onToggleHidden={onToggleHidden}
              onStartEdit={onStartEdit}
              onRequestDelete={onRequestDelete}
            />
          ))}
        </div>
      ) : null}
    </div>
  )
}
