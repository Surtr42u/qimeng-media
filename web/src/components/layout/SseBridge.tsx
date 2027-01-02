import { useEffect, useRef } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import {
  invalidateLibraryContent,
  invalidateRespectingBackdrop,
} from '@/lib/query-invalidation'
import { useSSEEvents } from '@/hooks/use-sse-events'
import {
  ASSETS_QUERY_KEY,
  DIRS_QUERY_KEY,
  LIBRARIES_QUERY_KEY,
  RANKINGS_QUERY_KEY,
  RECOMMENDATIONS_QUERY_KEY,
} from '@/lib/query-keys'

/** 突发 SSE 事件尾防抖窗口（毫秒）：批量上传/删除期间合并为一次缓存失效。 */
const SSE_INVALIDATE_DEBOUNCE_MS = 400

/**
 * SSE → Query 缓存桥（无 UI）。
 *
 * 为什么单独一层（而非把 invalidate 写进页面）：library.changed/upload.done
 * 是应用级数据事件——多个页面都可能正在显示受影响的列表，由桥统一失效
 * 各查询缓存，页面无需各自订阅（也避免每个页面重复建立 SSE 连接）。
 * favorite.changed/like.changed 同理由桥承接（ADR-0029）：收藏/点赞字段面
 * 散布在列表/详情/排行/推荐多族查询，同样不适合页面各自订阅。
 *
 * 失效键必须取 lib/query-keys.ts 的根键常量（2026-09-05 拍板修复：此前手写
 * ['assets'] 等短键与实际查询键 ['api/v1/…'] 形态不匹配，TanStack 前缀匹配
 * 一条不命中，跨端自动刷新整体失效）。本端操作另有 hooks 本地失效，与此处
 * 幂等重叠无害。
 *
 * 重连补偿：SSE 断线窗口（服务重启/代理超时）错过的 library.changed 等事件
 * 不可补发，仅在**断线重连**（非冷启首次建连）时调用一次 invalidateLibraryContent
 * 重验全部依赖根键（已覆盖 ASSETS/RANKINGS/RECOMMENDATIONS，不再重复失效）。
 *
 * 注意 scan.progress 不在此订阅：它是管理页专属的进度展示，由管理页
 * 自己使用 useSSEEvents 订阅（单连接由 hooks 层引用计数保证）。
 */

export function SseBridge() {
  const queryClient = useQueryClient()
  const hasOpenedOnceRef = useRef(false)
  const pendingRef = useRef({
    library: false,
    upload: false,
    like: false,
    favorite: false,
  })
  const timerRef = useRef<number | null>(null)

  const flushInvalidations = () => {
    timerRef.current = null
    const pending = pendingRef.current
    const doLibrary = pending.library
    const doUpload = pending.upload
    const doLike = pending.like
    const doFavorite = pending.favorite
    pending.library = false
    pending.upload = false
    pending.like = false
    pending.favorite = false

    // invalidateLibraryContent 已涵盖上传/点赞/收藏全部根键，命中时不再重复失效。
    if (doLibrary) {
      invalidateLibraryContent(queryClient)
      return
    }
    const keys = new Set<readonly unknown[]>()
    if (doUpload) {
      keys.add(ASSETS_QUERY_KEY)
      keys.add(LIBRARIES_QUERY_KEY)
      keys.add(DIRS_QUERY_KEY)
      keys.add(RECOMMENDATIONS_QUERY_KEY)
    }
    if (doLike) {
      keys.add(ASSETS_QUERY_KEY)
      keys.add(RANKINGS_QUERY_KEY)
      keys.add(RECOMMENDATIONS_QUERY_KEY)
    }
    if (doFavorite) {
      keys.add(ASSETS_QUERY_KEY)
    }
    for (const key of keys) {
      invalidateRespectingBackdrop(queryClient, key, { keepDetailActive: key === ASSETS_QUERY_KEY })
    }
  }

  const schedule = (kind: keyof typeof pendingRef.current) => {
    pendingRef.current[kind] = true
    if (timerRef.current !== null) return
    timerRef.current = window.setTimeout(flushInvalidations, SSE_INVALIDATE_DEBOUNCE_MS)
  }

  useEffect(
    () => () => {
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current)
        timerRef.current = null
      }
    },
    [],
  )

  useSSEEvents({
    onLibraryChanged: () => schedule('library'),
    // 载荷不消费：事件只当变更信号（ADR-0029），尾防抖合并突发点赞/收藏变更
    onFavoriteChanged: () => schedule('favorite'),
    onLikeChanged: () => schedule('like'),
    onOpen: () => {
      // 首次建连跳过重连补偿，避免冷启把首页推荐/列表/分面全部重复拉两遍。
      if (!hasOpenedOnceRef.current) {
        hasOpenedOnceRef.current = true
        return
      }
      // 断线重连后统一重验一次全量库内容（invalidateLibraryContent 已含全部子面）
      if (timerRef.current !== null) {
        window.clearTimeout(timerRef.current)
        timerRef.current = null
      }
      pendingRef.current.library = false
      pendingRef.current.upload = false
      pendingRef.current.like = false
      pendingRef.current.favorite = false
      invalidateLibraryContent(queryClient)
    },
    onUploadDone: () => {
      // 本端上传已由 upload-queue-store 本地失效；这里覆盖其他端上传场景并合并突发完成帧。
      schedule('upload')
    },
  })

  return null
}
