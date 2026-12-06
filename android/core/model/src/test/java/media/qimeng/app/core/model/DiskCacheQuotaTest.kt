package media.qimeng.app.core.model

import org.junit.Assert.assertEquals
import org.junit.Test

/** Coil 缩略图（512MB~10GB，默认 2GB）与原图临时盘缓存（关闭/512MB~4GB，默认 512MB）档位测试。 */
class DiskCacheQuotaTest {

    @Test
    fun `缩略图缓存各档字节值换算`() {
        assertEquals(512L * 1024 * 1024, DiskCacheQuota.MB512.bytes)
        assertEquals(1024L * 1024 * 1024, DiskCacheQuota.GB1.bytes)
        assertEquals(2L * 1024 * 1024 * 1024, DiskCacheQuota.GB2.bytes)
        assertEquals(5L * 1024 * 1024 * 1024, DiskCacheQuota.GB5.bytes)
        assertEquals(8L * 1024 * 1024 * 1024, DiskCacheQuota.GB8.bytes)
        assertEquals(10L * 1024 * 1024 * 1024, DiskCacheQuota.GB10.bytes)
    }

    @Test
    fun `默认档2GB`() {
        assertEquals(DiskCacheQuota.GB2, DiskCacheQuota.DEFAULT)
    }

    @Test
    fun `MB往返映射`() {
        DiskCacheQuota.entries.forEach { quota ->
            assertEquals(quota, DiskCacheQuota.fromMb((quota.bytes / DiskCacheQuota.BYTES_PER_MB).toInt()))
        }
    }

    @Test
    fun `非法持久化值回落默认档`() {
        assertEquals(DiskCacheQuota.DEFAULT, DiskCacheQuota.fromMb(777))
        assertEquals(DiskCacheQuota.DEFAULT, DiskCacheQuota.fromMb(0))
    }

    @Test
    fun `原图缓存档位字节换算与默认512MB`() {
        assertEquals(0L, OriginalDiskCacheQuota.OFF.bytes)
        assertEquals(512L * 1024 * 1024, OriginalDiskCacheQuota.MB512.bytes)
        assertEquals(1024L * 1024 * 1024, OriginalDiskCacheQuota.GB1.bytes)
        assertEquals(2L * 1024 * 1024 * 1024, OriginalDiskCacheQuota.GB2.bytes)
        assertEquals(4L * 1024 * 1024 * 1024, OriginalDiskCacheQuota.GB4.bytes)
        assertEquals(OriginalDiskCacheQuota.MB512, OriginalDiskCacheQuota.DEFAULT)
    }

    @Test
    fun `原图缓存MB往返映射且区分0关闭与未设置`() {
        OriginalDiskCacheQuota.entries.forEach { quota ->
            assertEquals(
                quota,
                OriginalDiskCacheQuota.fromMb((quota.bytes / OriginalDiskCacheQuota.BYTES_PER_MB).toInt()),
            )
        }
        assertEquals(OriginalDiskCacheQuota.OFF, OriginalDiskCacheQuota.fromMb(0))
        assertEquals(OriginalDiskCacheQuota.DEFAULT, OriginalDiskCacheQuota.fromMb(-1))
        assertEquals(OriginalDiskCacheQuota.DEFAULT, OriginalDiskCacheQuota.fromMb(999))
    }
}
