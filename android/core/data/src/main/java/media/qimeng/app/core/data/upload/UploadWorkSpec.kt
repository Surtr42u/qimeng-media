package media.qimeng.app.core.data.upload

import androidx.work.Data
import androidx.work.ListenableWorker
import androidx.work.workDataOf
import media.qimeng.app.core.model.UploadRules
import media.qimeng.app.core.network.ServerRequestBinding

/**
 * 上传队列的工作契约（M4-5）：唯一链名 / Data 键位 / 输入输出映射 / 终局状态机。
 * 全部纯函数（无 Android 组件调用），单测锁定入队载荷与失败重试状态机。
 *
 * 串行语义说明（冻结架构，不自造锁）：所有上传请求进同一个 [UNIQUE_WORK_NAME]
 * unique 链（ExistingWorkPolicy.APPEND_OR_REPLACE）——WorkManager 官方保证 unique
 * work 链内严格串行（并发=1，避免服务端扫描压力，HANDOVER_APP M4-5 冻结口径）。
 */
object UploadWorkSpec {

    /** unique 链名：全 App 唯一，串行即由它保证 */
    const val UNIQUE_WORK_NAME = "qm-upload-serial-queue"

    /** 全部上传任务的公共 tag（诊断/批量观察用） */
    const val TAG_UPLOAD = "qm-upload"

    /** 单任务 tag 前缀 + localId（WorkInfo 反查客户端任务标识） */
    const val TAG_ITEM_PREFIX = "qm-upload-item:"

    // 展示名在 WorkManager tag 持久化，进程重建后尚未执行的任务也能显示原名。
    // 只放文件名，不放源 URI、路径或 token；旧任务无 tag 沿用通用名回退。
    private const val TAG_DISPLAY_NAME_PREFIX = "qm-upload-name:"
    fun displayNameTag(name: String): String = TAG_DISPLAY_NAME_PREFIX + name
    fun displayNameFromTags(tags: Set<String>): String? =
        tags.firstOrNull { it.startsWith(TAG_DISPLAY_NAME_PREFIX) }?.removePrefix(TAG_DISPLAY_NAME_PREFIX)

    // ---- 输入 Data 键位（enqueue 写入，worker 读取） ----
    const val KEY_LOCAL_ID = "localId"
    const val KEY_URI = "uri"
    const val KEY_LIBRARY_ID = "libraryId"
    const val KEY_TARGET_SERVER_URL = "targetServerUrl"
    /** 入队时会话绑定的服务端实例 UUID（Phase 3 D-07：同实例主/备无感切网时允许无缝续传；缺键兼容旧载荷）。 */
    const val KEY_TARGET_INSTANCE_ID = "targetInstanceId"
    const val KEY_DIR = "dir"
    const val KEY_DISPLAY_NAME = "displayName"
    const val KEY_SIZE_BYTES = "sizeBytes"
    /** 编辑后的落库文件名（入队时已解析为实际值——非空恒写；旧在途载荷缺键回退 displayName） */
    const val KEY_UPLOAD_FILE_NAME = "uploadFileName"
    /** 自动挂靠作者 id（可空键：不带挂靠的任务不写） */
    const val KEY_ATTACH_AUTHOR_ID = "attachAuthorId"
    /** 自动挂靠来源词数组（可空键：不带挂靠的任务不写；mode=append 由 worker 侧固定） */
    const val KEY_ATTACH_SOURCES = "attachSources"
    /**
     * 目标库展示名（2026-09-28 上传归档文件夹功能：worker 归档分派用——归档根已设置且
     * 库名非空才走 <归档根>/<库名>/ 新路径）。空串不写键（挂靠键同款可空口径），
     * 旧在途载荷缺键反解回退空串。
     */
    const val KEY_LIBRARY_NAME = "libraryName"

    /**
     * 源文件已在归档根标志（2026-10-01 归档一键上传）：true = 条目来自归档文件夹一键上传，
     * worker 不再二次归档；外部服务器确认入库后清理该归档副本，本机上传继续保留。
     * 清理前复核归档范围与入队 size/mtime。仅 true 时写键，旧在途载荷缺键
     * 反解回退 false（既有归档行为不变）。
     */
    const val KEY_ALREADY_ARCHIVED = "alreadyArchived"

    // ---- 过程/输出 Data 键位（worker setProgress / Result.outputData） ----
    const val KEY_PROGRESS_PERCENT = "progressPercent"
    const val KEY_FINAL_FILE_NAME = "finalFileName"
    const val KEY_ERROR_MESSAGE = "errorMessage"
    /** 目标拒绝是业务失败；底层成功结束以保留队列后续任务。 */
    const val KEY_TARGET_REJECTED = "targetRejected"

