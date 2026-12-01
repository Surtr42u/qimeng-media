package media.qimeng.app.core.data.upload

import androidx.work.ListenableWorker
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** 上传队列契约与失败重试状态机锁定（M4-5）。串行性本身由 WorkManager unique 链官方语义保证。 */
class UploadWorkSpecTest {

    @Test
    fun `首次上传忽略下载旧时间且队列重建保留上传时间`() {
        val timestamp = UploadWorkSpec.uploadTimestamp(false, 1000L, 9000L)
        val restored = UploadWorkSpec.specFromInputData(
            UploadWorkSpec.itemToInputData(spec().copy(sourceMtime = timestamp)),
        )!!
        assertEquals(9000L, restored.sourceMtime)
        assertEquals(9000L, UploadWorkSpec.uploadTimestamp(false, null, 9000L))
    }

    @Test
    fun `归档隔天上传电脑仍保留App时间且不伪造未知时间`() {
        assertEquals(9000L, UploadWorkSpec.uploadTimestamp(true, 9000L, 90000L))
        assertNull(UploadWorkSpec.uploadTimestamp(true, null, 90000L))
    }

    @Test
    fun `归档清理失败仍持久成功并保留提示而不重传`() {
        val result = UploadWorkSpec.outcomeToResult(UploadOutcome.Success("done.jpg", "asset"), 0,
            ArchiveUploadCleanup.FAILED_NOTE)
        assertTrue(result is ListenableWorker.Result.Success)
        val output = (result as ListenableWorker.Result.Success).outputData
        assertEquals("done.jpg", output.getString(UploadWorkSpec.KEY_FINAL_FILE_NAME))
        assertEquals(ArchiveUploadCleanup.FAILED_NOTE, output.getString(UploadWorkSpec.KEY_ERROR_MESSAGE))
    }

    @Test
    fun `目标拒绝保留业务失败标记且不级联取消队列`() {
        val result = UploadWorkSpec.targetRejectedResult("synthetic target rejection")
        assertTrue(result is ListenableWorker.Result.Success)
        val output = (result as ListenableWorker.Result.Success).outputData
        assertTrue(output.getBoolean(UploadWorkSpec.KEY_TARGET_REJECTED, false))
        assertEquals("synthetic target rejection", output.getString(UploadWorkSpec.KEY_ERROR_MESSAGE))
    }

    @Test
    fun `入队服务器身份跨序列化保留且旧载荷不猜目标`() {
        val current = spec().copy(targetServerUrl = "https://synthetic.invalid/", targetInstanceId = "uuid-nas-1")
        val restored = UploadWorkSpec.specFromInputData(UploadWorkSpec.itemToInputData(current))!!
        assertEquals(current.targetServerUrl, restored.targetServerUrl)
        assertEquals("uuid-nas-1", restored.targetInstanceId)
        assertNull(UploadWorkSpec.specFromInputData(UploadWorkSpec.itemToInputData(spec()))!!.targetServerUrl)
        assertNull(UploadWorkSpec.specFromInputData(UploadWorkSpec.itemToInputData(spec()))!!.targetInstanceId)
    }

    @Test
    fun `同实例无感切网允许上传续传_不同实例或未绑定拒绝发送`() {
        val enqueuedOnLan = spec().copy(
            targetServerUrl = "http://192.168.0.10:8420",
            targetInstanceId = "uuid-nas-1",
        )
        // 1. 未切网：原地址匹配放行
        assertEquals(
            "http://192.168.0.10:8420",
            UploadWorkSpec.resolveTargetServerUrl(enqueuedOnLan, "http://192.168.0.10:8420", "uuid-nas-1"),
        )
        // 2. 同实例 LAN -> Tailscale 无感切网：自动改路由到新活跃地址
        assertEquals(
            "http://100.64.0.10:8420",
            UploadWorkSpec.resolveTargetServerUrl(enqueuedOnLan, "http://100.64.0.10:8420", "uuid-nas-1"),
        )
        // 3. 手动换到不同实例：拒绝发送
        assertNull(
            UploadWorkSpec.resolveTargetServerUrl(enqueuedOnLan, "http://100.64.0.99:8420", "uuid-other"),
        )
        // 3b. 同 URL 复用不同实例：必须拒绝，防同 IP:port 换服后串写
        assertNull(
            UploadWorkSpec.resolveTargetServerUrl(enqueuedOnLan, "http://192.168.0.10:8420", "uuid-other"),
        )
        // 4. 登出/未绑定实例且地址不同：拒绝发送
        assertNull(
            UploadWorkSpec.resolveTargetServerUrl(enqueuedOnLan, "http://100.64.0.10:8420", null),
        )
        // 5. 旧载荷缺 targetServerUrl：拒绝发送
        assertNull(
            UploadWorkSpec.resolveTargetServerUrl(spec(), "http://192.168.0.10:8420", "uuid-nas-1"),
        )
    }

