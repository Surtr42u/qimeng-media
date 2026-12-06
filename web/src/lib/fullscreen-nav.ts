/**
 * 统一窗口全屏视频键盘快捷键判定（D-20 #5 方案 A，纯函数零 DOM 依赖）。
 *
 * 按键冲突权衡说明：
 * - 非全屏（普通详情小窗）或无批次上下文（直达视频）时：不拦截 `←/→`，保留
 *   ArtPlayer 原生 5 秒快进/快退；
 * - 处于网页/系统全屏且存在批次上下文（`hasNav`）时：
 *   - 裸 `←/→`（及 `PageUp/PageDown`）与图片查看器保持 1:1 一致，切换上一件/下一件
 *     （在捕获阶段拦截并阻止 ArtPlayer 同帧再快进/快退；边界项吞掉同向方向键以免
 *     在第一件按 `←` 突然变成倒退）；
 *   - `Shift + ←/→` 保留视频 5 秒快退/快进；
 * - 焦点在输入控件（`isEditableTarget`）或播放器菜单/设置打开（`isMenuOpen`）时不劫持。
 */

export const VIDEO_FULLSCREEN_SEEK_SECONDS = 5

export interface VideoFullscreenKeyInput {
  key: string
  shiftKey: boolean
  altKey: boolean
  ctrlKey: boolean
  metaKey: boolean
  isWebFullscreen: boolean
  isNativeFullscreen: boolean
  hasNav: boolean
  canPrev: boolean
  canNext: boolean
  isEditableTarget: boolean
  isMenuOpen: boolean
}

export type VideoFullscreenKeyAction =
  | { type: 'exit' }
  | { type: 'prev' }
  | { type: 'next' }
  | { type: 'seek'; deltaSeconds: number }
  | { type: 'consume' }
  | null

export function resolveVideoFullscreenKeyAction(
  input: VideoFullscreenKeyInput,
): VideoFullscreenKeyAction {
  if (input.altKey || input.ctrlKey || input.metaKey) return null
  if (input.isEditableTarget) return null
  if (!input.isWebFullscreen && !input.isNativeFullscreen) return null
  if (input.isMenuOpen) return null

  if (input.key === 'Escape') {
    return input.isWebFullscreen ? { type: 'exit' } : null
  }
  if (!input.hasNav) return null

  if (input.shiftKey) {
    if (input.key === 'ArrowLeft') {
      return { type: 'seek', deltaSeconds: -VIDEO_FULLSCREEN_SEEK_SECONDS }
    }
    if (input.key === 'ArrowRight') {
      return { type: 'seek', deltaSeconds: VIDEO_FULLSCREEN_SEEK_SECONDS }
    }
    return null
  }

  if (input.key === 'ArrowLeft' || input.key === 'PageUp') {
    return input.canPrev ? { type: 'prev' } : { type: 'consume' }
  }
  if (input.key === 'ArrowRight' || input.key === 'PageDown') {
    return input.canNext ? { type: 'next' } : { type: 'consume' }
  }
  return null
}
