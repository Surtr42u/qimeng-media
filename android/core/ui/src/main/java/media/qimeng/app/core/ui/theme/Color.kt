package media.qimeng.app.core.ui.theme

import androidx.compose.ui.graphics.Color

/**
 * 主题色板（「Obsidian Clean · 净澈暗炭 + 轻玻璃浮层」，三端统一视觉规范）。
 *
 * 暗色以净澈暗炭底幕（`#111216`）与柔和深炭卡片（`#181A20`）搭配低饱和蓝紫主色（`#8B9BFF`），
 * 浅色以清爽画廊白灰（`#F7F8FA` / `#FFFFFF`）搭配沉稳靛蓝主色（`#4B5CE6`），彻底消除
 * 旧版中性灰底与偏紫玻璃之间的视觉割裂。
 *
 * 带 alpha 的 soft 色（primary_soft/accent_soft）用于 ClassicBottomBar 选中指示器等
 * 浸润底场景，按新主色同源推导。
 */
object QimengBrandColors {
    /** 浏览回顾小时分布专用蓝色，双端同色；不改变全局主题语义。 */
    val ActivityBlue: Color = Color(0xFF53A4E8)
    val ActivityVideo: Color = Color(0xFFF5C95C)
    val ActivityAnimated: Color = Color(0xFF68CD9E)

    // ---------- 页面背景 / 表面（Obsidian Clean 画廊底色与卡片层次） ----------

    /** 浅色页面底色（清爽冷灰白画廊底） */
    val BgLight: Color = Color(0xFFF7F8FA)

    /** 深色页面底色（净澈暗炭底，与 DarkGlass 无缝融合） */
    val BgDark: Color = Color(0xFF111216)

    /** 浅色卡片面（纯白） */
    val SurfaceLight: Color = Color(0xFFFFFFFF)

    /** 深色卡片面（微抬暗炭面） */
    val SurfaceDark: Color = Color(0xFF181A20)

    /** 浅色软表面（输入/辅助区） */
    val SurfaceSoftLight: Color = Color(0xFFEFF1F5)

    /** 深色软表面（输入/辅助区） */
    val SurfaceSoftDark: Color = Color(0xFF20232B)

    // ---------- 主色（Obsidian Clean 靛蓝 / 柔靛） ----------

    /** 浅色主色（白底对比 5.29:1） */
    val PrimaryLight: Color = Color(0xFF4B5CE6)

    /** 深色主色（#111216 底对比 7.34:1） */
    val PrimaryDark: Color = Color(0xFF8B9BFF)

    /** 浅色主色浸润底（#4B5CE6 @ α≈10%，ClassicBottomBar 选中指示器） */
    val PrimarySoftLight: Color = Color(0x1A4B5CE6)

    /** 深色主色浸润底（#8B9BFF @ α≈12%，ClassicBottomBar 选中指示器） */
    val PrimarySoftDark: Color = Color(0x1F8B9BFF)

    /** 浅色主色容器 */
    val PrimaryContainerLight: Color = Color(0xFFE9ECFF)

    /** 深色主色容器 */
    val PrimaryContainerDark: Color = Color(0xFF232842)

    // ---------- 强调色（与主色同源收口，保持界面干净克制） ----------

    /** 浅色强调色 */
    val AccentLight: Color = Color(0xFF4B5CE6)

    /** 深色强调色 */
    val AccentDark: Color = Color(0xFF8B9BFF)

    /** 浅色强调浸润底（#4B5CE6 @ α≈10%） */
    val AccentSoftLight: Color = Color(0x1A4B5CE6)

    /** 深色强调浸润底（#8B9BFF @ α≈12%） */
    val AccentSoftDark: Color = Color(0x1F8B9BFF)

    // ---------- 文字（高对比易读档） ----------

    /** 浅色文字主色（白底对比 17.53:1） */
    val TextPrimaryLight: Color = Color(0xFF18191F)

    /** 深色文字主色（#181A20 卡面对比 15.68:1） */
    val TextPrimaryDark: Color = Color(0xFFF2F3F7)

    /** 浅色次级文字（白底对比 7.32:1） */
    val TextSecondaryLight: Color = Color(0xFF525663)

    /** 深色次级文字（#181A20 卡面对比 8.78:1） */
    val TextSecondaryDark: Color = Color(0xFFB4B8C5)

    // ---------- 胶囊 / 分割线 ----------

    /** 浅色胶囊软底 */
    val ChipBgLight: Color = Color(0xFFEBEEF4)

    /** 深色胶囊底 */
    val ChipBgDark: Color = Color(0xFF232730)

    /** 浅色分割线 */
    val DividerLight: Color = Color(0xFFE4E7EE)

    /** 深色分割线 */
    val DividerDark: Color = Color(0xFF2A2E39)
}