    private fun spec(
        uri: String = "content://media/external/images/1",
        displayName: String = "IMG_2026.jpg",
        uploadFileName: String = "IMG_2026.jpg",
        attachAuthorId: String? = null,
        attachSources: List<String>? = null,
        libraryName: String = "",
        alreadyArchived: Boolean = false,
    ) = UploadWorkSpec.UploadRequestSpec(
        localId = "local-1",
        uri = uri,
        libraryId = "lib-uuid",
        dir = "photos/2026",
        displayName = displayName,
        sizeBytes = 12345L,
        uploadFileName = uploadFileName,
        attachAuthorId = attachAuthorId,
        attachSources = attachSources,
        libraryName = libraryName,
        alreadyArchived = alreadyArchived,
    )

    // ---- 入队载荷映射 ----

    @Test
    fun `入队载荷往返无损`() {
        val data = UploadWorkSpec.itemToInputData(spec())
        val back = UploadWorkSpec.specFromInputData(data)
        assertNotNull(back)
        assertEquals("local-1", back!!.localId)
        assertEquals("content://media/external/images/1", back.uri)
        assertEquals("lib-uuid", back.libraryId)
        assertEquals("photos/2026", back.dir)
        assertEquals("IMG_2026.jpg", back.displayName)
        assertEquals(12345L, back.sizeBytes)
    }

    // ---- 挂靠批：编辑名与挂靠键往返 ----

    @Test
    fun `编辑名与挂靠键往返无损`() {
        val data = UploadWorkSpec.itemToInputData(
            spec(
                uploadFileName = "作品名.jpg",
                attachAuthorId = "author-1",
                attachSources = listOf("site-a", "site-f"),
            ),
        )
        val back = UploadWorkSpec.specFromInputData(data)
        assertNotNull(back)
        assertEquals("作品名.jpg", back!!.uploadFileName)
        assertEquals("author-1", back.attachAuthorId)
        assertEquals(listOf("site-a", "site-f"), back.attachSources)
    }

    @Test
    fun `无挂靠键反解为不带挂靠`() {
        val back = UploadWorkSpec.specFromInputData(UploadWorkSpec.itemToInputData(spec()))
        assertNotNull(back)
        assertNull(back!!.attachAuthorId)
        assertNull(back.attachSources)
    }

    @Test
    fun `缺uploadFileName的旧载荷回退displayName`() {
        val legacy = androidx.work.Data.Builder()
            .putString(UploadWorkSpec.KEY_LOCAL_ID, "local-1")
            .putString(UploadWorkSpec.KEY_URI, "content://media/external/images/1")
            .putString(UploadWorkSpec.KEY_LIBRARY_ID, "lib-uuid")
            .putString(UploadWorkSpec.KEY_DIR, "photos/2026")
            .putString(UploadWorkSpec.KEY_DISPLAY_NAME, "IMG_2026.jpg")
            .putLong(UploadWorkSpec.KEY_SIZE_BYTES, 12345L)
            .build()
        val back = UploadWorkSpec.specFromInputData(legacy)
        assertNotNull(back)
        assertEquals("IMG_2026.jpg", back!!.uploadFileName)
        assertNull(back.attachAuthorId)
    }

    @Test
    fun `空挂靠来源数组不写入载荷`() {
        val data = UploadWorkSpec.itemToInputData(spec(attachSources = emptyList()))
        assertNull(data.getStringArray(UploadWorkSpec.KEY_ATTACH_SOURCES))
    }

    // ---- 库名键（2026-09-28 上传归档文件夹功能） ----

    @Test
    fun `库名随载荷往返无损`() {
        val data = UploadWorkSpec.itemToInputData(spec(libraryName = "测试库A"))
        val back = UploadWorkSpec.specFromInputData(data)
        assertNotNull(back)
        assertEquals("测试库A", back!!.libraryName)
    }

