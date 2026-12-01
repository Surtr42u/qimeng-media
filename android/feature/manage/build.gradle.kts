// :feature:manage —— 数据管理（U10-6）：我的页「数据管理」合并入口的二级页
// （DataManageScreen hub → 上传文件入口复用既有 Routes.UPLOAD 页 / LibraryManageScreen 库管理）。
// feature 只许依赖 core（单向依赖，ADR-0014）；本模块依赖面 = core:ui + core:data（Repository 接口），
// UI 零直调 SDK、业务在 ViewModel/core 层（ADR-0008 铁律 7）。
// convention 插件（build-logic，NIA 范式）提供：android library + Kotlin Android + Java/Kotlin 17 +
// compileSdk/minSdk + Compose（含 BOM platform）+ Hilt/KSP（含 hilt 依赖）。
plugins {
    alias(libs.plugins.qimeng.android.library)
    alias(libs.plugins.qimeng.android.compose)
    alias(libs.plugins.qimeng.android.hilt)
}

android {
    namespace = "media.qimeng.app.feature.manage"

    testOptions {
        // ViewEventSyncViewModel 直跑 ViewEventQueue.drain，队列内的 android.util.Log 在 JVM stub 上
        // 默认抛「not mocked」，放行为返回默认值（feature:settings / core:data 同款先例）。
        unitTests.isReturnDefaultValues = true
    }
}

dependencies {
    // feature 只许依赖 core（单向依赖，ADR-0014）；core:ui 已 api 传递 :core:model
    implementation(project(":core:ui"))
    implementation(project(":core:data"))

    // 作者 TXT 导入（ActivityResultContracts）与词表维护（BackHandler）
    implementation(libs.androidx.activity.compose)

    implementation(libs.compose.material3)
    implementation(libs.compose.foundation)
    implementation(libs.compose.ui.tooling.preview)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.lifecycle.viewmodel.compose)
    implementation(libs.androidx.hilt.navigation.compose)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(project(":core:testing"))
}
