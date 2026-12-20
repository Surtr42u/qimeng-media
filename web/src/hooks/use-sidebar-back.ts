import { useLocation, useNavigate } from 'react-router'
import { performAppBack } from '@/lib/navigation-back'
import { HOME_PATH } from '@/lib/route-keys'

/**
 * 侧栏返回（BL-NAV-1）：与 AppShell、管理子页、编辑页、榜单页及桌面壳侧键
 * 共享 lib/navigation-back.ts 单源历史栈。首页是返回终点；直达/刷新无前序历史时
 * 显式回落首页（与现有 e2e 契约一致），不退出应用。
 */
export function useSidebarBack() {
  const { pathname, search, state } = useLocation()
  const navigate = useNavigate()
  const atHome = pathname === HOME_PATH

  return {
    atHome,
    back() {
      performAppBack({ navigate, pathname, search, state, fallbackPath: HOME_PATH })
    },
  }
}
