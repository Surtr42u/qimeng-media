package media.qimeng.app.feature.detail

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import media.qimeng.app.core.data.repository.DetailRepository
import media.qimeng.app.core.data.repository.TagHasChildrenException
import media.qimeng.app.core.data.repository.TagNameConflictException
import media.qimeng.app.core.model.PendingTagDelete
import media.qimeng.app.core.model.TagDeleteChildPolicy
import media.qimeng.app.core.model.TagScope
import media.qimeng.app.core.model.collectDescendantIds
import media.qimeng.app.core.model.toggleTagIdWithHierarchy

/** 标签动作共用详情单一状态；VM 提供生命周期 scope 和详情重拉入口（双域层级版，ADR-0060）。 */
internal class DetailTagEditor(
    private val detailRepository: DetailRepository,
    private val _uiState: MutableStateFlow<DetailUiState>,
    private val assetId: String?,
    private val scope: CoroutineScope,
    private val reloadAssetOnly: () -> Unit,
) {
    /** 打开弹窗：锁定当前资产所属标签作用域（video / image 含动图）并恒拉完整候选池（含隐标签）。 */
    fun openTagSheet() {
        val asset = _uiState.value.asset ?: return
        val tagScope = TagScope.forMediaType(asset.mediaType)
        scope.launch {
            runCatching { detailRepository.tagsByScope(tagScope, includeHidden = true) }
                .onSuccess { pool ->
                    _uiState.value = _uiState.value.copy(
                        tagSheetOpen = true,
                        tagScope = tagScope,
                        tagPool = orderDetailTags(pool),
                        selectedTagIds = asset.tags.map { it.id },
                        pendingTagDelete = null,
                        tagOpMessage = null,
                    )
                }
                .onFailure {
                    _uiState.value = _uiState.value.copy(errorMessage = ERROR_LOAD_TAGS)
                }
        }
    }

    fun dismissTagSheet() {
        _uiState.value = _uiState.value.copy(
            tagSheetOpen = false,
            pendingTagDelete = null,
            tagOpMessage = null,
        )
    }

    fun toggleShowHiddenTags() {
        val current = _uiState.value
        _uiState.value = current.copy(showHiddenTags = !current.showHiddenTags, tagOpMessage = null)
    }

    /** 勾选即时本地联动：勾子补齐祖先，取消父级联移除子孙（保存前不落库）。 */
    fun toggleTagSelection(tagId: String) {
        val current = _uiState.value
        val next = toggleTagIdWithHierarchy(
            currentIds = current.selectedTagIds,
            targetId = tagId,
            tags = current.tagPool,
            idOf = { it.id },
            parentIdOf = { it.parentId },
        )
        _uiState.value = current.copy(selectedTagIds = next)
    }

    /** 「当前标签」chip 关闭图标 = 立即 DELETE 单条解绑（回退支持已隐藏不在候选池的标签）。 */
    fun unbindTag(tagId: String) {
        val current = _uiState.value
        val asset = current.asset ?: return
        val id = assetId ?: return
        if (tagId in current.unbindingTagIds) return
        val removedTagIndex = asset.tags.indexOfFirst { it.id == tagId }
        if (removedTagIndex < 0) return
        val removedTag = asset.tags[removedTagIndex]
        val tagName = removedTag.name.ifBlank {
            current.tagPool.firstOrNull { it.id == tagId }?.name.orEmpty()
        }
        if (tagName.isEmpty()) return
        // 服务端 DELETE /assets/{id}/tags/{tag} 事务内联动解绑全部子孙标签；
        // 本地乐观移除与草稿同步移除同集合，避免解绑父标签后点「保存」把子标签连同父标签重新挂回。
        val removedIds = collectDescendantIds(tagId, current.tagPool, { it.id }, { it.parentId }) + tagId
        val removedTagsWithIndex = asset.tags.mapIndexedNotNull { idx, chip ->
            if (chip.id in removedIds) idx to chip else null
        }
        val snapshotSelectedRemoved = current.selectedTagIds.filter { it in removedIds }
        _uiState.value = current.copy(
            unbindingTagIds = current.unbindingTagIds + tagId,
            asset = asset.copy(tags = asset.tags.filterNot { it.id in removedIds }),
            selectedTagIds = current.selectedTagIds.filterNot { it in removedIds },
        )
        scope.launch {
            runCatching { detailRepository.unbindTag(id, tagName) }
                .onSuccess {
                    _uiState.value = _uiState.value.copy(
                        unbindingTagIds = _uiState.value.unbindingTagIds - tagId,
                        selectedTagIds = _uiState.value.selectedTagIds.filterNot { it in removedIds },
                        errorMessage = null,
                    )
                    reloadAssetOnly()
                }
                .onFailure { error ->
                    val rollback = _uiState.value
                    val restoredAsset = rollback.asset?.let { cur ->
                        val merged = cur.tags.toMutableList()
                        for ((idx, chip) in removedTagsWithIndex) {
                            if (merged.none { it.id == chip.id }) {
                                merged.add(idx.coerceAtMost(merged.size), chip)
                            }
                        }
                        cur.copy(tags = merged)
                    }
                    _uiState.value = rollback.copy(
                        unbindingTagIds = rollback.unbindingTagIds - tagId,
                        asset = restoredAsset,
                        selectedTagIds = (rollback.selectedTagIds + snapshotSelectedRemoved).distinct(),
                        errorMessage = "$ERROR_UNBIND_TAG${error.message ?: ""}",
                    )
                }
        }
    }

    /** 新建顶级或指定父级子标签并自动勾中自身与全部祖先。 */
    fun createAndSelectTag(
        rawName: String,
        parentId: String? = null,
        onCreated: () -> Unit = {},
    ) {
        val name = rawName.trim()
        if (name.isEmpty()) return
        val targetScope = _uiState.value.tagScope
        scope.launch {
            runCatching {
                detailRepository.createScopedTag(
                    name = name,
                    scope = targetScope,
                    parentId = parentId,
                    hidden = false,
                )
            }
                .onSuccess { chip ->
                    val current = _uiState.value
                    val nextPool = if (current.tagPool.any { it.id == chip.id }) {
                        current.tagPool
                    } else {
                        orderDetailTags(current.tagPool + chip)
                    }
                    val nextSelected = if (chip.id in current.selectedTagIds) {
                        current.selectedTagIds
                    } else {
                        toggleTagIdWithHierarchy(
                            currentIds = current.selectedTagIds,
                            targetId = chip.id,
                            tags = nextPool,
                            idOf = { it.id },
                            parentIdOf = { it.parentId },
                        )
                    }
                    _uiState.value = current.copy(
                        tagPool = nextPool,
                        selectedTagIds = nextSelected,
                        tagOpMessage = null,
                        errorMessage = null,
                    )
                    onCreated()
                }
                .onFailure { error ->
                    val msg = if (error is TagNameConflictException) {
                        "标签「$name」已存在"
                    } else {
                        "$ERROR_CREATE_TAG${error.message ?: ""}"
                    }
                    _uiState.value = _uiState.value.copy(
                        tagOpMessage = msg,
                        errorMessage = msg,
                    )
                }
        }
    }

    /** 设为或取消隐标签（也可由删父 3 选 1 对话框触发）。 */
    fun setTagHidden(tagId: String, hidden: Boolean) {
        scope.launch {
            runCatching { detailRepository.updateTag(tagId = tagId, hidden = hidden) }
                .onSuccess {
                    val current = _uiState.value
                    _uiState.value = current.copy(
                        pendingTagDelete = null,
                        tagOpMessage = null,
                    )
                    reloadTagPool(current.tagScope)
                    reloadAssetOnly()
                }
                .onFailure { error ->
                    _uiState.value = _uiState.value.copy(
                        pendingTagDelete = null,
                        tagOpMessage = "更新隐标签状态失败：${error.message ?: ""}",
                    )
                }
        }
    }

    /** 改名或调整父级（[clearParent] 为 true 时升级为顶级标签）。 */
    fun updateTagMeta(
        tagId: String,
        name: String,
        parentId: String?,
        clearParent: Boolean,
        onUpdated: () -> Unit = {},
    ) {
        val trimmed = name.trim()
        if (trimmed.isEmpty()) return
        scope.launch {
            runCatching {
                detailRepository.updateTag(
                    tagId = tagId,
                    name = trimmed,
                    parentId = if (clearParent) null else parentId,
                    clearParent = clearParent,
                )
            }
                .onSuccess {
                    val current = _uiState.value
                    _uiState.value = current.copy(tagOpMessage = null)
                    reloadTagPool(current.tagScope)
                    reloadAssetOnly()
                    onUpdated()
                }
                .onFailure { error ->
                    val msg = if (error is TagNameConflictException) {
                        "标签「$trimmed」已存在"
                    } else {
                        "更新标签失败：${error.message ?: ""}"
                    }
                    _uiState.value = _uiState.value.copy(tagOpMessage = msg)
                }
        }
    }

    /** 删除标签：先不带 childPolicy 试删；若有子标签（409 TAG_HAS_CHILDREN），弹出 3 选 1 对话框。 */
    fun requestDeleteTag(tagId: String) {
        val current = _uiState.value
        val targetName = current.tagPool.firstOrNull { it.id == tagId }?.name
            ?: current.asset?.tags?.firstOrNull { it.id == tagId }?.name.orEmpty()
        scope.launch {
            runCatching { detailRepository.deleteTag(tagId = tagId, childPolicy = null) }
                .onSuccess {
                    onTagDeletedLocally(tagId, cascaded = false)
                }
                .onFailure { error ->
                    if (error is TagHasChildrenException) {
                        _uiState.value = _uiState.value.copy(
                            pendingTagDelete = PendingTagDelete(
                                tagId = tagId,
                                tagName = targetName,
                                childCount = error.childCount,
                                affectedAssetCount = error.affectedAssetCount,
                            ),
                        )
                    } else {
                        _uiState.value = _uiState.value.copy(
                            tagOpMessage = "删除标签失败：${error.message ?: ""}",
                        )
                    }
                }
        }
    }

    fun hidePendingTag() {
        val pending = _uiState.value.pendingTagDelete ?: return
        setTagHidden(pending.tagId, hidden = true)
    }

    fun confirmDeleteTagWithPolicy(policy: TagDeleteChildPolicy) {
        val pending = _uiState.value.pendingTagDelete ?: return
        scope.launch {
            runCatching { detailRepository.deleteTag(tagId = pending.tagId, childPolicy = policy) }
                .onSuccess {
                    onTagDeletedLocally(pending.tagId, cascaded = policy == TagDeleteChildPolicy.CASCADE)
                }
                .onFailure { error ->
                    _uiState.value = _uiState.value.copy(
                        pendingTagDelete = null,
                        tagOpMessage = "删除标签失败：${error.message ?: ""}",
                    )
                }
        }
    }

    fun dismissPendingTagDelete() {
        _uiState.value = _uiState.value.copy(pendingTagDelete = null)
    }

    fun clearTagOpMessage() {
        _uiState.value = _uiState.value.copy(tagOpMessage = null)
    }

    private fun onTagDeletedLocally(tagId: String, cascaded: Boolean) {
        val current = _uiState.value
        val toRemove = if (cascaded) {
            collectDescendantIds(tagId, current.tagPool, { it.id }, { it.parentId }) + tagId
        } else {
            setOf(tagId)
        }
        _uiState.value = current.copy(
            selectedTagIds = current.selectedTagIds.filterNot { it in toRemove },
            pendingTagDelete = null,
            tagOpMessage = null,
        )
        reloadTagPool(current.tagScope)
        reloadAssetOnly()
    }

    private fun reloadTagPool(tagScope: TagScope) {
        scope.launch {
            runCatching { detailRepository.tagsByScope(tagScope, includeHidden = true) }
                .onSuccess { pool ->
                    val current = _uiState.value
                    if (current.tagScope != tagScope) return@onSuccess
                    _uiState.value = current.copy(tagPool = orderDetailTags(pool))
                }
        }
    }

    /** 保存 = PUT tags 整体替换（服务端事务内自动补齐祖先），成功后重拉详情。 */
    fun saveTags() {
        val id = assetId ?: return
        val current = _uiState.value
        if (current.savingTags) return
        _uiState.value = current.copy(savingTags = true)
        scope.launch {
            runCatching { detailRepository.replaceAssetTags(id, current.selectedTagIds) }
                .onSuccess {
                    _uiState.value = _uiState.value.copy(
                        savingTags = false,
                        tagSheetOpen = false,
                        pendingTagDelete = null,
                        tagOpMessage = null,
                        errorMessage = null,
                    )
                    reloadAssetOnly()
                }
                .onFailure { error ->
                    _uiState.value = _uiState.value.copy(
                        savingTags = false,
                        tagOpMessage = "$ERROR_SAVE_TAGS${error.message ?: ""}",
                        errorMessage = "$ERROR_SAVE_TAGS${error.message ?: ""}",
                    )
                }
        }
    }

    private companion object {
        private const val ERROR_LOAD_TAGS = "标签列表加载失败"
        private const val ERROR_CREATE_TAG = "新建标签失败："
        private const val ERROR_SAVE_TAGS = "标签保存失败："
        private const val ERROR_UNBIND_TAG = "解除标签失败："
    }
}
