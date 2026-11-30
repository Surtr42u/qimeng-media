package media.qimeng.app.core.data.prefetch

import coil3.disk.DiskCache
import coil3.disk.directory
import java.io.File
import media.qimeng.app.core.data.coil.SignedMediaCacheKeys
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * 预取磁盘探测短路纯 JVM 行为锁定：真实 RealDiskCache + 临时目录。
 * 覆盖：命中 / 未命中 / 非签名家族恒 false。
 */
class PrefetchDiskProbeTest {

    /** 与浏览/预取同源的签名直链样本（绝对直链 → 剥 exp/sig/host 稳定键） */
    private val url = "http://192.0.2.8:8420/media/thumb/550e8400-e29b?exp=1&sig=abc&size=md"

    @get:Rule
    val tmp = TemporaryFolder()

    private lateinit var diskCache: DiskCache
    private lateinit var probe: PrefetchDiskProbe

    @Before
    fun setUp() {
        diskCache = buildCache(tmp.newFolder("nas"))
        probe = PrefetchDiskProbe(diskCache)
    }

    @Test
    fun `已缓存URL探测命中`() {
        diskCache.put(SignedMediaCacheKeys.stableKey(url)!!)
        assertTrue(probe.isDiskCached(url))
    }

    @Test
    fun `未缓存URL探测未命中`() {
        assertFalse(probe.isDiskCached(url))
    }

    @Test
    fun `非签名家族URL探测恒false`() {
        // stableKey 回 null（path 不含 /media/）→ 交回调用方走原 execute 路径，探测恒 false
        assertFalse(probe.isDiskCached("https://example.com/posters/x.png"))
    }

    private fun buildCache(dir: File): DiskCache = DiskCache.Builder()
        .directory(dir)
        .maxSizeBytes(10L * 1024 * 1024)
        .build()

    private fun DiskCache.put(key: String) {
        val editor = openEditor(key) ?: error("同键 editor 冲突（测试样本键不应重复）")
        fileSystem.write(editor.metadata) { writeUtf8("{}") }
        fileSystem.write(editor.data) { writeUtf8("payload") }
        editor.commit()
    }
}
