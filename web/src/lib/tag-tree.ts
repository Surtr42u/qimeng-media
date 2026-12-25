/**
 * 双域层级标签纯函数（ADR-0060 / T-03）：作用域推导、1→2→3 级树构建、
 * 深度/子树校验、父级候选、选中联动（勾子补祖 / 取消父联删子）及 409 错误解析。
 * 纯 TS 无 React/IO，供筛选面板、详情标签管理、统计榜及 Node 单测共用。
 */

import type { Tag, TagScope } from '@/api/generated'
import { sortTagsByName } from './tag-order'

/** 协议约束的最大层级深度（根=1、子=2、孙=3） */
export const MAX_TAG_DEPTH = 3

/** 标签作用域中文展示名 */
export const TAG_SCOPE_LABELS: Record<TagScope, string> = {
  video: '视频',
  image: '图集',
}

/** 作用域轻徽标文案；缺省返回空串（兼容旧响应缺字段） */
export function tagScopeLabel(scope?: TagScope): string {
  if (scope === 'video') return TAG_SCOPE_LABELS.video
  if (scope === 'image') return TAG_SCOPE_LABELS.image
  return ''
}

/** 媒体类型 → 标签作用域（video→video，image/animated_image→image，其余未锁定） */
export function tagScopeForMediaType(mediaType?: string | null): TagScope | undefined {
  if (mediaType === 'video') return 'video'
  if (mediaType === 'image' || mediaType === 'animated_image') return 'image'
  return undefined
}

/** 规范化标签所属作用域（缺省按协议默认 video 处理） */
export function normalizeTagScope(scope?: TagScope): TagScope {
  return scope === 'image' ? 'image' : 'video'
}

export interface TagTreeNode {
  id: string
  scope: TagScope
  name: string
  parentId: string | null
  hidden: boolean
  fileCount: number
  /** 在完整同域树中的真实层级深度（1..3，成环防御上限为 MAX_TAG_DEPTH） */
  depth: number
  children: TagTreeNode[]
  /** 当前可见（或包含隐标签）子树中的全部后代节点数 */
  descendantCount: number
  hasChildren: boolean
  raw: Tag
}

export interface BuildTagTreeOptions {
  scope?: TagScope
  includeHidden?: boolean
}

function indexTagsById(tags: readonly Tag[], scope?: TagScope): Map<string, Tag> {
  const byId = new Map<string, Tag>()
  for (const tag of tags) {
    if (!tag.id) continue
    if (scope && normalizeTagScope(tag.scope) !== scope) continue
    byId.set(tag.id, tag)
  }
  return byId
}

/** 计算节点在全量标签表中的层级深度（根=1，成环防御停止） */
export function computeTagDepth(tags: readonly Tag[], tagId: string): number {
  const byId = indexTagsById(tags)
  return computeDepthFromMap(byId, tagId)
}

function computeDepthFromMap(byId: ReadonlyMap<string, Tag>, tagId: string): number {
  let depth = 1
  let current = byId.get(tagId)
  const visited = new Set<string>([tagId])
  while (current?.parentId) {
    if (visited.has(current.parentId)) break
    const parent = byId.get(current.parentId)
    if (!parent) break
    visited.add(current.parentId)
    depth += 1
    current = parent
  }
  return depth
}

/**
 * 构建有序层级标签树（同级沿用 sortTagsByName 中文拼音 + 数字自然序）。
 * 当 includeHidden=false 且父标签 hidden=true 时，隐标签本身不渲染，
 * 但其可见子孙自动向上挂靠至最近的可见祖先（无则升至根列表展示），避免丢失可见节点。
 */
