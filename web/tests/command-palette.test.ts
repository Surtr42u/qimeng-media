import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { STATIC_COMMANDS } from '../src/lib/command-palette'
import {
  ALBUMS_PATH,
  DATA_PATH,
  HOME_PATH,
  MAINTENANCE_DUPLICATES_PATH,
  MAINTENANCE_FILES_PATH,
  MAINTENANCE_LOGS_PATH,
  MAINTENANCE_PATH,
  MAINTENANCE_TRASH_PATH,
  MAINTENANCE_UPLOAD_PATH,
  MINE_PATH,
  SETTINGS_PATH,
} from '../src/lib/route-keys'

describe('CommandPalette 组件契约', () => {
  it('覆盖全部约定页面跳转与快捷动作', () => {
    const targets = new Set(STATIC_COMMANDS.map((c) => c.to).filter(Boolean))
    for (const path of [
      HOME_PATH,
      `${HOME_PATH}?tab=cos`,
      `${HOME_PATH}?tab=hot`,
      ALBUMS_PATH,
      MINE_PATH,
      DATA_PATH,
      MAINTENANCE_PATH,
      MAINTENANCE_FILES_PATH,
      MAINTENANCE_UPLOAD_PATH,
      MAINTENANCE_DUPLICATES_PATH,
      MAINTENANCE_TRASH_PATH,
      MAINTENANCE_LOGS_PATH,
      SETTINGS_PATH,
    ]) {
      expect(targets.has(path), path).toBe(true)
    }
    const actions = new Set(STATIC_COMMANDS.map((c) => c.actionKey).filter(Boolean))
    expect(actions.has('toggle-theme')).toBe(true)
    expect(actions.has('refresh')).toBe(true)
  })

  it('复用 radix-ui Dialog 与统一 overlay-dismiss 关闭栈，零外部命令库依赖，且守住输入态与全屏隔离', () => {
    const source = readFileSync(new URL('../src/components/shell/CommandPalette.tsx', import.meta.url), 'utf8')
    expect(source).toContain("from 'radix-ui'")
    expect(source).toContain('useOverlayDismiss')
    expect(source).toContain('dismissTopOverlay')
    expect(source).toContain('exact: true')
    expect(source).toContain('isEditableTarget')
    expect(source).toContain('.art-fullscreen-web')
    expect(source).toContain('className="command-palette"')
  })
})
