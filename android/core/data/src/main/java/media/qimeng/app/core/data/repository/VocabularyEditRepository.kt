package media.qimeng.app.core.data.repository

import media.qimeng.app.core.model.EditableVocabulary

/** 词表维护读写失败的领域分类（文案映射在 feature:manage ViewModel）。 */
enum class VocabularyEditError {
    /** 远端词表加载（GET /sources/custom-groups）失败 */
    LoadFailed,

    /** 远端词表保存（PUT /sources/custom-groups）失败 */
    SaveFailed,
}

/** 词表维护领域异常（供 ViewModel 映射中文错误提示）。 */
class VocabularyEditException(
    val error: VocabularyEditError,
    cause: Throwable? = null,
) : Exception(error.name, cause)

/**
 * 词表维护端口：当前已连接服务端的检索词表（自定义出处组 + 停用词）直接编辑面。
 *
 * 编辑交互为「内存编辑 + 整体保存」：[load] 拉取当前服务端词表进 UI 内存编辑，
 * [save] 整体 PUT 到 `/api/v1/sources/custom-groups`（保存后服务端规范化并自动后台重算）。
 * 端口只出入端内域模型 [EditableVocabulary]，SDK 双向映射收敛在 [VocabularyEditMappers]。
 * 取消异常（CancellationException）原样上抛、不收作失败。
 */
interface VocabularyEditRepository {

    /** 加载当前服务端生效词表（可省子列表已归一为端内空表） */
    suspend fun load(): Result<EditableVocabulary>

    /** 整体保存编辑结果（groups+stopWords 恒显式数组，整体替换语义） */
    suspend fun save(payload: EditableVocabulary): Result<Unit>
}
