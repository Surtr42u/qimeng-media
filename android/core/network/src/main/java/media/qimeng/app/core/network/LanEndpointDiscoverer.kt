package media.qimeng.app.core.network

/**
 * 局域网 UDP 发现桥接端口（T-08 第 2 层）：
 * 接口位于 `:core:network` 供 [ServerFailoverCoordinator] 注入及 JVM 单测 mock，
 * 生产绑定在 `:core:data` `DataModule` 中委托既有的 `LanServerDiscovery`。
 * 返回结果仅为未经验证的地址候选，切服前必须经零凭据匿名 `/api/v1/instance` 严格校验 `instanceId`。
 */
fun interface LanEndpointDiscoverer {
    suspend fun discover(hintUrls: List<String>): List<String>

    companion object {
        val NONE: LanEndpointDiscoverer = LanEndpointDiscoverer { emptyList() }
    }
}
