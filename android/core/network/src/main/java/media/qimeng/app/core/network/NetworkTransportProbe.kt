package media.qimeng.app.core.network

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import dagger.hilt.android.qualifiers.ApplicationContext
import kotlinx.coroutines.channels.awaitClose
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.callbackFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import javax.inject.Inject
import javax.inject.Singleton

/** 设备当前网络传输形态（用于 Phase 3 D-07 蜂窝直跳私网主地址与回连局域网策略）。 */
enum class NetworkTransportKind {
    /** 存在 Wi-Fi 或以太网传输（无论是否叠加 Tailscale VPN），局域网主地址有条件可达。 */
    WIFI_OR_LAN,

    /** 仅存在移动蜂窝网络（含蜂窝 + Tailscale VPN），RFC1918 私网局域网主地址必然不可达，应直跳备用地址。 */
    CELLULAR_ONLY,

    /** 无活跃默认网络。 */
    OFFLINE,

    /** 其余无法确定底层是否为局域网的传输形态（如仅报告 VPN 或蓝牙网络），不做蜂窝跳过假设。 */
    OTHER,
}

/** 可注入的网络传输探测器（接口化保证切网状态机纯 JVM 单测，不依赖 Robolectric）。 */
interface NetworkTransportProbe {
    fun currentTransport(): NetworkTransportKind
    val transportChanges: Flow<NetworkTransportKind>
}

/**
 * 纯函数分类器：Wi-Fi/以太网优先于蜂窝（避免双开时误判蜂窝）；
 * Tailscale VPN 叠加蜂窝时 Android 同时报告 TRANSPORT_VPN + TRANSPORT_CELLULAR（无 Wi-Fi/以太网），
 * 此处准确归类为 [NetworkTransportKind.CELLULAR_ONLY]。
 */
internal fun classifyNetworkTransport(
    isConnected: Boolean,
    hasWifiOrEthernet: Boolean,
    hasCellular: Boolean,
): NetworkTransportKind = when {
    !isConnected -> NetworkTransportKind.OFFLINE
    hasWifiOrEthernet -> NetworkTransportKind.WIFI_OR_LAN
    hasCellular -> NetworkTransportKind.CELLULAR_ONLY
    else -> NetworkTransportKind.OTHER
}

@Singleton
class AndroidNetworkTransportProbe @Inject constructor(
    @ApplicationContext private val context: Context,
) : NetworkTransportProbe {

    override fun currentTransport(): NetworkTransportKind {
        val cm = connectivityManager() ?: return NetworkTransportKind.OTHER
        val capabilities = runCatching { cm.getNetworkCapabilities(cm.activeNetwork) }.getOrNull()
        return capabilities.toTransportKind()
    }

    override val transportChanges: Flow<NetworkTransportKind> = callbackFlow {
        val cm = connectivityManager()
        if (cm == null) {
            trySend(NetworkTransportKind.OTHER)
            close()
            return@callbackFlow
        }
        trySend(currentTransport())
        val callback = object : ConnectivityManager.NetworkCallback() {
            override fun onAvailable(network: Network) {
                trySend(currentTransport())
            }

            override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
                trySend(networkCapabilities.toTransportKind())
            }

            override fun onLost(network: Network) {
                trySend(currentTransport())
            }
        }
        val registered = runCatching {
            cm.registerDefaultNetworkCallback(callback)
            true
        }.getOrDefault(false)
        if (!registered) {
            close()
            return@callbackFlow
        }
        awaitClose {
            runCatching { cm.unregisterNetworkCallback(callback) }
        }
    }.distinctUntilChanged()

    private fun connectivityManager(): ConnectivityManager? =
        runCatching { context.getSystemService(ConnectivityManager::class.java) }.getOrNull()

    private fun NetworkCapabilities?.toTransportKind(): NetworkTransportKind {
        if (this == null) return NetworkTransportKind.OFFLINE
        val hasLocalLan = hasTransport(NetworkCapabilities.TRANSPORT_WIFI) ||
            hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
        val hasCellular = hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)
        return classifyNetworkTransport(
            isConnected = true,
            hasWifiOrEthernet = hasLocalLan,
            hasCellular = hasCellular,
        )
    }
}
