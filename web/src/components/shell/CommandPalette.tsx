/**
 * 全局 Ctrl+K / Cmd+K 命令面板（零新增 npm 依赖）：
 * - 基于已安装的 radix-ui Dialog + 统一 overlay-dismiss LIFO 关闭栈；
 * - 模糊过滤全部页面（13 页）、快捷动作（明暗主题/刷新视图）；
 * - 输入任意关键词回车直达 /app/search?q=...，同时匹配 TanStack Query
 *   已缓存的标签与作者（zero extra network requests）。
 */

import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { useNavigate } from 'react-router'
import { useQueryClient } from '@tanstack/react-query'
import { Dialog } from 'radix-ui'
import {
  ArrowRight,
  Compass,
  Hash,
  RefreshCw,
  Search,
  SunMoon,
  UserRound,
} from 'lucide-react'
import type { Author, Tag } from '@/api/generated'
import { useOverlayDismiss } from '@/hooks/use-overlay-dismiss'
import {
  buildCommandItems,
  type CommandGroup,
  type CommandItem,
} from '@/lib/command-palette'
import { blockWindowMaximize, isEditableTarget } from '@/lib/desktop-window'
import { dismissTopOverlay } from '@/lib/overlay-dismiss'
import { AUTHORS_QUERY_KEY, TAGS_QUERY_KEY } from '@/lib/query-keys'
import { toggleTheme } from '@/lib/theme'

export interface CommandPaletteProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  onRefresh: () => void
}

function CommandIcon({ item }: { item: CommandItem }) {
  if (item.actionKey === 'toggle-theme') return <SunMoon aria-hidden="true" />
  if (item.actionKey === 'refresh') return <RefreshCw aria-hidden="true" />
  if (item.group === '搜索') return <Search aria-hidden="true" />
  if (item.group === '标签') return <Hash aria-hidden="true" />
  if (item.group === '作者') return <UserRound aria-hidden="true" />
  return <Compass aria-hidden="true" />
}