    fun targetRejectedResult(message: String): ListenableWorker.Result = ListenableWorker.Result.success(
        workDataOf(KEY_TARGET_REJECTED to true, KEY_ERROR_MESSAGE to message),
    )

    /**
     * 挂靠失败标志（挂靠批）：outputData 键。挂靠失败 = 文件已入库——终态必须走
     * **Result.success + 本标志**（failure 会经 iterativelyFailWorkAndDependents 级联杀链，
     * 与取消通道同一依据），队列映射在 State.SUCCEEDED 侧识别本标志落 UploadStatus.ATTACH_FAILED。
     */
    const val KEY_ATTACH_FAILED = "attachFailed"

    /**
     * 取消标志（批C 任务Q C-2，342 笔返工改走 success 载荷）：outputData 键。
     * 取消终态映射为 **Result.success + 本标志**——不落 failure（failure 会经
     * iterativelyFailWorkAndDependents 级联杀链，见 [outcomeToResult] 注释）；
     * 队列映射在 State.SUCCEEDED 与 State.FAILED 两侧都识别本标志落
     * UploadStatus.CANCELLED。
     */
    const val KEY_CANCELLED = "cancelled"
    const val KEY_SOURCE_MTIME = "source_mtime"

    /** 首次上传固定本次入队时间；归档再传保留手机入库时间，重试不重新取时。 */
    fun uploadTimestamp(alreadyArchived: Boolean, sourceMtime: Long?, enqueuedAt: Long): Long? =
        if (alreadyArchived) sourceMtime else enqueuedAt

    /**
     * 重试上限（次）。第 1 次执行 + 最多 3 次重试 = 4 次尝试；超过即终局失败
     * （文案进 KEY_ERROR_MESSAGE）。退避节奏由请求侧 BackoffPolicy.EXPONENTIAL +
     * MIN_BACKOFF_MILLIS（10s，WorkManager 系统钳制下限）决定。
     */
    const val MAX_RETRIES = 3

    /**
     * 入队载荷：一个任务的全部执行参数（worker 侧反解见 [specFromInputData]）。
     * uploadFileName 为入队时已解析的实际落库名（UploadItem.effectiveUploadName，
     * 恒非空）；attachAuthorId/attachSources 可空 = 不带挂靠（来源挂靠以作者存在为前提，
     * UI 侧单源保证，worker 防御性兜底见 [UploadAttacher]）。
     */
    data class UploadRequestSpec(
        val localId: String,
        val uri: String,
        val libraryId: String,
        val dir: String,
        val displayName: String,
        val sizeBytes: Long,
        val uploadFileName: String,
        val attachAuthorId: String? = null,
        val attachSources: List<String>? = null,
        /** 目标库展示名（空串 = 未解析到/旧载荷，worker 归档分派回退 uploaded/） */
        val libraryName: String = "",
        /** 源已在归档根：外部服务器确认入库后安全清理，本机上传保留。 */
        val alreadyArchived: Boolean = false,
        /** 入队地址身份；旧载荷缺省须拒绝发送，不猜当前目标。 */
        val targetServerUrl: String? = null,
        /** 入队时的服务端实例 UUID；同实例 LAN ↔ Tailscale 切换后允许无缝指向新活跃地址。 */
        val targetInstanceId: String? = null,
        val sourceMtime: Long? = null,
    )

    /**
     * 解析本次执行允许发送的目标服务端地址（Phase 3 D-07 与 ADR-0042 统一口径）：
     * 1. 入队缺少目标地址或当前无活跃地址 → null（拒绝）；
     * 2. 入队地址与当前活跃地址完全一致 → 沿用入队地址；
     * 3. 两者均携带非空且严格一致的 `instanceId`（已通过 D-07 匿名身份校验的无感主/备切换）→ 路由到当前活跃地址；
     * 4. 其他情况（跨实例换服、未绑定实例或登出）→ null（拒绝发送，防止跨服泄露）。
     */
    fun resolveTargetServerUrl(
        spec: UploadRequestSpec,
        currentServerUrl: String?,
        currentBoundInstanceId: String?,
    ): String? {
        val target = spec.targetServerUrl ?: return null
        val active = currentServerUrl?.takeIf { it.isNotBlank() } ?: return null
        val expectedInstanceId = spec.targetInstanceId?.takeIf { it.isNotBlank() }
        val currentInstanceId = currentBoundInstanceId?.takeIf { it.isNotBlank() }
        // 同 URL 复用不同实例时直接拒绝，避免同 IP:port 换服后误续传到另一实例
        if (expectedInstanceId != null && currentInstanceId != null && expectedInstanceId != currentInstanceId) {
            return null
        }
        if (ServerRequestBinding(target).matches(active)) return target
        if (expectedInstanceId != null && expectedInstanceId == currentInstanceId) {
            return active
        }
        return null
    }

