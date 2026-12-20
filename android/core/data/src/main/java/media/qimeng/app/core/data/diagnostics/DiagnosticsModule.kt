package media.qimeng.app.core.data.diagnostics

import dagger.Binds
import dagger.Module
import dagger.hilt.InstallIn
import dagger.hilt.components.SingletonComponent
import javax.inject.Singleton

/**
 * 客户端异常与诊断面包屑的 Hilt 装配：绑定出网发送器、持久化队列、设备与内存上下文。
 */
@Module
@InstallIn(SingletonComponent::class)
abstract class DiagnosticsModule {

    @Binds
    @Singleton
    abstract fun bindClientLogSender(impl: SdkClientLogSender): ClientLogSender

    @Binds
    @Singleton
    abstract fun bindClientLogStore(impl: FileClientLogStore): ClientLogStore

    @Binds
    @Singleton
    abstract fun bindDiagnosticDeviceContext(impl: AndroidDiagnosticDeviceContext): DiagnosticDeviceContext

    @Binds
    @Singleton
    abstract fun bindDiagnosticBundleSender(impl: SdkDiagnosticBundleSender): DiagnosticBundleSender

    @Binds
    @Singleton
    abstract fun bindDiagnosticBundleStore(impl: FileDiagnosticBundleStore): DiagnosticBundleStore

    @Binds
    @Singleton
    abstract fun bindDiagnosticMemoryInfoProvider(
        impl: AndroidDiagnosticMemoryInfoProvider,
    ): DiagnosticMemoryInfoProvider
}
