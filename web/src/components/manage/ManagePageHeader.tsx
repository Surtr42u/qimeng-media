import type { MouseEvent, ReactNode } from 'react'
import { ArrowLeft } from 'lucide-react'
import { Link, useLocation, useNavigate } from 'react-router'
import { manageReturn } from '@/lib/manage-origin'
import { canGoBackInApp, performAppBack } from '@/lib/navigation-back'

/**
 * 管理子页共用定位/返回入口（BL-NAV-1）：
 * - 显式传入 backTo 时尊重覆盖地址；
 * - 未传 backTo 且存在壳内前序历史时，普通左键优先走统一真返回（navigate(-1)），
 *   避免从维护总览或其他页面进入却硬跳 /app/maintenance/files；
 * - 链接 href/文案保留 origin 兜底以兼容刷新直达与中键新标签。
 */
export function ManagePageHeader({ title, description, backTo, backLabel, preferHistoryBack = false, actions }: {
  title: string; description: string; backTo?: string; backLabel?: string; preferHistoryBack?: boolean; actions?: ReactNode
}) {
  const { pathname, search, state } = useLocation()
  const navigate = useNavigate()
  const origin = manageReturn(search)
  const target = backTo ?? origin.path

  const handleBackClick = (event: MouseEvent<HTMLAnchorElement>): void => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return
    if (preferHistoryBack) {
      event.preventDefault()
      performAppBack({ navigate, pathname, search, state, fallbackPath: target })
      return
    }
    if (backTo || !canGoBackInApp()) return
    event.preventDefault()
    performAppBack({ navigate, pathname, search, state, fallbackPath: origin.path })
  }

  return <header className="manage-page-head">
    <Link className="manage-back" to={target} onClick={handleBackClick}><ArrowLeft aria-hidden="true" />{backLabel ?? origin.label}</Link>
    <div className="manage-heading"><div><h2>{title}</h2><p>{description}</p></div>{actions && <div className="manage-actions">{actions}</div>}</div>
  </header>
}

export function ManageQueryError({ children, retry, busy = false }: { children: ReactNode; retry: () => void; busy?: boolean }) {
  return <div className="manage-notice manage-notice--warning" role="alert"><span>{children}</span><button className="pill" type="button" onClick={retry} disabled={busy}>重新读取</button></div>
}
