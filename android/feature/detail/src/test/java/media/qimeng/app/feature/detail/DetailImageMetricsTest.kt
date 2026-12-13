package media.qimeng.app.feature.detail

import coil3.decode.DataSource
import media.qimeng.app.core.data.coil.OriginalFileSource
import media.qimeng.app.core.model.MediaKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** 详情原图耗时诊断日志格式化与脱敏测试（P5-6 / P6.5-4b）。 */
class DetailImageMetricsTest {

    @Test
    fun `数据源与原图文件来源标签映射正确`() {
        assertEquals("memory", dataSourceLabel(DataSource.MEMORY_CACHE))
        assertEquals("memory", dataSourceLabel(DataSource.MEMORY))
        assertEquals("disk", dataSourceLabel(DataSource.DISK))
        assertEquals("network", dataSourceLabel(DataSource.NETWORK))

        assertEquals("disk", originalFileSourceLabel(OriginalFileSource.DISK_CACHE))
        assertEquals("network_cached", originalFileSourceLabel(OriginalFileSource.NETWORK_CACHED))
        assertEquals("network_ephemeral", originalFileSourceLabel(OriginalFileSource.NETWORK_EPHEMERAL))
    }

    @Test
    fun `成功与失败日志含渲染模式且不含路径或签名敏感字段`() {
        val ok = formatOriginalLoadedLog(
            mediaType = MediaKind.IMAGE,
            renderMode = "tiled",
            origSource = "network_cached",
            fetchDecodeMs = 42L,
            totalMs = 180L,
            sizeBytes = 204800L,
            width = 6000,
            height = 4000,
        )
        assertTrue(ok.contains("mode=tiled"))
        assertTrue(ok.contains("source=network_cached"))
        assertTrue(ok.contains("dims=6000x4000"))
        assertFalse(ok.contains("http"))
        assertFalse(ok.contains("sig="))
        assertFalse(ok.contains("exp="))

        val err = formatOriginalFailedLog(
            mediaType = MediaKind.ANIMATED_IMAGE,
            failureKind = ImageFailureKind.NETWORK,
            totalMs = 120L,
            sizeBytes = null,
        )
        assertTrue(err.contains("failure=NETWORK"))
        assertTrue(err.contains("sizeBytes=-1"))
    }
}
