package media.qimeng.app.core.data.repository

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.di.IoDispatcher
import media.qimeng.app.core.model.EditableVocabulary
import javax.inject.Inject
import javax.inject.Singleton

/**
 * [VocabularyEditRepository] 实现：经 [BusinessApiFactory] 直连当前已登录服务端的
 * `/api/v1/sources/custom-groups` 端点读写词表，SDK 双向映射收敛在调用边缘。
 */
@Singleton
class VocabularyEditRepositoryImpl @Inject constructor(
    private val apiFactory: BusinessApiFactory,
    @IoDispatcher private val ioDispatcher: CoroutineDispatcher,
) : VocabularyEditRepository {

    override suspend fun load(): Result<EditableVocabulary> = runMapped {
        try {
            withContext(ioDispatcher) { apiFactory.create().apiV1SourcesCustomGroupsGet() }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw VocabularyEditException(VocabularyEditError.LoadFailed, e)
        }.toEditableVocabulary()
    }

    override suspend fun save(payload: EditableVocabulary): Result<Unit> = runMapped {
        try {
            withContext(ioDispatcher) { apiFactory.create().apiV1SourcesCustomGroupsPut(payload.toSdk()) }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            throw VocabularyEditException(VocabularyEditError.SaveFailed, e)
        }
        Unit
    }

    /** 统一 Result 包装：领域异常按分类失败，取消异常原样上抛（协程取消纪律） */
    private inline fun <T> runMapped(block: () -> T): Result<T> = try {
        Result.success(block())
    } catch (e: CancellationException) {
        throw e
    } catch (e: VocabularyEditException) {
        Result.failure(e)
    }
}
