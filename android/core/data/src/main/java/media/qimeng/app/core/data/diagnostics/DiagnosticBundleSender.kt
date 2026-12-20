package media.qimeng.app.core.data.diagnostics

import android.util.Log
import androidx.annotation.VisibleForTesting
import java.io.IOException
import javax.inject.Inject
import javax.inject.Singleton
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import media.qimeng.app.core.data.repository.BusinessApiFactory
import media.qimeng.sdk.infrastructure.ClientException
import media.qimeng.sdk.infrastructure.ResponseType
import media.qimeng.sdk.models.DiagnosticBundleEvent
import media.qimeng.sdk.models.DiagnosticBundleMemorySummary
import media.qimeng.sdk.models.DiagnosticBundleTrigger
import media.qimeng.sdk.models.DiagnosticBundleUpload

/** 单份诊断包上传结果分类：成功删盘 / 永久拒收丢弃 / 可重试退避。 */
enum class DiagnosticBundleSendResult {
    SUCCESS,
    DROP_PERMANENT,
    RETRY_LATER,
}

/** 诊断包出网端口（接口化便于纯 JVM 单测覆盖 200/201/400/404/429/5xx 语义）。 */
interface DiagnosticBundleSender {
    suspend fun send(bundle: PendingDiagnosticBundle): DiagnosticBundleSendResult
}

/**
 * 生成 SDK 诊断包上传实现（`POST /api/v1/diagnostics/bundles`）：
 * - 未登录（无有效会话 Token）直接返回 [DiagnosticBundleSendResult.RETRY_LATER] 保留待传，
 *   避免未登录请求触发 401 全局登出广播；
 * - HTTP `200`/`201` → [DiagnosticBundleSendResult.SUCCESS]（删盘）；
 * - HTTP `400`/`404` → [DiagnosticBundleSendResult.DROP_PERMANENT]（不可重试，删盘防死循环）；
 * - HTTP `429`/`5xx`/网络异常 → [DiagnosticBundleSendResult.RETRY_LATER]（退避重试）。
 */
@Singleton
class SdkDiagnosticBundleSender @Inject constructor(
    private val apiFactory: BusinessApiFactory,
) : DiagnosticBundleSender {

    override suspend fun send(bundle: PendingDiagnosticBundle): DiagnosticBundleSendResult =
        withContext(Dispatchers.IO) {
            if (!apiFactory.hasAuthToken()) {
                return@withContext DiagnosticBundleSendResult.RETRY_LATER
            }
            try {
                val response = apiFactory.create()
                    .uploadDiagnosticBundleWithHttpInfo(bundle.toSdkUpload())
                classifyStatus(response.responseType, response.statusCode)
            } catch (e: CancellationException) {
                throw e
            } catch (e: ClientException) {
                if (e.statusCode == HTTP_BAD_REQUEST || e.statusCode == HTTP_NOT_FOUND) {
                    DiagnosticBundleSendResult.DROP_PERMANENT
                } else {
                    DiagnosticBundleSendResult.RETRY_LATER
                }
            } catch (e: IOException) {
                Log.w(LOG_TAG, "upload diagnostic bundle io-failed id=${bundle.bundleId}: ${e.message}")
                DiagnosticBundleSendResult.RETRY_LATER
            } catch (e: Exception) {
                Log.w(LOG_TAG, "upload diagnostic bundle failed id=${bundle.bundleId}: ${e.message}")
                DiagnosticBundleSendResult.RETRY_LATER
            }
        }

    @VisibleForTesting
    internal fun toSdkUpload(bundle: PendingDiagnosticBundle): DiagnosticBundleUpload =
        bundle.toSdkUpload()

    private fun PendingDiagnosticBundle.toSdkUpload(): DiagnosticBundleUpload =
        DiagnosticBundleUpload(
            bundleId = bundleId,
            trigger = trigger.toSdkTrigger(),
            triggeredAtMs = triggeredAtMs,
            summary = summary,
            appVersion = appVersion,
            revision = revision,
            deviceModel = deviceModel,
            osApi = osApi,
            networkType = networkType,
            page = page,
            memorySummary = memorySummary?.let { mem ->
                DiagnosticBundleMemorySummary(
                    javaUsedMb = mem.javaUsedMb,
                    javaMaxMb = mem.javaMaxMb,
                    nativeAllocatedMb = mem.nativeAllocatedMb,
                    trimLevel = mem.trimLevel,
                )
            },
            events = events.map { ev ->
                DiagnosticBundleEvent(
                    tsMs = ev.tsMs,
                    kind = ev.kind,
                    name = ev.name,
                    durationMs = ev.durationMs,
                    level = ev.level,
                    detail = ev.detail,
                    page = ev.page,
                )
            },
        )

    private fun DiagnosticTrigger.toSdkTrigger(): DiagnosticBundleTrigger = when (this) {
        DiagnosticTrigger.JANK -> DiagnosticBundleTrigger.DiagnosticBundleTriggerJank
        DiagnosticTrigger.WATCHDOG -> DiagnosticBundleTrigger.DiagnosticBundleTriggerWatchdog
        DiagnosticTrigger.SLOW_IMAGE -> DiagnosticBundleTrigger.DiagnosticBundleTriggerSlowImage
        DiagnosticTrigger.PLAYER_STALL -> DiagnosticBundleTrigger.DiagnosticBundleTriggerPlayerStall
        DiagnosticTrigger.PLAYER_ERROR -> DiagnosticBundleTrigger.DiagnosticBundleTriggerPlayerError
        DiagnosticTrigger.NETWORK_ERROR -> DiagnosticBundleTrigger.DiagnosticBundleTriggerNetworkError
        DiagnosticTrigger.CRASH -> DiagnosticBundleTrigger.DiagnosticBundleTriggerCrash
        DiagnosticTrigger.MANUAL -> DiagnosticBundleTrigger.DiagnosticBundleTriggerManual
    }

    companion object {
        private const val LOG_TAG = "DiagBundleSender"
        private const val HTTP_OK = 200
        private const val HTTP_CREATED = 201
        private const val HTTP_BAD_REQUEST = 400
        private const val HTTP_NOT_FOUND = 404

        internal fun classifyStatus(
            responseType: ResponseType,
            statusCode: Int,
        ): DiagnosticBundleSendResult = when {
            responseType == ResponseType.Success && (statusCode == HTTP_OK || statusCode == HTTP_CREATED) ->
                DiagnosticBundleSendResult.SUCCESS
            statusCode == HTTP_BAD_REQUEST || statusCode == HTTP_NOT_FOUND ->
                DiagnosticBundleSendResult.DROP_PERMANENT
            else -> DiagnosticBundleSendResult.RETRY_LATER
        }
    }
}
