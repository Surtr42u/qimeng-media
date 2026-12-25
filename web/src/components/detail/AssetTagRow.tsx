import { useState } from 'react'
import type { AssetDetailTag } from '@/api/generated'
import { provenanceNote } from '@/lib/provenance'
import { tagScopeForMediaType } from '@/lib/tag-tree'
import { TagManageDialog } from './TagManageDialog'

/**
 * 详情页标签行（B站式互动行下方）：当前已挂标签维持服务端关联时间倒序，
 * 「管理」弹窗严格锁定当前资产所属 scope（视频→video，图片/动图→image）。
 * 弹窗按 open 条件挂载，确保每次打开以当前资产标签复位。
 */
export function AssetTagRow({
  assetId,
  mediaType,
  tags,
}: {
  assetId: string
  mediaType?: string | null
  tags: AssetDetailTag[]
}) {
  const [open, setOpen] = useState(false)
  const scope = tagScopeForMediaType(mediaType) ?? 'video'

  return (
    <div className="detail-tags">
      {tags.map((t) => {
        const note = provenanceNote(t)
        return (
          <span className="pill" key={t.id ?? t.name} title={note ?? undefined}>
            {t.name}
            {note ? <span className="prov-note">{note}</span> : null}
          </span>
        )
      })}
      <button type="button" className="pill detail-tag-manage" onClick={() => setOpen(true)}>
        {tags.length > 0 ? '管理' : '+ 添加标签'}
      </button>

      {open ? (
        <TagManageDialog
          assetId={assetId}
          scope={scope}
          tags={tags}
          onClose={() => setOpen(false)}
        />
      ) : null}
    </div>
  )
}
