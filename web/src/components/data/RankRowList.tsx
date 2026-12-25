/**
 * 行式榜单列表（标签榜/作者榜，数据页与完整榜单页共用）。纯渲染组件：
 * 结构照原型 ul > li（.rank-name + 可选作用域轻徽标 + b 计数），点击行由调用方注入跳转集合子页。
 * key 优先使用稳定 id（如 tagId/authorId），避免跨 video/image 同名标签冲突。
 */

import { EmptyNote } from './EmptyNote'

export interface RankRow {
  id?: string
  name: string
  count: string
  badge?: string
}

export function RankRowList({
  rows,
  onSelect,
  onSelectRow,
}: {
  rows: RankRow[]
  onSelect?: (name: string) => void
  onSelectRow?: (row: RankRow) => void
}) {
  if (!rows.length) return <EmptyNote />
  const clickable = Boolean(onSelectRow ?? onSelect)
  const trigger = (row: RankRow): void => {
    if (onSelectRow) onSelectRow(row)
    else onSelect?.(row.name)
  }
  return (
    <ul>
      {rows.map((r) => (
        <li
          key={r.id ?? r.name}
          role={clickable ? 'button' : undefined}
          tabIndex={clickable ? 0 : undefined}
          onClick={clickable ? () => trigger(r) : undefined}
          onKeyDown={(event) => {
            if (clickable && (event.key === 'Enter' || event.key === ' ')) {
              event.preventDefault()
              trigger(r)
            }
          }}
        >
          <span className="rank-name">{r.name}</span>
          {r.badge ? <span className="rank-scope-badge">{r.badge}</span> : null}
          {r.count ? <b>{r.count}</b> : null}
        </li>
      ))}
    </ul>
  )
}
