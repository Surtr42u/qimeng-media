import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

describe('CommandPalette 组件契约', () => {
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
