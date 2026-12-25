/**
 * 详情页作用域锁定标签管理弹窗（T-03 / ADR-0060）：
 * - 严格锁定当前资产所属 scope（视频池 / 图集池）；
 * - 树形渐进展开 + 勾子补祖 / 取消父联删子；
 * - 角落「显示隐藏」开关，默认隐藏 hidden=true（但底层仍读取完整同域池以校验层级与删父）；
 * - 支持新建顶级标签或指定父标签新建子标签（校验最多 3 级）；
 * - 每标签支持更多按钮 / 右键菜单：新建子标签、设为/取消隐标签、改名/调父级、删除（含 3 选 1 弹窗）。
 */

import { useMemo, useState } from 'react'
import { Dialog } from 'radix-ui'
import { Eye, EyeOff } from 'lucide-react'
import { toast } from 'sonner'
import type { Tag, TagScope } from '@/api/generated'
import { ConfirmDialog } from '@/components/ui/confirm-dialog'
import { Select, SelectContent, SelectItem, SelectTrigger } from '@/components/ui/select'
import { useReplaceAssetTags } from '@/hooks/use-assets'
import { useOverlayDismiss } from '@/hooks/use-overlay-dismiss'
import { useCreateTag, useDeleteTag, useTags, useUpdateTag } from '@/hooks/use-tags'
import { batchFailureReason } from '@/lib/batch'
import { blockWindowMaximize } from '@/lib/desktop-window'
import { dismissTopOverlay } from '@/lib/overlay-dismiss'
import {
  buildTagTree,
  collectAncestorIds,
  collectTagSubtreeIds,
  countDirectChildren,
  getValidParentOptions,
  parseTagHasChildrenError,
  tagScopeLabel,
  toggleTagSelection,
  type TagHasChildrenDetails,
  type TagTreeNode,
} from '@/lib/tag-tree'
import { TagDeleteDialog, TagEditDialog } from './TagActionDialogs'
import { TagNodeRow } from './TagNodeRow'

const ROOT_PARENT_VALUE = '__ROOT__'

interface PendingDeleteState {
  tag: Tag
  details: TagHasChildrenDetails
}

