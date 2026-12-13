/**
 * Web 原图/详情意图预取与方向感知邻图预载纯规则（Phase 6.5 D-22）。
 *
 * 边界说明：
 * - PC/Web 内网直出原图，不做 1024px 缩略图垫底；
 * - 邻图预载仅针对非视频且体积 ≤ MAX_PRELOAD_IMAGE_BYTES（30 MiB）的图片，
 *   配合浏览器原生 new Image() + img.decode() 预解码；不自建多槽队列或 ImageBitmap LRU。
 */

/** 邻图原生预解码的体积硬上限（30 MiB，D-22 规定：跳过视频与 >30 MiB 巨图） */
export const MAX_PRELOAD_IMAGE_BYTES = 30 * 1024 * 1024

/** 卡片 pointerdown 意图预取的同项去重冷却窗（ms，防快速连续触发重复请求） */
export const PREFETCH_COOLDOWN_MS = 250

/** 列表上下文数组浅相等判定：history.pushState 会结构化克隆 state.ids，不能用引用 === */
export function sameNavSequence(a: readonly string[], b: readonly string[]): boolean {
  return a.length === b.length && a.every((id, idx) => id === b[idx])
}

/** 根据上次与本次批次下标推导当前翻看方向（后退返回 -1，其余默认前进 1） */
export function resolvePreloadDirection(
  prev: { ids: readonly string[]; index: number } | null,
  next: { ids: readonly string[]; index: number } | null,
): 1 | -1 {
  if (!prev || !next) return 1
  return sameNavSequence(prev.ids, next.ids) && next.index < prev.index ? -1 : 1
}

/**
 * 方向感知计算 N+1 / N-1 邻项 id 列表（去重、越界过滤、排除当前位置）。
 * 前进（direction = 1）优先 N+1 再 N-1；后退（direction = -1）优先 N-1 再 N+1。
 */
export function orderedNeighborIds(
  ids: readonly string[],
  index: number,
  direction: 1 | -1 = 1,
): string[] {
  if (index < 0 || index >= ids.length) return []
  const currentId = ids[index]
  const offsets = direction === -1 ? [-1, 1] : [1, -1]
  const out: string[] = []
  const seen = new Set<string>()
  for (const offset of offsets) {
    const target = index + offset
    if (target < 0 || target >= ids.length) continue
    const id = ids[target]
    if (!id || id === currentId || seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}

export interface PreloadableDetail {
  mediaType?: string | null
  sizeBytes?: number | null
  origUrl?: string | null
}

/** 仅允许非视频（image / animated_image）且大小 ≤ 30 MiB 的原图执行预解码 */
export function shouldPreloadOriginalImage(
  detail: PreloadableDetail | null | undefined,
): detail is { mediaType: 'image' | 'animated_image'; sizeBytes: number; origUrl: string } {
  if (!detail) return false
  if (detail.mediaType !== 'image' && detail.mediaType !== 'animated_image') return false
  if (
    typeof detail.sizeBytes !== 'number' ||
    !Number.isFinite(detail.sizeBytes) ||
    detail.sizeBytes < 0 ||
    detail.sizeBytes > MAX_PRELOAD_IMAGE_BYTES
  ) {
    return false
  }
  return typeof detail.origUrl === 'string' && detail.origUrl.length > 0
}

/** 卡片 pointerdown 意图预取门控：仅左键鼠标或触控/笔，带同项短冷却去重 */
export function shouldTriggerPointerPrefetch(
  pointerType: string,
  button: number,
  assetId: string | undefined,
  lastId: string | null,
  lastAt: number,
  now: number,
): assetId is string {
  if (!assetId) return false
  if (pointerType === 'mouse' && button !== 0) return false
  if (lastId === assetId && now - lastAt < PREFETCH_COOLDOWN_MS) return false
  return true
}