export function buildTagTree(
  tags: readonly Tag[],
  options: BuildTagTreeOptions = {},
): TagTreeNode[] {
  const { scope, includeHidden = false } = options
  const byId = indexTagsById(tags, scope)
  const visibleNodes = new Map<string, TagTreeNode>()

  for (const [id, tag] of byId) {
    const hidden = Boolean(tag.hidden)
    if (!includeHidden && hidden) continue
    visibleNodes.set(id, {
      id,
      scope: normalizeTagScope(tag.scope),
      name: tag.name ?? '',
      parentId: tag.parentId ?? null,
      hidden,
      fileCount: tag.fileCount ?? 0,
      depth: computeDepthFromMap(byId, id),
      children: [],
      descendantCount: 0,
      hasChildren: false,
      raw: tag,
    })
  }

  const roots: TagTreeNode[] = []
  for (const [id, node] of visibleNodes) {
    const targetParent = findNearestVisibleAncestor(byId, visibleNodes, id)
    if (targetParent) targetParent.children.push(node)
    else roots.push(node)
  }

  sortAndCount(roots)
  return roots
}

function findNearestVisibleAncestor(
  allById: ReadonlyMap<string, Tag>,
  visibleNodes: ReadonlyMap<string, TagTreeNode>,
  tagId: string,
): TagTreeNode | null {
  const visited = new Set<string>([tagId])
  let cursor = allById.get(tagId)?.parentId ?? null
  while (cursor) {
    if (visited.has(cursor)) return null
    visited.add(cursor)
    const visible = visibleNodes.get(cursor)
    if (visible) return visible
    cursor = allById.get(cursor)?.parentId ?? null
  }
  return null
}

function sortAndCount(nodes: TagTreeNode[]): number {
  const sorted = sortTagsByName(nodes)
  nodes.length = 0
  nodes.push(...sorted)
  let total = 0
  for (const node of nodes) {
    const desc = sortAndCount(node.children)
    node.descendantCount = desc
    node.hasChildren = node.children.length > 0
    total += 1 + desc
  }
  return total
}

/** 收集目标标签及其全部子孙标签 ID（成环安全） */
export function collectTagSubtreeIds(tags: readonly Tag[], rootId: string): Set<string> {
  const childrenByParent = new Map<string, string[]>()
  for (const tag of tags) {
    if (!tag.id || !tag.parentId) continue
    const list = childrenByParent.get(tag.parentId)
    if (list) list.push(tag.id)
    else childrenByParent.set(tag.parentId, [tag.id])
  }
  const result = new Set<string>()
  const queue = [rootId]
  while (queue.length > 0) {
    const current = queue.pop()!
    if (result.has(current)) continue
    result.add(current)
    const children = childrenByParent.get(current)
    if (children) {
      for (const childId of children) {
        if (!result.has(childId)) queue.push(childId)
      }
    }
  }
  return result
}

/** 收集目标标签的全部祖先 ID（自近向远，成环安全） */
export function collectAncestorIds(tags: readonly Tag[], tagId: string): string[] {
  const byId = indexTagsById(tags)
  const ancestors: string[] = []
  const visited = new Set<string>([tagId])
  let cursor = byId.get(tagId)?.parentId ?? null
  while (cursor) {
    if (visited.has(cursor)) break
    const parent = byId.get(cursor)
    if (!parent) break
    visited.add(cursor)
    ancestors.push(cursor)
    cursor = parent.parentId ?? null
  }
  return ancestors
}

/** 目标标签是否存在直接子标签（含隐标签，需传入完整同域池） */
export function countDirectChildren(tags: readonly Tag[], tagId: string): number {
  let count = 0
  for (const tag of tags) {
    if (tag.id && tag.parentId === tagId) count += 1
  }
  return count
}

/** 计算子树高度（叶节点=1，含子=2，含孙=3；成环安全） */
export function computeSubtreeHeight(tags: readonly Tag[], tagId: string): number {
  const childrenByParent = new Map<string, string[]>()
  for (const tag of tags) {
    if (!tag.id || !tag.parentId) continue
    const list = childrenByParent.get(tag.parentId)
    if (list) list.push(tag.id)
    else childrenByParent.set(tag.parentId, [tag.id])
  }
  const visit = (id: string, visiting: Set<string>): number => {
    if (visiting.has(id)) return 0
    visiting.add(id)
    let maxChild = 0
    const children = childrenByParent.get(id)
    if (children) {
      for (const childId of children) {
        const h = visit(childId, visiting)
        if (h > maxChild) maxChild = h
      }
    }
    visiting.delete(id)
    return 1 + maxChild
  }
  return visit(tagId, new Set<string>())
}