    @Test
    fun `空库名不写入载荷旧载荷缺键反解回退空串`() {
        // 空串不写键（挂靠键同款可空口径）
        assertNull(UploadWorkSpec.itemToInputData(spec()).getString(UploadWorkSpec.KEY_LIBRARY_NAME))
        // 旧在途载荷缺库名键：反解回退空串（worker 归档分派按空串走 b 语义——收件箱
        // 来源仍 uploaded/，其它路径来源不动）
        val legacy = androidx.work.Data.Builder()
            .putString(UploadWorkSpec.KEY_LOCAL_ID, "local-1")
            .putString(UploadWorkSpec.KEY_URI, "/storage/emulated/0/.dl/a.jpg")
            .putString(UploadWorkSpec.KEY_LIBRARY_ID, "lib-uuid")
            .putString(UploadWorkSpec.KEY_DIR, "")
            .putString(UploadWorkSpec.KEY_DISPLAY_NAME, "a.jpg")
            .putLong(UploadWorkSpec.KEY_SIZE_BYTES, 1L)
            .build()
        val back = UploadWorkSpec.specFromInputData(legacy)
        assertNotNull(back)
        assertEquals("", back!!.libraryName)
    }

    // ---- alreadyArchived 键（2026-10-01 归档一键上传） ----

    @Test
    fun `alreadyArchived随载荷往返无损`() {
        val data = UploadWorkSpec.itemToInputData(spec(alreadyArchived = true))
        val back = UploadWorkSpec.specFromInputData(data)
        assertNotNull(back)
        assertTrue(back!!.alreadyArchived)
    }

    @Test
    fun `默认不写alreadyArchived键旧载荷缺键反解回退false`() {
        // 既有直传管道 spec 默认 alreadyArchived=false：不写键（可空键同款口径）
        assertFalse(
            UploadWorkSpec.itemToInputData(spec())
                .getBoolean(UploadWorkSpec.KEY_ALREADY_ARCHIVED, false),
        )
        // 旧在途载荷缺键：反解回退 false，worker 维持既有归档行为
        val legacy = androidx.work.Data.Builder()
            .putString(UploadWorkSpec.KEY_LOCAL_ID, "local-1")
            .putString(UploadWorkSpec.KEY_URI, "/storage/emulated/0/.dl/a.jpg")
            .putString(UploadWorkSpec.KEY_LIBRARY_ID, "lib-uuid")
            .putString(UploadWorkSpec.KEY_DIR, "")
            .putString(UploadWorkSpec.KEY_DISPLAY_NAME, "a.jpg")
            .putLong(UploadWorkSpec.KEY_SIZE_BYTES, 1L)
            .build()
        val back = UploadWorkSpec.specFromInputData(legacy)
        assertNotNull(back)
        assertFalse(back!!.alreadyArchived)
    }

    // ---- 兼容锁定：旧在途载荷（含已退役挂靠键）反解为纯上传 ----

    /**
     * 协议批 2026-09-25：上传挂靠参数（authorId/authorName/source）随协议退役，
     * 键位常量与新载荷一并拆除。WorkManager 在途旧队列可能仍携带挂靠键——
     * Data 反解按「未知键忽略」语义收敛为纯上传任务（缺读新键即静默降级），本组
     * 用例锁定该兼容口径：反解成功、必需字段无损。
     */
    @Test
    fun `含未知挂靠键的旧载荷反解为纯上传且正常执行`() {
        val legacyWithAttach = androidx.work.Data.Builder()
            .putString(UploadWorkSpec.KEY_LOCAL_ID, "local-1")
            .putString(UploadWorkSpec.KEY_URI, "content://media/external/images/1")
            .putString(UploadWorkSpec.KEY_LIBRARY_ID, "lib-uuid")
            .putString(UploadWorkSpec.KEY_DIR, "photos/2026")
            .putString(UploadWorkSpec.KEY_DISPLAY_NAME, "IMG_2026.jpg")
            .putLong(UploadWorkSpec.KEY_SIZE_BYTES, 12345L)
            // 旧版挂靠键（本版已删常量，按字符串字面量写）：反解必须整体忽略
            .putString("authorId", "a-1")
            .putString("authorName", "旧作者")
            .putStringArray("sources", arrayOf("site-a", "site-f"))
            .build()
        val back = UploadWorkSpec.specFromInputData(legacyWithAttach)
        assertNotNull(back)
        assertEquals("local-1", back!!.localId)
        assertEquals("content://media/external/images/1", back.uri)
        assertEquals("lib-uuid", back.libraryId)
        assertEquals("photos/2026", back.dir)
        assertEquals("IMG_2026.jpg", back.displayName)
        assertEquals(12345L, back.sizeBytes)
    }

