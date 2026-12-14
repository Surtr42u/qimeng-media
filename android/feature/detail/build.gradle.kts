// :feature:detail —— 详情页（M4-3）：3a 骨架与排版（Web B站式单列移植+互动+标签+作者+接下来播放），
// 3b 手势/播放器/沉浸、3c 时间轴标签、3d 徽标后续子批落地。
// feature 只许依赖 core（单向依赖，ADR-0014）；本模块依赖面 = core:ui + core:data + core:model（经 core:ui 传递）。
// convention 插件（build-logic，NIA 范式）提供：android library + Kotlin Android + Java/Kotlin 17 +
// compileSdk/minSdk + Compose（含 BOM platform）+ Hilt/KSP（含 hilt 依赖）；lifecycle/hilt-navigation
// 依赖显式声明与 feature/home 依赖块对齐。
plugins {
    alias(libs.plugins.qimeng.android.library)
    alias(libs.plugins.qimeng.android.compose)
    alias(libs.plugins.qimeng.android.hilt)
}

android {
    namespace = "media.qimeng.app.feature.detail"

    testOptions {
        // Media3 DefaultLoadControl / Timeline.Window 在 JVM 单测中触及 android.net.Uri.EMPTY / android.util.Log stub，
        // 放行返回默认值（与 :core:data / :feature:settings / :feature:manage 单测配置一致）。
        unitTests.isReturnDefaultValues = true
    }
}

dependencies {
    implementation(project(":core:ui"))
    implementation(project(":core:data"))
    // 视频流复用 @VideoStreamClient OkHttpClient 与调度器接入（P6.5-4c / ADR-0014 允许 feature -> core）
    implementation(project(":core:network"))
    implementation(libs.okhttp)

    implementation(libs.compose.material3)
    implementation(libs.compose.foundation)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.hilt.navigation.compose)
    // BackHandler（I7 沉浸复刻：播放中按返回先退 chrome 浏览模式，GUIDE_UI L279）：
    // activity-compose 已在版本目录白名单（feature/search 同款先例），非新增依赖
    implementation(libs.androidx.activity.compose)

    // Media3（M4-3 3c，白名单 ADR-0014）：ExoPlayer 内核 + PlayerView（BiliPlayerView 桥接宿主）
    implementation(libs.androidx.media3.exoplayer)
    implementation(libs.androidx.media3.ui)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(libs.okhttp)
    testImplementation(project(":core:testing"))
}