export interface ParentTagOption {
  id: string
  name: string
  pathLabel: string
  depth: number
  hidden: boolean
}

/**
 * 列出可作为父标签的合法候选（同作用域、排除自身及子孙、挂载后整棵子树深度 ≤ 3）。
 * targetTagId 缺省表示「新建标签」场景（允许 depth < 3 的全部同域标签）。
 */
export function getValidParentOptions(
  tags: readonly Tag[],
  scope: TagScope,
  targetTagId?: string,
): ParentTagOption[] {
  const scopedTree = buildTagTree(tags, { scope, includeHidden: true })
  const scopedTags = tags.filter((t) => normalizeTagScope(t.scope) === scope)
  const excluded = targetTagId ? collectTagSubtreeIds(scopedTags, targetTagId) : new Set<string>()
  const subtreeHeight = targetTagId ? computeSubtreeHeight(scopedTags, targetTagId) : 1
  const maxAllowedParentDepth = MAX_TAG_DEPTH - subtreeHeight
  const options: ParentTagOption[] = []

  const walk = (nodes: readonly TagTreeNode[], trail: readonly string[]) => {
    for (const node of nodes) {
      const nextTrail = [...trail, node.name]
      if (!excluded.has(node.id) && node.depth <= maxAllowedParentDepth) {
        options.push({
          id: node.id,
          name: node.name,
          pathLabel: nextTrail.join(' / '),
          depth: node.depth,
          hidden: node.hidden,
        })
      }
      walk(node.children, nextTrail)
    }
  }
  walk(scopedTree, [])
  return options
}

/**
 * 详情页标签多选切换（与服务端写时补祖先 / 删父联删子孙不变量对齐）：
 * - 勾选子/孙标签：自动补齐所有祖先标签 ID；
 * - 取消父标签：联动移除其全部子孙标签 ID。
 */
export function toggleTagSelection(
  tags: readonly Tag[],
  selected: readonly string[],
  tagId: string,
): string[] {
  if (selected.includes(tagId)) {
    const removeSet = collectTagSubtreeIds(tags, tagId)
    return selected.filter((id) => !removeSet.has(id))
  }
  const next = new Set(selected)
  next.add(tagId)
  for (const ancestorId of collectAncestorIds(tags, tagId)) {
    next.add(ancestorId)
  }
  return [...next]
}

export interface TagHasChildrenDetails {
  childCount: number
  affectedAssetCount: number
}

function readNonNegativeInt(raw: unknown): number {
  return typeof raw === 'number' && Number.isFinite(raw) && raw >= 0 ? Math.trunc(raw) : 0
}

/**
 * 解析 DELETE /api/v1/tags/{tagId} 返回的 409 TAG_HAS_CHILDREN 结构化 details。
 * unwrapSdkResult 会把 HTTP status 并入响应错误体：{ code, message, details, status }。
 */
export function parseTagHasChildrenError(err: unknown): TagHasChildrenDetails | null {
  if (err === null || typeof err !== 'object') return null
  const body = err as { code?: unknown; status?: unknown; details?: unknown }
  const isTagHasChildren = body.code === 'TAG_HAS_CHILDREN'
  if (!isTagHasChildren) return null
  const details =
    body.details !== null && typeof body.details === 'object'
      ? (body.details as { childCount?: unknown; affectedAssetCount?: unknown })
      : {}
  return {
    childCount: readNonNegativeInt(details.childCount),
    affectedAssetCount: readNonNegativeInt(details.affectedAssetCount),
  }
}