    @Test
    fun `旧载荷无挂靠键反解为纯上传`() {
        // 兼容口径：挂靠批之前形态的入队载荷（只写必需键）照常反解
        val legacy = androidx.work.Data.Builder()
            .putString(UploadWorkSpec.KEY_LOCAL_ID, "local-1")
            .putString(UploadWorkSpec.KEY_URI, "content://media/external/images/1")
            .putString(UploadWorkSpec.KEY_LIBRARY_ID, "lib-uuid")
            .putString(UploadWorkSpec.KEY_DIR, "photos/2026")
            .putString(UploadWorkSpec.KEY_DISPLAY_NAME, "IMG_2026.jpg")
            .putLong(UploadWorkSpec.KEY_SIZE_BYTES, 12345L)
            .build()
        val back = UploadWorkSpec.specFromInputData(legacy)
        assertNotNull(back)
        assertEquals("IMG_2026.jpg", back!!.displayName)
        assertEquals(12345L, back.sizeBytes)
    }

    @Test
    fun `载荷缺失键返回null走终局失败`() {
        val data = androidx.work.Data.Builder()
            .putString(UploadWorkSpec.KEY_LOCAL_ID, "local-1")
            .putString(UploadWorkSpec.KEY_DISPLAY_NAME, "IMG_2026.jpg")
            .build()
        assertNull(UploadWorkSpec.specFromInputData(data))
    }

    @Test
    fun `tag前缀反查localId`() {
        val tags = setOf("qm-upload", UploadWorkSpec.TAG_ITEM_PREFIX + "local-9")
        assertEquals("local-9", UploadWorkSpec.localIdFromTag(tags))
        assertNull(UploadWorkSpec.localIdFromTag(setOf("qm-upload")))
    }

    // ---- 失败重试状态机 ----

    @Test
    fun `成功映射为success并携带最终文件名`() {
        val result = UploadWorkSpec.outcomeToResult(
            UploadOutcome.Success(finalFileName = "IMG_2026 (2).jpg"),
            runAttemptCount = 0,
        )
        val success = result as ListenableWorker.Result.Success
        assertEquals("IMG_2026 (2).jpg", success.outputData.getString(UploadWorkSpec.KEY_FINAL_FILE_NAME))
    }

    // ---- 挂靠批：已入库但挂靠失败的终态映射 ----

    @Test
    fun `挂靠失败映射为success并携带标志与补挂指引`() {
        val result = UploadWorkSpec.outcomeToResult(
            UploadOutcome.AttachFailed(finalFileName = "a.jpg", attachMessage = "来源挂靠失败"),
            runAttemptCount = 0,
        )
        // 必须是 Success 类型（同取消通道依据）：failure 会级联杀链，retry 等于重复上传文件
        val success = result as ListenableWorker.Result.Success
        assertEquals("a.jpg", success.outputData.getString(UploadWorkSpec.KEY_FINAL_FILE_NAME))
        assertTrue(success.outputData.getBoolean(UploadWorkSpec.KEY_ATTACH_FAILED, false))
        val message = success.outputData.getString(UploadWorkSpec.KEY_ERROR_MESSAGE)
        assertTrue(message!!.contains("已入库但挂靠失败"))
        assertTrue(message.contains("来源挂靠失败"))
        assertTrue(message.contains("作品详情→作者→编辑 补挂"))
    }

    @Test
    fun `挂靠失败不产生retry与failure`() {
        val attachFailed = UploadWorkSpec.outcomeToResult(
            UploadOutcome.AttachFailed("a.jpg", "x"),
            runAttemptCount = 0,
        )
        assertTrue(attachFailed is ListenableWorker.Result.Success)
        assertFalse(attachFailed is ListenableWorker.Result.Retry)
        assertFalse(attachFailed is ListenableWorker.Result.Failure)
    }

    @Test
    fun `永久失败映射为failure并透传文案`() {
        val result = UploadWorkSpec.outcomeToResult(
            UploadOutcome.Permanent(serverMessage = "UPLOAD_DISABLED 上传已被关闭"),
            runAttemptCount = 0,
        )
        val failure = result as ListenableWorker.Result.Failure
        assertEquals("UPLOAD_DISABLED 上传已被关闭", failure.outputData.getString(UploadWorkSpec.KEY_ERROR_MESSAGE))
    }

