package media.qimeng.app.feature.detail

import media.qimeng.app.core.model.TagChip
import media.qimeng.app.core.model.orderTagsByName

/** 仅用于详情标签池展示：委托共享纯函数 [orderTagsByName] 按中文拼音与数字自然序排列；不依赖勾选状态。 */
internal fun orderDetailTags(tags: List<TagChip>): List<TagChip> =
    orderTagsByName(tags, TagChip::name, TagChip::id)
