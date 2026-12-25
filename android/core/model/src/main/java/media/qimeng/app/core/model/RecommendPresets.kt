package media.qimeng.app.core.model

/**
 * 动态自适应推荐模式（v2，ADR-0060）：
 * 取代旧版 4 预设 9 维小数权重数值表；服务端仅凭 mode 驱动自适应引擎，客户端只读写此枚举。
 */
enum class RecommendMode(
    val apiValue: String,
    val label: String,
) {
    /** 智能推荐（默认）：近期与长期兴趣动态均衡 + 经典回温 + 适度未看探索 + 自动防连刷 */
    SMART(apiValue = "smart", label = "智能推荐"),

    /** 精准对味：强化近期高回看与长停留对应的标签子集、角色、作者与作品亲和度 */
    FOCUSED(apiValue = "focused", label = "精准对味"),

    /** 探索发现：降低已常看权重，优先挖掘未看冷门、久别老内容与最新入库 */
    EXPLORE(apiValue = "explore", label = "探索发现");

    companion object {
        val DEFAULT: RecommendMode = SMART

        fun fromApiValue(raw: String?): RecommendMode =
            entries.firstOrNull { it.apiValue == raw } ?: DEFAULT
    }
}