    @Test
    fun `可重试失败未耗尽额度走retry`() {
        for (attempt in 0 until UploadWorkSpec.MAX_RETRIES) {
            val result = UploadWorkSpec.outcomeToResult(
                UploadOutcome.Retryable(reason = "网络异常"),
                runAttemptCount = attempt,
            )
            assertTrue("attempt=$attempt 应为 retry", result is ListenableWorker.Result.Retry)
        }
    }

    @Test
    fun `可重试失败耗尽额度转终局failure`() {
        val result = UploadWorkSpec.outcomeToResult(
            UploadOutcome.Retryable(reason = "网络异常"),
            runAttemptCount = UploadWorkSpec.MAX_RETRIES,
        )
        val failure = result as ListenableWorker.Result.Failure
        val message = failure.outputData.getString(UploadWorkSpec.KEY_ERROR_MESSAGE)
        assertTrue(message!!.contains("重试 ${UploadWorkSpec.MAX_RETRIES} 次"))
    }

    @Test
    fun `用户取消映射为success并携带取消标志与文案`() {
        val result = UploadWorkSpec.outcomeToResult(
            UploadOutcome.Cancelled,
            runAttemptCount = 0,
        )
        // 必须是 Success 类型（批C 342 笔 P1 返工）：failure 会经 WorkManager 引擎
        // iterativelyFailWorkAndDependents 级联把 unique 链上后续任务全部标 FAILED
        // （永不执行）——取消走 success 载荷承载语义，下游正常解锁执行
        val success = result as ListenableWorker.Result.Success
        assertTrue(success.outputData.getBoolean(UploadWorkSpec.KEY_CANCELLED, false))
        assertEquals(UploadWorkSpec.CANCELLED_MESSAGE, success.outputData.getString(UploadWorkSpec.KEY_ERROR_MESSAGE))
    }

    @Test
    fun `取消不传播——success类型即解锁下游的唯一前提`() {
        // 传播语义的纯函数表达：引擎只对 Failure 级联（CancelWorkRunnable/
        // iterativelyFailWorkAndDependents），Success 恒不级联。断言三种终态映射的
        // 类型面——取消与成功同为 Success（不触发级联）、永久失败与重试耗尽为 Failure
        // （既有级联语义，非本批取消路径）。
        val cancelled = UploadWorkSpec.outcomeToResult(UploadOutcome.Cancelled, 0)
        val success = UploadWorkSpec.outcomeToResult(UploadOutcome.Success("a.jpg"), 0)
        assertTrue(cancelled is ListenableWorker.Result.Success)
        assertTrue(success is ListenableWorker.Result.Success)

        val permanent = UploadWorkSpec.outcomeToResult(UploadOutcome.Permanent("4xx"), 0)
        val exhausted = UploadWorkSpec.outcomeToResult(
            UploadOutcome.Retryable("网络异常"),
            UploadWorkSpec.MAX_RETRIES,
        )
        assertTrue(permanent is ListenableWorker.Result.Failure)
        assertTrue(exhausted is ListenableWorker.Result.Failure)
    }

    @Test
    fun `取消标记注册表置位与消费`() = kotlinx.coroutines.runBlocking {
        val registry = UploadCancelRegistry(MemoryUploadPreferences())
        assertFalse(registry.isCancelled("local-1"))
        registry.cancel("local-1")
        assertTrue(registry.isCancelled("local-1"))
        // 幂等置位 + consume 清除
        registry.cancel("local-1")
        assertTrue(registry.isCancelled("local-1"))
        registry.forgetCompleted(setOf("local-1"))
        assertFalse(registry.isCancelled("local-1"))
    }

    // ---- 进度计算 ----

    @Test
    fun `进度百分比钳制在0到100`() {
        assertEquals(0, UploadWorkSpec.progressPercent(0, 100))
        assertEquals(50, UploadWorkSpec.progressPercent(50, 100))
        assertEquals(100, UploadWorkSpec.progressPercent(100, 100))
        assertEquals(100, UploadWorkSpec.progressPercent(150, 100))
    }

    @Test
    fun `总长未知进度恒0`() {
        assertEquals(0, UploadWorkSpec.progressPercent(50, -1))
        assertEquals(0, UploadWorkSpec.progressPercent(50, 0))
    }
}
