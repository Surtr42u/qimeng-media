import { useRef, useState, type ChangeEvent } from 'react'
import { FileUp } from 'lucide-react'
import { Dialog } from 'radix-ui'
import { toast } from 'sonner'
import type { AssetDetail } from '@/api/generated'
import { useRefreshAssetDetail, useReplaceAssetContent } from '@/hooks/use-file-ops'
import { useOverlayDismiss } from '@/hooks/use-overlay-dismiss'
import { batchFailureReason } from '@/lib/batch'
import { blockWindowMaximize } from '@/lib/desktop-window'
import { formatBytes } from '@/lib/format'
import { dismissTopOverlay } from '@/lib/overlay-dismiss'

/**
 * 替换文件时若所选文件扩展名与原件不同，自动以原文件名主干拼新扩展名预填，
 * 避免原名旧扩展名与新文件魔数不一致被拒绝；同扩展名留空以沿用原文件名。
 */
function suggestedReplaceFilename(currentName: string, pickedName: string): string {
  const curDot = currentName.lastIndexOf('.')
  const pickDot = pickedName.lastIndexOf('.')
  if (pickDot <= 0) return ''
  const pickExt = pickedName.slice(pickDot)
  const curExt = curDot > 0 ? currentName.slice(curDot) : ''
  if (curExt.toLowerCase() === pickExt.toLowerCase()) return ''
  const stem = curDot > 0 ? currentName.slice(0, curDot) : currentName
  return stem ? `${stem}${pickExt}` : pickedName
}

function replaceConflictKind(err: unknown): 'version' | 'target' | null {
  if (err === null || typeof err !== 'object') return null
  const value = err as { status?: unknown; code?: unknown }
  if (value.status !== 409) return null
  return value.code === 'TARGET_EXISTS' ? 'target' : 'version'
}

interface ReplaceAssetDialogProps {
  open: boolean
  asset: AssetDetail
  onClose: () => void
}

/** 详情页「替换原件」受控弹窗（条件挂载以在每次打开时重置选文件与冲突提示）。 */
export function ReplaceAssetDialog({ open, asset, onClose }: ReplaceAssetDialogProps) {
  const [file, setFile] = useState<File | null>(null)
  const [filename, setFilename] = useState('')
  const [conflictError, setConflictError] = useState<string | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const replaceMutation = useReplaceAssetContent()
  const refreshDetail = useRefreshAssetDetail()

  const currentFileName = asset.fileName ?? ''
  const expectedVersion = asset.contentVersion ?? 1
  const busy = replaceMutation.isPending || refreshing

  useOverlayDismiss(open, () => {
    blockWindowMaximize()
    if (!busy) onClose()
    return true
  })

  const onPickFile = (e: ChangeEvent<HTMLInputElement>): void => {
    const picked = e.target.files?.[0] ?? null
    e.target.value = ''
    if (!picked) return
    setFile(picked)
    setConflictError(null)
    setFilename(suggestedReplaceFilename(currentFileName, picked.name))
  }

  const handleRefresh = (): void => {
    const id = asset.id
    if (!id || busy) return
    setRefreshing(true)
    void refreshDetail(id)
      .then(() => {
        setConflictError(null)
        toast.info('已刷新最新资产版本，可重新提交替换')
      })
      .catch((err) => {
        toast.error(`刷新资产详情失败：${batchFailureReason(err)}`)
      })
      .finally(() => setRefreshing(false))
  }

  const submit = (): void => {
    const assetId = asset.id
    if (!assetId || !file || busy) return
    setConflictError(null)
    replaceMutation.mutate(
      {
        assetId,
        file,
        expectedContentVersion: expectedVersion,
        filename: filename.trim() || undefined,
      },
      {
        onSuccess: (res) => {
          toast.success(`「${res.fileName}」原件替换成功（旧原件已移入回收站）`)
          if (res.warnings.length > 0) {
            toast.warning(`替换提示：${res.warnings.join('；')}`)
          }
          onClose()
        },
        onError: (err) => {
          const kind = replaceConflictKind(err)
          if (kind === 'version') {
            const msg = `版本冲突（409）：${batchFailureReason(err)}。请先刷新资产详情后再提交。`
            setConflictError(msg)
            toast.error(msg)
            return
          }
          if (kind === 'target') {
            const msg = `目标文件名冲突（409）：${batchFailureReason(err)}，请修改保存文件名或刷新后重试。`
            setConflictError(msg)
            toast.error(msg)
            return
          }
          toast.error(`替换原件失败：${batchFailureReason(err)}`)
        },
      },
    )
  }

  if (!open) return null

  return (
    <Dialog.Root open onOpenChange={(next) => { if (!next && !busy) onClose() }}>
      <Dialog.Portal>
        <Dialog.Overlay className="detail-dialog-overlay" />
        <Dialog.Content
          className="detail-dialog move-dialog"
          onEscapeKeyDown={(event) => {
            event.preventDefault()
            event.stopPropagation()
            dismissTopOverlay()
          }}
        >
          <Dialog.Title className="detail-dialog-title">替换原件</Dialog.Title>
          <Dialog.Description className="detail-dialog-desc">
            当前原件：{currentFileName || '未命名'}（版本 v{expectedVersion}）。旧原件将移入回收站，保留浏览/收藏/标签/作者。
          </Dialog.Description>
          <div className="replace-dialog-body">
            <input
              ref={fileInputRef}
              type="file"
              hidden
              onChange={onPickFile}
              aria-label="选择用于替换的新原件文件"
            />
            <div className="replace-file-picker">
              <button
                type="button"
                className="pill"
                disabled={busy}
                onClick={() => fileInputRef.current?.click()}
              >
                <FileUp aria-hidden="true" />
                {file ? '重新选择文件' : '选择新原件'}
              </button>
              <span className="rank-note">
                {file ? `已选：${file.name}（${formatBytes(file.size)}）` : '尚未选择文件'}
              </span>
            </div>
            <label className="move-name-row">
              <span>保存文件名</span>
              <input
                className="tag-input"
                value={filename}
                disabled={busy}
                placeholder={currentFileName ? `留空沿用「${currentFileName}」` : '可选目标文件名（含扩展名）'}
                onChange={(e) => setFilename(e.target.value)}
              />
            </label>
            {conflictError ? (
              <div className="manage-notice manage-notice--warning" role="alert">
                <span>{conflictError}</span>
                <button type="button" className="pill" disabled={busy} onClick={handleRefresh}>
                  {refreshing ? '刷新中…' : '刷新资产详情'}
                </button>
              </div>
            ) : null}
          </div>
          <div className="detail-dialog-foot">
            <button type="button" className="confirm-btn confirm-btn--cancel" disabled={busy} onClick={onClose}>
              取消
            </button>
            <button
              type="button"
              className="confirm-btn confirm-btn--primary"
              disabled={!file || !asset.id || busy}
              onClick={submit}
            >
              {replaceMutation.isPending ? '正在替换…' : '确认替换'}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