    fun itemToInputData(spec: UploadRequestSpec): Data = Data.Builder()
        .putString(KEY_LOCAL_ID, spec.localId)
        .putString(KEY_URI, spec.uri)
        .putString(KEY_TARGET_SERVER_URL, spec.targetServerUrl)
        .putString(KEY_LIBRARY_ID, spec.libraryId)
        .putString(KEY_DIR, spec.dir)
        .putString(KEY_DISPLAY_NAME, spec.displayName)
        .putLong(KEY_SIZE_BYTES, spec.sizeBytes)
        .putString(KEY_UPLOAD_FILE_NAME, spec.uploadFileName)
        .apply {
            spec.targetInstanceId?.takeIf { it.isNotBlank() }?.let { putString(KEY_TARGET_INSTANCE_ID, it) }
            spec.sourceMtime?.let { putLong(KEY_SOURCE_MTIME, it) }
            // 可空键不写（缺键 = 不带挂靠/无库名；写 null 值会被 Data 拒绝）
            spec.attachAuthorId?.let { putString(KEY_ATTACH_AUTHOR_ID, it) }
            spec.attachSources?.takeIf { it.isNotEmpty() }?.let { putStringArray(KEY_ATTACH_SOURCES, it.toTypedArray()) }
            spec.libraryName.takeIf { it.isNotBlank() }?.let { putString(KEY_LIBRARY_NAME, it) }
            // 布尔标志只 true 时写键（缺键 = false，既有行为；与取消/挂靠失败输出键同口径）
            if (spec.alreadyArchived) putBoolean(KEY_ALREADY_ARCHIVED, true)
        }
        .build()

    /**
     * 反解入队载荷；缺任一必需键返回 null（worker 直接终局失败——防御性兜底）。
     * 兼容口径（冻结）：历史在途载荷可能缺新键——uploadFileName 缺失回退 displayName、
     * 挂靠键缺失 = 不带挂靠（纯上传）；更早挂靠批形态的 authorId/authorName/source
     * 等已删除键按 Data「未知键忽略」语义自然忽略。
     */
    fun specFromInputData(data: Data): UploadRequestSpec? {
        val localId = data.getString(KEY_LOCAL_ID) ?: return null
        val uri = data.getString(KEY_URI) ?: return null
        val libraryId = data.getString(KEY_LIBRARY_ID) ?: return null
        val dir = data.getString(KEY_DIR) ?: return null
        val displayName = data.getString(KEY_DISPLAY_NAME) ?: return null
        return UploadRequestSpec(
            localId = localId,
            targetServerUrl = data.getString(KEY_TARGET_SERVER_URL),
            targetInstanceId = data.getString(KEY_TARGET_INSTANCE_ID)?.takeIf { it.isNotBlank() },
            sourceMtime = data.getLong(KEY_SOURCE_MTIME, -1L).takeIf { it >= 0 },
            uri = uri,
            libraryId = libraryId,
            dir = dir,
            displayName = displayName,
            sizeBytes = data.getLong(KEY_SIZE_BYTES, -1L),
            uploadFileName = UploadRules.sanitizeFileName(data.getString(KEY_UPLOAD_FILE_NAME)?.takeIf { it.isNotBlank() } ?: displayName),
            attachAuthorId = data.getString(KEY_ATTACH_AUTHOR_ID),
            attachSources = data.getStringArray(KEY_ATTACH_SOURCES)?.toList(),
            // 缺键回退空串（挂靠键同款旧载荷兼容口径：归档分派侧按空串回退 uploaded/）
            libraryName = data.getString(KEY_LIBRARY_NAME).orEmpty(),
            // 缺键回退 false（旧在途载荷无此键，维持既有归档行为）
            alreadyArchived = data.getBoolean(KEY_ALREADY_ARCHIVED, false),
        )
    }

    /**
     * 可重试失败的重试额度判定（worker 与状态机共用同一条件，单一事实源）。
     */
    fun isRetryExhausted(runAttemptCount: Int): Boolean = runAttemptCount >= MAX_RETRIES

