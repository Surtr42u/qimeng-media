package media.qimeng.app.core.data.coil

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * 缩略图磁盘缓存目录迁移与清理纯 JVM 口径锁定（D-04）：
 * 1. [migrateLegacyImageCacheDir] 存量混合目录迁入 `image_cache_nas` 幂等性；
 * 2. [cleanupDeprecatedLocalImageCacheDir] 安全静默清理废弃 `image_cache_local`，不触碰 `image_cache_nas`。
 */
class SplitDiskCacheTest {

    @get:Rule
    val tmp = TemporaryFolder()

    // ---- 存量迁移：幂等 ----

    @Test
    fun `存量混合目录整体迁移为NAS池目录`() {
        val root = tmp.newFolder("cache")
        val legacy = File(root, LEGACY_DISK_CACHE_DIR).apply { mkdirs() }
        val sentinel = File(legacy, "abcdef.1").apply { writeText("x") }
        val expected = sentinel.readText()

        assertTrue(migrateLegacyImageCacheDir(root))

        assertFalse(File(root, LEGACY_DISK_CACHE_DIR).exists())
        assertTrue(File(root, NAS_DISK_CACHE_DIR).isDirectory)
        assertEquals(expected, File(root, "$NAS_DISK_CACHE_DIR/abcdef.1").readText())
    }

    @Test
    fun `迁移幂等二次调用不再动`() {
        val root = tmp.newFolder("cache")
        File(root, LEGACY_DISK_CACHE_DIR).apply { mkdirs() }
        assertTrue(migrateLegacyImageCacheDir(root))
        assertFalse(migrateLegacyImageCacheDir(root))
        assertTrue(File(root, NAS_DISK_CACHE_DIR).isDirectory)
        assertFalse(File(root, LEGACY_DISK_CACHE_DIR).exists())
    }

    @Test
    fun `无存量目录时迁移为空操作`() {
        val root = tmp.newFolder("cache")
        assertFalse(migrateLegacyImageCacheDir(root))
        assertFalse(File(root, LEGACY_DISK_CACHE_DIR).exists())
        assertFalse(File(root, NAS_DISK_CACHE_DIR).exists())
        assertFalse(File(root, DEPRECATED_LOCAL_DISK_CACHE_DIR).exists())
    }

    @Test
    fun `两目录并存时保持现状不合并`() {
        val root = tmp.newFolder("cache")
        val legacy = File(root, LEGACY_DISK_CACHE_DIR).apply { mkdirs() }
        File(root, NAS_DISK_CACHE_DIR).apply { mkdirs() }

        assertFalse(migrateLegacyImageCacheDir(root))
        assertTrue(legacy.isDirectory)
        assertTrue(File(root, NAS_DISK_CACHE_DIR).isDirectory)
    }

    // ---- 退役本地缓存目录静默清理（D-04） ----

    @Test
    fun `清理废弃本地缓存目录且不影响主缓存目录`() {
        val root = tmp.newFolder("cache")
        val nasDir = File(root, NAS_DISK_CACHE_DIR).apply { mkdirs() }
        File(nasDir, "keep.1").writeText("keep")
        val deprecatedDir = File(root, DEPRECATED_LOCAL_DISK_CACHE_DIR).apply { mkdirs() }
        File(deprecatedDir, "stale.1").writeText("old")

        assertTrue(cleanupDeprecatedLocalImageCacheDir(root))
        assertFalse(deprecatedDir.exists())
        assertTrue(File(nasDir, "keep.1").isFile)
        assertEquals("keep", File(nasDir, "keep.1").readText())
    }

    @Test
    fun `无废弃本地缓存目录时清理幂等返回false`() {
        val root = tmp.newFolder("cache")
        assertFalse(cleanupDeprecatedLocalImageCacheDir(root))
    }

    @Test
    fun `原图临时缓存目录独立统计与清空且不波及缩略图池`() {
        val root = tmp.newFolder("cache")
        val nasDir = File(root, NAS_DISK_CACHE_DIR).apply { mkdirs() }
        File(nasDir, "thumb.1").writeText("thumb-bytes")
        val origDir = File(root, ORIGINAL_DISK_CACHE_DIR).apply { mkdirs() }
        File(origDir, "origA.0").writeText("meta")
        File(origDir, "origA.1").writeText("123456")
        File(origDir, "origB.1").writeText("1234")

        val (bytes, count) = resolveDiskCacheUsage(origDir)
        assertEquals(14L, bytes)
        assertEquals(2, count)

        assertTrue(clearDiskCacheDirectory(origDir))
        assertFalse(origDir.exists())
        assertEquals(0L to 0, resolveDiskCacheUsage(origDir))
        assertTrue(File(nasDir, "thumb.1").isFile)
        assertEquals("thumb-bytes", File(nasDir, "thumb.1").readText())
    }

    @Test
    fun `清理残留原图即用即删目录不波及双池缓存`() {
        val root = tmp.newFolder("cache")
        val nasDir = File(root, NAS_DISK_CACHE_DIR).apply { mkdirs() }
        File(nasDir, "thumb.1").writeText("thumb")
        val origDir = File(root, ORIGINAL_DISK_CACHE_DIR).apply { mkdirs() }
        File(origDir, "orig.1").writeText("orig")
        val ephemeral = File(root, ORIGINAL_EPHEMERAL_CACHE_DIR).apply { mkdirs() }
        File(ephemeral, "orig_stale.tmp").writeText("stale")

        assertTrue(cleanupOriginalEphemeralDir(root))
        assertFalse(ephemeral.exists())
        assertFalse(cleanupOriginalEphemeralDir(root))
        assertTrue(File(nasDir, "thumb.1").isFile)
        assertTrue(File(origDir, "orig.1").isFile)
    }
}
