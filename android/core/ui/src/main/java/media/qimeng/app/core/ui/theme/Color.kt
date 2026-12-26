package media.qimeng.app.core.ui.theme

import androidx.compose.ui.graphics.Color

/**
 * 主题色板（「Obsidian Clean · 净澈底幕 + 中性墨灰主色」）。
 *
 * - 表面层级沿用 Obsidian Clean：日间清爽冷灰白（`#F7F8FA` / `#FFFFFF`），夜间净澈暗炭
 *   （`#111216` / `#181A20`）与 `DarkGlass` 悬浮坞无缝融合；
 * - 主色回归 Android 原生护眼的中性深墨/柔珍珠灰（`#2B2E38` / `#DCE0EC`），彻底避免
 *   高饱和蓝紫在 100+ 处图标、数字、筛选胶囊与文本按钮上造成视觉疲劳；
 * - 柔和天蓝（[ActivityBlue] `#53A4E8`）、暖黄（[ActivityVideo]）与柔绿（[ActivityAnimated]）
 *   仅保留给图表与占比条等数据可视化场景。
 */
object QimengBrandColors {
    /** 数据图表与浏览回顾专用柔和三色（双端同源），不污染全局文字与图标。 */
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

    // ---------- 主色（护眼沉稳中性墨灰 / 柔珍珠灰） ----------

    /** 浅色主色（白底对比 13.6:1，无刺眼蓝紫偏色） */
    val PrimaryLight: Color = Color(0xFF2B2E38)

    /** 深色主色（#111216 底对比 14.2:1，无刺眼霓虹眩光） */
    val PrimaryDark: Color = Color(0xFFDCE0EC)

    /** 浅色主色浸润底（#2B2E38 @ α≈8%，ClassicBottomBar 选中指示器） */
    val PrimarySoftLight: Color = Color(0x142B2E38)

    /** 深色主色浸润底（#DCE0EC @ α≈12%，ClassicBottomBar 选中指示器） */
    val PrimarySoftDark: Color = Color(0x1FDCE0EC)

    /** 浅色主色容器 */
    val PrimaryContainerLight: Color = Color(0xFFE9ECF2)

    /** 深色主色容器 */
    val PrimaryContainerDark: Color = Color(0xFF262A35)

    // ---------- 强调色（克制中性灰阶，图标/选中态零刺眼感） ----------

    /** 浅色强调色 */
    val AccentLight: Color = Color(0xFF5A6070)

    /** 深色强调色 */
    val AccentDark: Color = Color(0xFF9EA4B5)

    /** 浅色强调浸润底 */
    val AccentSoftLight: Color = Color(0x1A5A6070)

    /** 深色强调浸润底 */
    val AccentSoftDark: Color = Color(0x1F9EA4B5)

    // ---------- 文字（柔和墨灰，避免纯黑/纯白眩光） ----------

    /** 浅色文字主色（白底对比 15.2:1） */
    val TextPrimaryLight: Color = Color(0xFF22252D)

    /** 深色文字主色（#181A20 卡面对比 14.3:1） */
    val TextPrimaryDark: Color = Color(0xFFE8EBF2)

    /** 浅色次级文字（白底对比 6.1:1） */
    val TextSecondaryLight: Color = Color(0xFF5E6372)

    /** 深色次级文字（#181A20 卡面对比 7.4:1） */
    val TextSecondaryDark: Color = Color(0xFFA6ACBC)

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