    /**
     * 失败重试状态机（单测锁定；批C 342 笔返工修正取消分支）：
     * - 成功 → success（携带最终文件名）；
     * - 已入库但挂靠失败（挂靠批）→ **success 携带挂靠失败标志**——文件已入库，重试
     *   worker 等于重复上传文件（挂靠批失败语义红线）；failure 同样会级联杀链（同取消
     *   通道依据），故走 success 载荷：KEY_FINAL_FILE_NAME + KEY_ATTACH_FAILED +
     *   KEY_ERROR_MESSAGE（补挂指引文案），下游任务正常解锁执行；
     * - 永久失败（服务端 4xx）→ failure（透传文案，不重试）；
     * - 用户取消（C-2）→ **success 携带 CANCELLED 标志**——取消绝不能映射 failure：
     *   WorkManager 引擎对 failure 会走 iterativelyFailWorkAndDependents 级联，把
     *   unique 链上该任务之后的全部排队任务标 FAILED（outputData 为空、永不执行、
     *   UI 显示「失败：未知原因」），直接违反「单任务取消」冻结语义（reviewer
     *   反汇编 work-runtime 2.11.2 实证，批C 341 笔 P1）；success 不级联，下游
     *   正常解锁执行，取消语义由输出键 [KEY_CANCELLED] 承载；
     * - 可重试失败 → 未耗尽重试额度走 retry（官方退避重试语义），耗尽转 failure
     *   （重试耗尽的 failure 同样会级联杀链——既有行为，串行队列全链共享同一
     *   重试命运在「耗尽」场景可接受；单任务取消场景已由 success 通道避开）。
     */
    fun outcomeToResult(outcome: UploadOutcome, runAttemptCount: Int, completionNote: String = ""): ListenableWorker.Result =
        when (outcome) {
            is UploadOutcome.Success -> ListenableWorker.Result.success(
                workDataOf(KEY_FINAL_FILE_NAME to outcome.finalFileName,
                    KEY_ERROR_MESSAGE to completionNote.takeIf { it.isNotBlank() }),
            )

            is UploadOutcome.AttachFailed ->
                // 绝不 retry/failure：文件已入库（重试=重复上传），failure 会级联杀链——
                // 唯一终态 = success + 挂靠失败标志（UI 据此落 ATTACH_FAILED 专项状态）
                ListenableWorker.Result.success(
                    workDataOf(
                        KEY_FINAL_FILE_NAME to outcome.finalFileName,
                        KEY_ATTACH_FAILED to true,
                        KEY_ERROR_MESSAGE to (attachFailedMessage(outcome.attachMessage) + completionNote),
                    ),
                )

            is UploadOutcome.Permanent -> ListenableWorker.Result.failure(
                workDataOf(KEY_ERROR_MESSAGE to outcome.serverMessage),
            )

            is UploadOutcome.Cancelled -> ListenableWorker.Result.success(
                workDataOf(
                    KEY_CANCELLED to true,
                    KEY_ERROR_MESSAGE to CANCELLED_MESSAGE,
                ),
            )

            is UploadOutcome.Retryable ->
                if (isRetryExhausted(runAttemptCount)) {
                    ListenableWorker.Result.failure(
                        workDataOf(
                            KEY_ERROR_MESSAGE to "重试 $MAX_RETRIES 次后仍失败：${outcome.reason}",
                        ),
                    )
                } else {
                    ListenableWorker.Result.retry()
                }
        }

    /** 用户取消的队列行文案（errorMessage 与通知共用，单一来源） */
    const val CANCELLED_MESSAGE = "已取消"

    /** 挂靠失败补挂指引（队列行 errorMessage 与完成通知共用，单一来源；含失败环节原因） */
    fun attachFailedMessage(attachMessage: String): String =
        "已入库但挂靠失败：$attachMessage；请到 作品详情→作者→编辑 补挂"

    /** 进度百分比（0..100 钳制；总长未知（<=0）恒 0，通知退化为不定进度文案）。 */
    fun progressPercent(bytesDone: Long, totalBytes: Long): Int {
        if (totalBytes <= 0) return 0
        val pct = (bytesDone * 100 / totalBytes).toInt()
        return pct.coerceIn(0, 100)
    }

    /** WorkInfo tag -> localId（非本队列 tag 返回 null）。 */
    fun localIdFromTag(tags: Set<String>): String? =
        tags.firstOrNull { it.startsWith(TAG_ITEM_PREFIX) }?.removePrefix(TAG_ITEM_PREFIX)
}
