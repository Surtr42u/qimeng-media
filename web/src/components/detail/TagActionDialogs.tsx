/**
 * 标签管理子弹窗（T-03 / ADR-0060）：
 * - TagEditDialog：改名 / 调整父级（含 clearParent: true 升级顶级，自动限制 ≤3 级、排除自身与子孙）；
 * - TagDeleteDialog：删除有子标签的父标签 3 选 1 引导弹窗（推荐转隐标签 / promote 升级 / cascade 含二次确认）。
 */

import { useMemo, useState } from 'react'
import { Dialog } from 'radix-ui'
import { AlertTriangle, EyeOff, FolderUp, Trash2 } from 'lucide-react'
import type { Tag, TagScope } from '@/api/generated'
import { Select, SelectContent, SelectItem, SelectTrigger } from '@/components/ui/select'
import { useOverlayDismiss } from '@/hooks/use-overlay-dismiss'
import { blockWindowMaximize } from '@/lib/desktop-window'
import { dismissTopOverlay } from '@/lib/overlay-dismiss'
import { getValidParentOptions, type TagHasChildrenDetails } from '@/lib/tag-tree'

const ROOT_PARENT_VALUE = '__ROOT__'

export interface TagEditDialogProps {
  tag: Tag
  allPool: readonly Tag[]
  scope: TagScope
  busy: boolean
  onClose: () => void
  onSubmit: (payload: { name: string; parentId?: string; clearParent?: boolean }) => void
}

