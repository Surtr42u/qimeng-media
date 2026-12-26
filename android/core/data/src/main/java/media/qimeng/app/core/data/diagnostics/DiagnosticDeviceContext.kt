package media.qimeng.app.core.data.diagnostics

import android.content.Context
import android.content.pm.PackageManager
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import dagger.hilt.android.qualifiers.ApplicationContext
import javax.inject.Inject
import javax.inject.Singleton

/** 客户端诊断设备与网络上下文快照（严格禁止采集任何设备序列号或 ANDROID_ID）。 */
data class DiagnosticDeviceSnapshot(
    val appVersion: String? = null,
    val revision: String? = null,
    val deviceModel: String? = null,
    val osApi: Int? = null,
    val networkType: String? = null,
)

/** 诊断元信息提供端口（接口化保证 JVM 单测不依赖 Android Framework stub）。 */
interface DiagnosticDeviceContext {
    fun current(): DiagnosticDeviceSnapshot

    companion object {
        val EMPTY: DiagnosticDeviceContext = object : DiagnosticDeviceContext {
            override fun current(): DiagnosticDeviceSnapshot = DiagnosticDeviceSnapshot()
        }
    }
}

/** 纯函数应用版本规范化：同时存在 `versionName` 与正数 `versionCode` 时格式化为 `name (code)`，并钳制到 32 字符。 */
internal fun formatDiagnosticAppVersion(
    versionName: String?,
    versionCode: Long?,
): String? {
    val cleanName = versionName?.trim()?.takeIf { it.isNotEmpty() } ?: return null
    val combined = if (versionCode != null && versionCode > 0L) {
        "$cleanName ($versionCode)"
    } else {
        cleanName
    }
    return combined.take(ClientLogRecorder.APP_VERSION_MAX_CHARS)
}

/** 纯函数设备型号规范化：仅使用 manufacturer/model，避免重复前缀并钳制到协议长度上限。 */
internal fun formatDiagnosticDeviceModel(
    manufacturer: String?,
    model: String?,
): String? {
    val cleanManufacturer = manufacturer?.trim().orEmpty()
    val cleanModel = model?.trim().orEmpty()
    val combined = when {
        cleanModel.isEmpty() && cleanManufacturer.isEmpty() -> return null
        cleanModel.isEmpty() -> cleanManufacturer
        cleanManufacturer.isEmpty() -> cleanModel
        cleanModel.startsWith(cleanManufacturer, ignoreCase = true) -> cleanModel
        else -> "$cleanManufacturer $cleanModel"
    }
    return combined.take(ClientLogRecorder.DEVICE_MODEL_MAX_CHARS)
}

/** 纯函数网络类型归类：对齐 OpenAPI `networkType` 枚举口径（maxLength 24）。 */
internal fun classifyDiagnosticNetworkType(
    isConnected: Boolean,
    hasWifi: Boolean,
    hasCellular: Boolean,
    hasEthernet: Boolean,
    hasVpn: Boolean,
): String = when {
    !isConnected -> "offline"
    hasEthernet -> "ethernet"
    hasWifi -> "wifi"
    hasCellular -> "cellular"
    hasVpn -> "vpn"
    else -> "unknown"
}

/**
 * Android 设备/版本/网络诊断元信息实现：
 * - 版本号来自 `PackageManager.getPackageInfo`；
 * - 机型仅读 `Build.MANUFACTURER` + `Build.MODEL`（严禁读取 `Build.SERIAL`/`ANDROID_ID`）；
 * - 网络类型经 `ConnectivityManager.getNetworkCapabilities(activeNetwork)` 实时归类。
 */
@Singleton
class AndroidDiagnosticDeviceContext @Inject constructor(
    @ApplicationContext context: Context,
) : DiagnosticDeviceContext {

    private val appContext = context.applicationContext

    private val cachedAppVersion: String? by lazy { resolveAppVersion(appContext) }
    private val cachedRevision: String? by lazy { resolveBuildRevision(appContext) }
    private val cachedDeviceModel: String? by lazy {
        formatDiagnosticDeviceModel(Build.MANUFACTURER, Build.MODEL)
    }
    private val cachedOsApi: Int? = Build.VERSION.SDK_INT.takeIf { it > 0 }

    override fun current(): DiagnosticDeviceSnapshot = DiagnosticDeviceSnapshot(
        appVersion = cachedAppVersion,
        revision = cachedRevision,
        deviceModel = cachedDeviceModel,
        osApi = cachedOsApi,
        networkType = resolveNetworkType(appContext),
    )

    private fun resolveAppVersion(context: Context): String? = runCatching {
        val packageManager = context.packageManager
        val info = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            packageManager.getPackageInfo(
                context.packageName,
                PackageManager.PackageInfoFlags.of(0L),
            )
        } else {
            @Suppress("DEPRECATION")
            packageManager.getPackageInfo(context.packageName, 0)
        }
        val versionCode = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            info.longVersionCode
        } else {
            @Suppress("DEPRECATION")
            info.versionCode.toLong()
        }
        formatDiagnosticAppVersion(info.versionName, versionCode)
    }.getOrNull()

    private fun resolveBuildRevision(context: Context): String? = runCatching {
        val packageManager = context.packageManager
        val appInfo = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            packageManager.getApplicationInfo(
                context.packageName,
                PackageManager.ApplicationInfoFlags.of(PackageManager.GET_META_DATA.toLong()),
            )
        } else {
            @Suppress("DEPRECATION")
            packageManager.getApplicationInfo(context.packageName, PackageManager.GET_META_DATA)
        }
        appInfo.metaData?.getString(META_BUILD_REVISION)
            ?.trim()
            ?.takeIf { it.isNotEmpty() }
            ?.take(ClientLogRecorder.REVISION_MAX_CHARS)
    }.getOrNull()

    private fun resolveNetworkType(context: Context): String = runCatching {
        val cm = context.getSystemService(ConnectivityManager::class.java) ?: return "unknown"
        val active = cm.activeNetwork ?: return "offline"
        val caps = cm.getNetworkCapabilities(active) ?: return "offline"
        classifyDiagnosticNetworkType(
            isConnected = true,
            hasWifi = caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI),
            hasCellular = caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR),
            hasEthernet = caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET),
            hasVpn = caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN),
        )
    }.getOrDefault("unknown")

    private companion object {
        const val META_BUILD_REVISION = "qimeng.build.revision"
    }
}
