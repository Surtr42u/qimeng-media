import { LOCALE_ZH } from './constants'

const TAG_NAME_COLLATOR = new Intl.Collator(LOCALE_ZH, { numeric: true })
const TAG_FULL_NAME_COLLATOR = new Intl.Collator(LOCALE_ZH)

/**
 * 标签多选池排序（双端统一口径：中文拼音 + 数字自然序，完整名与 id 稳定 tie-break；
 * 不修改原数组，不依赖勾选状态。详情已挂标签 `tags` 仍保持服务端关联时间倒序，不走此函数）。
 */
export function sortTagsByName<T extends { id?: string; name?: string }>(tags: readonly T[]): T[] {
  return [...tags].sort((left, right) => {
    const leftName = left.name ?? ''
    const rightName = right.name ?? ''
    const byNumeric = TAG_NAME_COLLATOR.compare(leftName, rightName)
    if (byNumeric !== 0) return byNumeric
    const byFullName = TAG_FULL_NAME_COLLATOR.compare(leftName, rightName)
    if (byFullName !== 0) return byFullName
    const leftId = left.id ?? ''
    const rightId = right.id ?? ''
    return leftId < rightId ? -1 : leftId > rightId ? 1 : 0
  })
}
