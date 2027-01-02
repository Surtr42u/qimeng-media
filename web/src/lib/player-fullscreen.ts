import type Artplayer from 'artplayer'
import { blockWindowMaximize, isEditableTarget } from './desktop-window'
import { resolveVideoFullscreenKeyAction } from './fullscreen-nav'
import { dismissTopOverlay } from './overlay-dismiss'

export interface FullscreenChromeState {
  position?: { index: number; total: number }
  hasPrev: boolean
  hasNext: boolean
}

export interface FullscreenChromeOptions extends FullscreenChromeState {
  onPrev: () => void
  onNext: () => void
  isMenuOpen: () => boolean
}

export interface FullscreenChromeHandle {
  update: (next: FullscreenChromeState) => void
  destroy: () => void
}

const FULLSCREEN_REVEAL_EDGE_PX = 100
const SVG_NS = 'http://www.w3.org/2000/svg'

/** 构造与 Lucide ChevronLeft / ChevronRight 一致的 22×22 矢量箭头。 */
function createChevronSvg(direction: 'prev' | 'next'): SVGSVGElement {
  const svg = document.createElementNS(SVG_NS, 'svg')
  svg.setAttribute('width', '22')
  svg.setAttribute('height', '22')
  svg.setAttribute('viewBox', '0 0 24 24')
  svg.setAttribute('fill', 'none')
  svg.setAttribute('stroke', 'currentColor')
  svg.setAttribute('stroke-width', '2')
  svg.setAttribute('stroke-linecap', 'round')
  svg.setAttribute('stroke-linejoin', 'round')
  svg.setAttribute('aria-hidden', 'true')
  const path = document.createElementNS(SVG_NS, 'path')
  path.setAttribute('d', direction === 'prev' ? 'm15 18-6-6 6-6' : 'm9 18 6-6-6-6')
  svg.appendChild(path)
  return svg
}

function createNavButton(direction: 'prev' | 'next'): HTMLButtonElement {
  const btn = document.createElement('button')
  btn.type = 'button'
  btn.className = `img-viewer__btn img-viewer__nav img-viewer__nav--${direction} video-fullscreen-nav`
  btn.setAttribute('aria-label', direction === 'prev' ? '上一件' : '下一件')
  btn.title = direction === 'prev' ? '上一件（←）' : '下一件（→）'
  btn.appendChild(createChevronSvg(direction))
  return btn
}

/**
 * ArtPlayer 5.4 全屏界面增强：
 * - 保留独立退出钮（`×`）与底边鼠标唤起控制栏；
 * - 叠加与图片查看器一致的序号指示 + 「上一件 / 下一件」浮层按钮；
 * - 接管捕获阶段全屏快捷键（规则在 lib/fullscreen-nav.ts）。
 */