export function TagEditDialog({ tag, allPool, scope, busy, onClose, onSubmit }: TagEditDialogProps) {
  const [name, setName] = useState(tag.name ?? '')
  const initialParent = tag.parentId ?? ROOT_PARENT_VALUE
  const [parentValue, setParentValue] = useState(initialParent)

  const parentOptions = useMemo(
    () => (tag.id ? getValidParentOptions(allPool, scope, tag.id) : []),
    [allPool, scope, tag.id],
  )

  useOverlayDismiss(true, () => {
    blockWindowMaximize()
    if (!busy) onClose()
    return true
  })

  const trimmed = name.trim()
  const handleSave = () => {
    if (!trimmed || busy) return
    if (parentValue === initialParent) {
      onSubmit({ name: trimmed })
    } else if (parentValue === ROOT_PARENT_VALUE) {
      onSubmit({ name: trimmed, clearParent: true })
    } else {
      onSubmit({ name: trimmed, parentId: parentValue })
    }
  }

  return (
    <Dialog.Root open onOpenChange={(next) => { if (!next && !busy) onClose() }}>
      <Dialog.Portal>
        <Dialog.Overlay className="detail-dialog-overlay" />
        <Dialog.Content
          className="detail-dialog detail-dialog--tag-sub"
          onEscapeKeyDown={(event) => {
            event.preventDefault()
            event.stopPropagation()
            dismissTopOverlay()
          }}
        >
          <Dialog.Title className="detail-dialog-title">编辑标签</Dialog.Title>
          <Dialog.Description className="detail-dialog-desc">
            修改名称或调整父级（同域最多 3 级，选择「无」可升级为顶级标签）。
          </Dialog.Description>
          <div className="tag-edit-form">
            <label className="settings-field">
              <span>标签名称</span>
              <input
                className="tag-input"
                value={name}
                disabled={busy}
                placeholder="输入标签名"
                onChange={(e) => setName(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') handleSave()
                }}
              />
            </label>
            <div className="settings-field">
              <span>上级标签</span>
              <Select value={parentValue} onValueChange={setParentValue} disabled={busy}>
                <SelectTrigger aria-label="选择上级标签" placeholder="无（顶级标签）" />
                <SelectContent>
                  <SelectItem value={ROOT_PARENT_VALUE}>无（顶级标签）</SelectItem>
                  {parentOptions.map((opt) => (
                    <SelectItem key={opt.id} value={opt.id}>
                      {opt.pathLabel}{opt.hidden ? '（隐）' : ''}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          <div className="detail-dialog-foot">
            <button type="button" className="confirm-btn confirm-btn--cancel" disabled={busy} onClick={onClose}>
              取消
            </button>
            <button
              type="button"
              className="confirm-btn confirm-btn--primary"
              disabled={busy || trimmed === ''}
              onClick={handleSave}
            >
              {busy ? '保存中…' : '保存修改'}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

export interface TagDeleteDialogProps {
  tag: Tag
  details: TagHasChildrenDetails
  busy: boolean
  onClose: () => void
  onHide: () => void
  onPromote: () => void
  onCascade: () => void
}

export function TagDeleteDialog({
  tag,
  details,
  busy,
  onClose,
  onHide,
  onPromote,
  onCascade,
}: TagDeleteDialogProps) {
  const [cascadeConfirm, setCascadeConfirm] = useState(false)
  const alreadyHidden = Boolean(tag.hidden)

  useOverlayDismiss(true, () => {
    blockWindowMaximize()
    if (!busy) {
      if (cascadeConfirm) setCascadeConfirm(false)
      else onClose()
    }
    return true
  })

  return (
    <Dialog.Root open onOpenChange={(next) => { if (!next && !busy) onClose() }}>
      <Dialog.Portal>
        <Dialog.Overlay className="detail-dialog-overlay" />
        <Dialog.Content
          className="detail-dialog detail-dialog--tag-delete"
          onEscapeKeyDown={(event) => {
            event.preventDefault()
            event.stopPropagation()
            dismissTopOverlay()
          }}
        >
          <Dialog.Title className="detail-dialog-title">
            删除父标签「{tag.name}」
          </Dialog.Title>
          <Dialog.Description className="detail-dialog-desc">
            该标签下有 {details.childCount} 个子标签，关联约 {details.affectedAssetCount} 个资产。请选择处理方式（不会删除媒体文件）。
          </Dialog.Description>

          {cascadeConfirm ? (
            <div className="tag-delete-warning" role="alert">
              <AlertTriangle aria-hidden="true" />
              <div>
                <strong>确认连同全部子孙标签删除？</strong>
                <p>
                  将永久移除「{tag.name}」及其 {details.childCount} 个直接子标签和所有后代标签，并清理约 {details.affectedAssetCount} 个资产上的相关标签关联。此操作不可撤销。
                </p>
              </div>
            </div>
          ) : (
            <div className="tag-delete-options">
              <button
                type="button"
                className="tag-delete-option tag-delete-option--recommended"
                disabled={busy || alreadyHidden}
                onClick={onHide}
              >
                <EyeOff aria-hidden="true" />
                <span>
                  <strong>
                    转为隐标签继续使用
                    <em className="tag-rec-badge">{alreadyHidden ? '当前已隐藏' : '推荐'}</em>
                  </strong>
                  <small>默认在筛选和选择器中隐藏，保留完整层级、搜索与推荐权重</small>
                </span>
              </button>
              <button
                type="button"
                className="tag-delete-option"
                disabled={busy}
                onClick={onPromote}
              >
                <FolderUp aria-hidden="true" />
                <span>
                  <strong>仅删父标签，子标签升级为上一级/顶级</strong>
                  <small>保留所有子标签及其资产关联，仅移除「{tag.name}」自身</small>
                </span>
              </button>
              <button
                type="button"
                className="tag-delete-option tag-delete-option--danger"
                disabled={busy}
                onClick={() => setCascadeConfirm(true)}
              >
                <Trash2 aria-hidden="true" />
                <span>
                  <strong>连同全部子孙标签一起删除</strong>
                  <small>影响约 {details.affectedAssetCount} 个资产的标签关联，需二次确认</small>
                </span>
              </button>
            </div>
          )}

          <div className="detail-dialog-foot">
            {cascadeConfirm ? (
              <>
                <button
                  type="button"
                  className="confirm-btn confirm-btn--cancel"
                  disabled={busy}
                  onClick={() => setCascadeConfirm(false)}
                >
                  返回选择
                </button>
                <button
                  type="button"
                  className="confirm-btn confirm-btn--danger"
                  disabled={busy}
                  onClick={onCascade}
                >
                  {busy ? '正在删除…' : '确认连同子孙删除'}
                </button>
              </>
            ) : (
              <button
                type="button"
                className="confirm-btn confirm-btn--cancel"
                disabled={busy}
                onClick={onClose}
              >
                取消
              </button>
            )}
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
