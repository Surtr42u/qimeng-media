import { describe, expect, it } from 'vitest'
import {
  VIDEO_FULLSCREEN_SEEK_SECONDS,
  resolveVideoFullscreenKeyAction,
  type VideoFullscreenKeyInput,
} from './fullscreen-nav'

function baseInput(overrides: Partial<VideoFullscreenKeyInput> = {}): VideoFullscreenKeyInput {
  return {
    key: 'ArrowRight',
    shiftKey: false,
    altKey: false,
    ctrlKey: false,
    metaKey: false,
    isWebFullscreen: true,
    isNativeFullscreen: false,
    hasNav: true,
    canPrev: true,
    canNext: true,
    isEditableTarget: false,
    isMenuOpen: false,
    ...overrides,
  }
}

describe('resolveVideoFullscreenKeyAction', () => {
  it('非全屏、输入框聚焦或菜单打开时不劫持快捷键', () => {
    expect(resolveVideoFullscreenKeyAction(baseInput({ isWebFullscreen: false }))).toBeNull()
    expect(resolveVideoFullscreenKeyAction(baseInput({ isEditableTarget: true }))).toBeNull()
    expect(resolveVideoFullscreenKeyAction(baseInput({ isMenuOpen: true }))).toBeNull()
    expect(resolveVideoFullscreenKeyAction(baseInput({ ctrlKey: true }))).toBeNull()
    expect(resolveVideoFullscreenKeyAction(baseInput({ altKey: true }))).toBeNull()
  })

  it('无批次上下文时保留 ArtPlayer 原生左右键快进/快退，但保留 Esc 退出网页全屏', () => {
    expect(resolveVideoFullscreenKeyAction(baseInput({ hasNav: false, key: 'ArrowLeft' }))).toBeNull()
    expect(resolveVideoFullscreenKeyAction(baseInput({ hasNav: false, key: 'ArrowRight' }))).toBeNull()
    expect(resolveVideoFullscreenKeyAction(baseInput({ hasNav: false, key: 'Escape' }))).toEqual({ type: 'exit' })
  })

  it('网页全屏有批次上下文时：←/→ 与 PageUp/PageDown 切换作品，边界吞键防误快进', () => {
    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'ArrowLeft' }))).toEqual({ type: 'prev' })
    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'ArrowRight' }))).toEqual({ type: 'next' })
    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'PageUp' }))).toEqual({ type: 'prev' })
    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'PageDown' }))).toEqual({ type: 'next' })

    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'ArrowLeft', canPrev: false }))).toEqual({ type: 'consume' })
    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'ArrowRight', canNext: false }))).toEqual({ type: 'consume' })
  })

  it('Shift + ←/→ 保留 5 秒快退/快进', () => {
    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'ArrowLeft', shiftKey: true }))).toEqual({
      type: 'seek',
      deltaSeconds: -VIDEO_FULLSCREEN_SEEK_SECONDS,
    })
    expect(resolveVideoFullscreenKeyAction(baseInput({ key: 'ArrowRight', shiftKey: true }))).toEqual({
      type: 'seek',
      deltaSeconds: VIDEO_FULLSCREEN_SEEK_SECONDS,
    })
  })

  it('系统原生全屏下不把 Esc 当网页全屏退出（交浏览器处理）', () => {
    expect(
      resolveVideoFullscreenKeyAction(baseInput({ isWebFullscreen: false, isNativeFullscreen: true, key: 'Escape' })),
    ).toBeNull()
    expect(
      resolveVideoFullscreenKeyAction(baseInput({ isWebFullscreen: false, isNativeFullscreen: true, key: 'ArrowRight' })),
    ).toEqual({ type: 'next' })
  })
})