export function TagManageDialog({
  assetId,
  scope,
  tags,
  onClose,
}: {
  assetId: string
  scope: TagScope
  tags: readonly Tag[]
  onClose: () => void
}) {
  // 拉取同域完整池（含隐标签），确保深度/子孙校验准确且切换「显示隐藏」零闪烁
  const { data: allPool = [] } = useTags({ scope, includeHidden: true })
  const createTag = useCreateTag()
  const updateTag = useUpdateTag()
  const deleteTag = useDeleteTag()
  const replaceTags = useReplaceAssetTags()
  const busy = replaceTags.isPending || createTag.isPending || updateTag.isPending || deleteTag.isPending

  const [selected, setSelected] = useState<string[]>(() =>
    tags.map((t) => t.id).filter((v): v is string => Boolean(v)),
  )
  const [showHidden, setShowHidden] = useState(false)
  const [expandedIds, setExpandedIds] = useState<Set<string>>(() => new Set())
  const [menuTagId, setMenuTagId] = useState<string | null>(null)
  const [draft, setDraft] = useState('')
  const [createParentValue, setCreateParentValue] = useState(ROOT_PARENT_VALUE)
  const [editingTag, setEditingTag] = useState<Tag | null>(null)
  const [leafDeleteTag, setLeafDeleteTag] = useState<Tag | null>(null)
  const [parentDelete, setParentDelete] = useState<PendingDeleteState | null>(null)

  const tree = useMemo(
    () => buildTagTree(allPool, { scope, includeHidden: showHidden }),
    [allPool, scope, showHidden],
  )
  const createParentOptions = useMemo(() => getValidParentOptions(allPool, scope), [allPool, scope])
  const hiddenSelectedCount = useMemo(() => {
    if (showHidden) return 0
    const hiddenSet = new Set(allPool.filter((t) => t.hidden && t.id).map((t) => t.id!))
    return selected.filter((id) => hiddenSet.has(id)).length
  }, [allPool, selected, showHidden])

  useOverlayDismiss(true, () => {
    blockWindowMaximize()
    if (menuTagId !== null) {
      setMenuTagId(null)
      return true
    }
    if (!busy) onClose()
    return true
  })

  const toggleExpand = (id: string) =>
    setExpandedIds((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })

  const toggleSelect = (id: string) => setSelected((prev) => toggleTagSelection(allPool, prev, id))

  const create = () => {
    const name = draft.trim()
    if (!name || busy) return
    const parentId = createParentValue === ROOT_PARENT_VALUE ? null : createParentValue
    createTag.mutate(
      { name, scope, parentId, hidden: false },
      {
        onSuccess: (created) => {
          const id = created?.id
          if (id) {
            setSelected((prev) => {
              const next = new Set(prev)
              next.add(id)
              if (parentId) {
                next.add(parentId)
                for (const ancId of collectAncestorIds(allPool, parentId)) next.add(ancId)
              }
              return [...next]
            })
            if (parentId) {
              setExpandedIds((prev) => new Set(prev).add(parentId))
            }
          }
          setDraft('')
          toast.success(`已新建标签「${name}」`)
        },
        onError: (err) => toast.error(`新建标签失败：${batchFailureReason(err)}`),
      },
    )
  }

  const toggleHidden = (node: TagTreeNode) => {
    updateTag.mutate(
      { tagId: node.id, body: { hidden: !node.hidden } },
      {
        onSuccess: () => toast.success(node.hidden ? `已取消隐藏「${node.name}」` : `已将「${node.name}」设为隐标签`),
        onError: (err) => toast.error(`更新标签失败：${batchFailureReason(err)}`),
      },
    )
  }

  const submitEdit = (payload: { name: string; parentId?: string; clearParent?: boolean }) => {
    if (!editingTag?.id) return
    updateTag.mutate(
      { tagId: editingTag.id, body: payload },
      {
        onSuccess: () => {
          toast.success('标签已更新')
          if (payload.parentId) {
            setExpandedIds((prev) => new Set(prev).add(payload.parentId!))
          }
          setEditingTag(null)
        },
        onError: (err) => toast.error(`更新标签失败：${batchFailureReason(err)}`),
      },
    )
  }

  const requestDelete = (node: TagTreeNode) => {
    const localChildCount = countDirectChildren(allPool, node.id)
    if (localChildCount === 0) {
      setLeafDeleteTag(node.raw)
      return
    }
    deleteTag.mutate(
      { tagId: node.id },
      {
        onSuccess: () => {
          setSelected((prev) => prev.filter((id) => id !== node.id))
          toast.success(`已删除标签「${node.name}」`)
        },
        onError: (err) => {
          const details = parseTagHasChildrenError(err)
          if (details) {
            setParentDelete({ tag: node.raw, details })
            return
          }
          toast.error(`读取子标签影响范围失败：${batchFailureReason(err)}`)
        },
      },
    )
  }

  const confirmLeafDelete = () => {
    const tag = leafDeleteTag
    if (!tag?.id) return
    const tagId = tag.id
    deleteTag.mutate(
      { tagId },
      {
        onSuccess: () => {
          setSelected((prev) => prev.filter((id) => id !== tagId))
          setLeafDeleteTag(null)
          toast.success(`已删除标签「${tag.name ?? ''}」`)
        },
        onError: (err) => {
          const details = parseTagHasChildrenError(err)
          if (details) {
            setLeafDeleteTag(null)
            setParentDelete({ tag, details })
            return
          }
          toast.error(`删除标签失败：${batchFailureReason(err)}`)
        },
      },
    )
  }

  const executeParentPolicy = (policy: 'hide' | 'promote' | 'cascade') => {
    const pending = parentDelete
    if (!pending?.tag.id) return
    const tagId = pending.tag.id
    const tagName = pending.tag.name ?? ''
    if (policy === 'hide') {
      updateTag.mutate(
        { tagId, body: { hidden: true } },
        {
          onSuccess: () => {
            setParentDelete(null)
            toast.success(`已将「${tagName}」转为隐标签`)
          },
          onError: (err) => toast.error(`转为隐标签失败：${batchFailureReason(err)}`),
        },
      )
      return
    }
    deleteTag.mutate(
      { tagId, childPolicy: policy },
      {
        onSuccess: () => {
          const removeSet =
            policy === 'cascade' ? collectTagSubtreeIds(allPool, tagId) : new Set([tagId])
          setSelected((prev) => prev.filter((id) => !removeSet.has(id)))
          setParentDelete(null)
          toast.success(
            policy === 'cascade'
              ? `已连同子孙删除「${tagName}」`
              : `已删除「${tagName}」，子标签已升级`,
          )
        },
        onError: (err) => toast.error(`删除标签失败：${batchFailureReason(err)}`),
      },
    )
  }

  const save = () => {
    replaceTags.mutate(
      { assetId, tagIds: selected },
      {
        onSuccess: () => {
          toast.success('标签已保存')
          onClose()
        },
        onError: (err) => toast.error(`标签保存失败：${batchFailureReason(err)}`),
      },
    )
  }

  return (
    <>
      <Dialog.Root open onOpenChange={(next) => { if (!next && !busy) onClose() }}>
        <Dialog.Portal>
          <Dialog.Overlay className="detail-dialog-overlay" />
          <Dialog.Content
            className="detail-dialog detail-dialog--tag-mgr"
            onEscapeKeyDown={(event) => {
              event.preventDefault()
              event.stopPropagation()
              dismissTopOverlay()
            }}
          >
            <div className="tag-mgr-head">
              <div>
                <Dialog.Title className="detail-dialog-title">
                  标签管理
                  <span className="tag-scope-badge">{tagScopeLabel(scope)}池</span>
                </Dialog.Title>
                <Dialog.Description className="detail-dialog-desc">
                  勾子标签自动补齐祖先，取消父标签联动取消子孙；右键或点 ⋯ 管理标签。
                </Dialog.Description>
              </div>
              <button
                type="button"
                className={`tag-hidden-toggle${showHidden ? ' active' : ''}`}
                aria-pressed={showHidden}
                onClick={() => setShowHidden((v) => !v)}
              >
                {showHidden ? <Eye aria-hidden="true" /> : <EyeOff aria-hidden="true" />}
                显示隐藏
              </button>
            </div>

            <div className="detail-dialog-body tag-mgr-tree">
              {tree.map((node) => (
                <TagNodeRow
                  key={node.id}
                  node={node}
                  selected={selected}
                  expandedIds={expandedIds}
                  menuTagId={menuTagId}
                  busy={busy}
                  onToggleSelect={toggleSelect}
                  onToggleExpand={toggleExpand}
                  onMenuOpenChange={setMenuTagId}
                  onStartCreateChild={(target) => {
                    setCreateParentValue(target.id)
                    setExpandedIds((prev) => new Set(prev).add(target.id))
                  }}
                  onToggleHidden={toggleHidden}
                  onStartEdit={(target) => setEditingTag(target.raw)}
                  onRequestDelete={requestDelete}
                />
              ))}
              {tree.length === 0 ? <p className="grid-empty">当前标签池暂无标签</p> : null}
            </div>

            {hiddenSelectedCount > 0 ? (
              <p className="tag-mgr-note">另有 {hiddenSelectedCount} 个已挂载隐标签，保存时会保留。</p>
            ) : null}

            <div className="tag-newrow tag-newrow--tree">
              <div className="tag-parent-picker">
                <Select value={createParentValue} onValueChange={setCreateParentValue} disabled={busy}>
                  <SelectTrigger aria-label="选择新标签父级" placeholder="顶级标签" />
                  <SelectContent>
                    <SelectItem value={ROOT_PARENT_VALUE}>顶级标签</SelectItem>
                    {createParentOptions.map((opt) => (
                      <SelectItem key={opt.id} value={opt.id}>
                        {opt.pathLabel}{opt.hidden ? '（隐）' : ''}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <input
                className="tag-input"
                value={draft}
                disabled={busy}
                placeholder={createParentValue === ROOT_PARENT_VALUE ? '新建顶级标签，回车确认' : '新建子标签，回车确认'}
                onChange={(e) => setDraft(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') create()
                }}
              />
              <button type="button" className="confirm-btn confirm-btn--cancel" disabled={busy} onClick={create}>
                新建
              </button>
            </div>

            <div className="detail-dialog-foot">
              <button type="button" className="confirm-btn confirm-btn--cancel" disabled={busy} onClick={onClose}>
                取消
              </button>
              <button type="button" className="confirm-btn confirm-btn--primary" disabled={busy} onClick={save}>
                {replaceTags.isPending ? '保存中…' : '保存'}
              </button>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>

      {editingTag ? (
        <TagEditDialog
          tag={editingTag}
          allPool={allPool}
          scope={scope}
          busy={updateTag.isPending}
          onClose={() => setEditingTag(null)}
          onSubmit={submitEdit}
        />
      ) : null}

      <ConfirmDialog
        open={leafDeleteTag !== null}
        title={`删除标签「${leafDeleteTag?.name ?? ''}」？`}
        description="将移除该标签及其在所有资产上的关联（不会删除媒体文件）。"
        confirmText={deleteTag.isPending ? '正在删除…' : '删除'}
        cancelText="取消"
        danger
        busy={deleteTag.isPending}
        keepOpenOnConfirm
        onConfirm={confirmLeafDelete}
        onOpenChange={(next) => { if (!next && !deleteTag.isPending) setLeafDeleteTag(null) }}
      />

      {parentDelete ? (
        <TagDeleteDialog
          tag={parentDelete.tag}
          details={parentDelete.details}
          busy={deleteTag.isPending || updateTag.isPending}
          onClose={() => setParentDelete(null)}
          onHide={() => executeParentPolicy('hide')}
          onPromote={() => executeParentPolicy('promote')}
          onCascade={() => executeParentPolicy('cascade')}
        />
      ) : null}
    </>
  )
}