function CommandPaletteBody({
  onClose,
  onRefresh,
}: {
  onClose: () => void
  onRefresh: () => void
}) {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [query, setQuery] = useState('')
  const [activeIndex, setActiveIndex] = useState(0)
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([])

  // 仅读取已缓存的标签与作者数据，不因打开命令面板触发额外网络请求
  const { cachedTags, cachedAuthors } = useMemo(() => {
    const tagEntries = queryClient.getQueriesData<Tag[]>({ queryKey: TAGS_QUERY_KEY })
    const authorEntries = queryClient.getQueriesData<Author[]>({
      queryKey: AUTHORS_QUERY_KEY,
      exact: true,
    })
    return {
      cachedTags: tagEntries.flatMap(([, data]) => (Array.isArray(data) ? data : [])),
      cachedAuthors: authorEntries.flatMap(([, data]) => (Array.isArray(data) ? data : [])),
    }
  }, [queryClient])

  const items = useMemo(
    () => buildCommandItems(query, cachedTags, cachedAuthors),
    [query, cachedTags, cachedAuthors],
  )

  const clampedIndex = items.length === 0 ? -1 : Math.min(activeIndex, items.length - 1)

  useEffect(() => {
    if (clampedIndex >= 0) {
      itemRefs.current[clampedIndex]?.scrollIntoView?.({ block: 'nearest' })
    }
  }, [clampedIndex, items.length])

  const execute = (item: CommandItem): void => {
    onClose()
    if (item.actionKey === 'toggle-theme') {
      toggleTheme()
      return
    }
    if (item.actionKey === 'refresh') {
      onRefresh()
      return
    }
    if (item.to) {
      navigate(item.to)
    }
  }

  const handleKeyDown = (event: KeyboardEvent<HTMLInputElement>): void => {
    if (event.nativeEvent.isComposing) return
    if (event.key === 'ArrowDown') {
      if (items.length === 0) return
      event.preventDefault()
      setActiveIndex((prev) => (prev + 1) % items.length)
      return
    }
    if (event.key === 'ArrowUp') {
      if (items.length === 0) return
      event.preventDefault()
      setActiveIndex((prev) => (prev - 1 + items.length) % items.length)
      return
    }
    if (event.key === 'Enter') {
      event.preventDefault()
      const target = items[clampedIndex] ?? items[0]
      if (target) execute(target)
    }
  }

  // 按分组顺序渲染视觉分隔头
  const grouped = useMemo(() => {
    const out: Array<{ group: CommandGroup; entries: Array<{ item: CommandItem; index: number }> }> = []
    items.forEach((item, index) => {
      const last = out[out.length - 1]
      if (last && last.group === item.group) {
        last.entries.push({ item, index })
      } else {
        out.push({ group: item.group, entries: [{ item, index }] })
      }
    })
    return out
  }, [items])

  return (
    <>
      <div className="cmdk-input-wrap">
        <Search className="cmdk-search-icon" aria-hidden="true" />
        <input
          className="cmdk-input"
          type="text"
          value={query}
          autoFocus
          autoComplete="off"
          placeholder="搜索页面、标签、作者，或输入关键词回车搜索…"
          aria-label="命令面板搜索"
          onChange={(e) => {
            setQuery(e.target.value)
            setActiveIndex(0)
          }}
          onKeyDown={handleKeyDown}
        />
        <kbd className="cmdk-kbd">Esc</kbd>
      </div>
      <div className="cmdk-list" role="listbox" aria-label="命令与导航建议">
        {grouped.length === 0 ? (
          <p className="cmdk-empty">没有匹配项</p>
        ) : (
          grouped.map(({ group, entries }) => (
            <div className="cmdk-group" key={group}>
              <div className="cmdk-group-title">{group}</div>
              {entries.map(({ item, index }) => {
                const isActive = index === clampedIndex
                return (
                  <button
                    key={item.id}
                    ref={(el) => {
                      itemRefs.current[index] = el
                    }}
                    type="button"
                    role="option"
                    aria-selected={isActive}
                    className={`cmdk-item${isActive ? ' is-active' : ''}`}
                    onMouseEnter={() => setActiveIndex(index)}
                    onClick={() => execute(item)}
                  >
                    <span className="cmdk-item-icon">
                      <CommandIcon item={item} />
                    </span>
                    <span className="cmdk-item-main">
                      <span className="cmdk-item-title">{item.title}</span>
                      {item.subtitle ? (
                        <span className="cmdk-item-sub">{item.subtitle}</span>
                      ) : null}
                    </span>
                    <ArrowRight className="cmdk-item-arrow" aria-hidden="true" />
                  </button>
                )
              })}
            </div>
          ))
        )}
      </div>
      <div className="cmdk-footer" aria-hidden="true">
        <span>↑↓ 选择</span>
        <span>Enter 确认</span>
        <span>Esc 关闭</span>
        <span>Ctrl+K 唤起</span>
      </div>
    </>
  )
}

export function CommandPalette({ open, onOpenChange, onRefresh }: CommandPaletteProps) {
  // 全局 Ctrl+K / Cmd+K 唤起与切换（忽略输入法组合态；关闭态不抢输入控件焦点，不在视频全屏背后隐形弹起）
  useEffect(() => {
    const onKeyDown = (event: globalThis.KeyboardEvent): void => {
      if (event.isComposing || event.altKey || event.shiftKey) return
      if (!(event.ctrlKey || event.metaKey)) return
      if (event.key.toLowerCase() !== 'k') return
      if (!open) {
        if (isEditableTarget(event.target) || isEditableTarget(document.activeElement)) return
        if (document.fullscreenElement || document.querySelector('.art-fullscreen-web')) return
      }
      event.preventDefault()
      event.stopPropagation()
      onOpenChange(!open)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [open, onOpenChange])

  // 接入统一 LIFO 关闭栈：Esc 始终优先关闭命令面板，不穿透退页
  useOverlayDismiss(open, () => {
    blockWindowMaximize()
    onOpenChange(false)
    return true
  })

  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="confirm-overlay cmdk-overlay" />
        <Dialog.Content
          className="command-palette"
          aria-describedby={undefined}
          onEscapeKeyDown={(event) => {
            event.preventDefault()
            event.stopPropagation()
            dismissTopOverlay()
          }}
        >
          <Dialog.Title className="sr-only">全局命令面板</Dialog.Title>
          {open ? (
            <CommandPaletteBody
              onClose={() => onOpenChange(false)}
              onRefresh={onRefresh}
            />
          ) : null}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