export function attachFullscreenChrome(
  art: Artplayer,
  options: FullscreenChromeOptions,
): FullscreenChromeHandle {
  const player = art.template.$player
  const state: FullscreenChromeState = {
    position: options.position,
    hasPrev: options.hasPrev,
    hasNext: options.hasNext,
  }

  const counterEl = document.createElement('span')
  counterEl.className = 'img-viewer__counter video-fullscreen-counter'

  const prevBtn = createNavButton('prev')
  const nextBtn = createNavButton('next')

  const exitBtn = document.createElement('button')
  exitBtn.type = 'button'
  exitBtn.className = 'img-viewer__btn video-fullscreen-exit'
  exitBtn.setAttribute('aria-label', '退出全屏')
  exitBtn.setAttribute('data-no-maximize', 'true')
  exitBtn.title = '退出全屏（Esc）'
  exitBtn.textContent = '×'

  art.layers.add({ name: 'fullscreen-counter', html: counterEl })
  art.layers.add({ name: 'fullscreen-prev', html: prevBtn })
  art.layers.add({ name: 'fullscreen-next', html: nextBtn })
  art.layers.add({ name: 'fullscreen-exit', html: exitBtn })

  const sync = () => {
    const inFullscreen = art.fullscreen || art.fullscreenWeb
    exitBtn.hidden = !inFullscreen
    counterEl.hidden = !inFullscreen || !state.position
    counterEl.textContent = state.position ? `${state.position.index} / ${state.position.total}` : ''
    prevBtn.hidden = !inFullscreen || !state.hasPrev
    nextBtn.hidden = !inFullscreen || !state.hasNext
    player.classList.toggle('qimeng-paused', art.video.paused)
  }

  const exit = (event: Event) => {
    event.stopPropagation()
    blockWindowMaximize()
    if (art.fullscreen) art.fullscreen = false
    if (art.fullscreenWeb) art.fullscreenWeb = false
  }

  const stopBubble = (event: Event) => {
    event.stopPropagation()
  }
  const onExitPointerDown = (event: Event) => {
    event.stopPropagation()
    blockWindowMaximize()
  }
  const onPrevClick = (event: Event) => {
    event.stopPropagation()
    options.onPrev()
  }
  const onNextClick = (event: Event) => {
    event.stopPropagation()
    options.onNext()
  }

  const seekBy = (deltaSeconds: number) => {
    const duration = art.duration
    const current = Number.isFinite(art.currentTime) ? art.currentTime : 0
    const target =
      Number.isFinite(duration) && duration > 0
        ? Math.min(duration, Math.max(0, current + deltaSeconds))
        : Math.max(0, current + deltaSeconds)
    art.seek = target
  }

  const onKey = (event: KeyboardEvent) => {
    const action = resolveVideoFullscreenKeyAction({
      key: event.key,
      shiftKey: event.shiftKey,
      altKey: event.altKey,
      ctrlKey: event.ctrlKey,
      metaKey: event.metaKey,
      isWebFullscreen: art.fullscreenWeb,
      isNativeFullscreen: art.fullscreen,
      hasNav: state.hasPrev || state.hasNext,
      canPrev: state.hasPrev,
      canNext: state.hasNext,
      isEditableTarget: isEditableTarget(event.target) || isEditableTarget(document.activeElement),
      isMenuOpen: options.isMenuOpen(),
    })
    if (!action) return
    if (action.type === 'exit') {
      event.preventDefault()
      event.stopPropagation()
      if (!dismissTopOverlay()) exit(event)
      return
    }
    event.preventDefault()
    event.stopImmediatePropagation()
    if (action.type === 'prev') options.onPrev()
    else if (action.type === 'next') options.onNext()
    else if (action.type === 'seek') seekBy(action.deltaSeconds)
  }

  const reveal = (event: PointerEvent) => {
    if (event.pointerType !== 'mouse' || (!art.fullscreen && !art.fullscreenWeb)) return
    const rect = player.getBoundingClientRect()
    const nearBottom = event.clientY >= rect.bottom - FULLSCREEN_REVEAL_EDGE_PX
    player.classList.toggle('qimeng-controls-hover', nearBottom)
    if (nearBottom) art.controls.show = true
  }
  const leave = () => player.classList.remove('qimeng-controls-hover')

  exitBtn.addEventListener('mousedown', onExitPointerDown)
  exitBtn.addEventListener('click', exit)
  prevBtn.addEventListener('mousedown', stopBubble)
  prevBtn.addEventListener('click', onPrevClick)
  nextBtn.addEventListener('mousedown', stopBubble)
  nextBtn.addEventListener('click', onNextClick)
  player.addEventListener('pointermove', reveal)
  player.addEventListener('pointerleave', leave)
  window.addEventListener('keydown', onKey, { capture: true })
  art.on('fullscreen', sync)
  art.on('fullscreenWeb', sync)
  art.on('video:pause', sync)
  art.on('video:play', sync)
  sync()

  return {
    update: (next) => {
      state.position = next.position
      state.hasPrev = next.hasPrev
      state.hasNext = next.hasNext
      sync()
    },
    destroy: () => {
      exitBtn.removeEventListener('mousedown', onExitPointerDown)
      exitBtn.removeEventListener('click', exit)
      prevBtn.removeEventListener('mousedown', stopBubble)
      prevBtn.removeEventListener('click', onPrevClick)
      nextBtn.removeEventListener('mousedown', stopBubble)
      nextBtn.removeEventListener('click', onNextClick)
      player.removeEventListener('pointermove', reveal)
      player.removeEventListener('pointerleave', leave)
      window.removeEventListener('keydown', onKey, { capture: true })
    },
  }
}
