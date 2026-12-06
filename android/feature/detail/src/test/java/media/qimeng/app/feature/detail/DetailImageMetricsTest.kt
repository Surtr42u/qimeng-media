package media.qimeng.app.feature.detail

import coil3.decode.DataSource
import media.qimeng.app.core.model.MediaKind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/** 详情原图耗时诊断日志格式化与脱敏测试（P5-6）。 */
class DetailImageMetricsTest {

    @Test
    fun `数据源标签映射正确`() {
        assertEquals("memory", dataSourceLabel(DataSource.MEMORY_CACHE))
        assertEquals("memory", dataSourceLabel(DataSource.MEMORY))
        assertEquals("disk", dataSourceLabel(DataSource.DISK))
        assertEquals("network", dataSourceLabel(DataSource.NETWORK))
    }

    @Test
    fun `成功与失败日志不含路径或签名敏感字段`() {
        val ok = formatOriginalLoadedLog(
            mediaType = MediaKind.IMAGE,
            thumbCacheHit = true,
            thumbSource = "disk",
            thumbMs = 6L,
            origSource = "network",
            fetchDecodeMs = 42L,
            totalMs = 48L,
            sizeBytes = 204800L,
            width = 3000,
            height = 4000,
        )
        assertTrue(ok.contains("thumbHit=true"))
        assertTrue(ok.contains("source=network"))
        assertTrue(ok.contains("dims=3000x4000"))
        assertFalse(ok.contains("http"))
        assertFalse(ok.contains("sig="))
        assertFalse(ok.contains("exp="))

        val err = formatOriginalFailedLog(
            mediaType = MediaKind.ANIMATED_IMAGE,
            thumbCacheHit = false,
            failureKind = ImageFailureKind.NETWORK,
            totalMs = 120L,
            sizeBytes = null,
        )
        assertTrue(err.contains("failure=NETWORK"))
        assertTrue(err.contains("sizeBytes=-1"))
    }
}
