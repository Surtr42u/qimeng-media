package media.qimeng.app.core.data.diagnostics

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/**
 * [FileClientLogStore] 持久化与有界环形队列测试：
 * 原子落盘、模拟进程重启恢复、500 条上限、512 KiB 字节上限、损坏 JSON 自愈及精确删除。
 */
class FileClientLogStoreTest {

    @get:Rule
    val tmp = TemporaryFolder()

    private fun entry(index: Int, stack: String? = null) = PendingClientLog(
        ts = 1_765_700_000_000L + index,
        level = if (index % 2 == 0) ClientLogLevel.ERROR else ClientLogLevel.WARN,
        message = "msg-$index",
        stack = stack,
        page = "detail",
        eventId = "evt-$index",
        category = "player",
        appVersion = "1.4.0",
        revision = "a3c7c1ac",
        deviceModel = "Pixel 9",
        osApi = 35,
        networkType = "wifi",
        playerState = "state=READY pos=${index}ms",
    )

    @Test
    fun `append writes atomically and recovers all fields across simulated restart`() {
        val dir = tmp.newFolder("persist-restart")
        val store1 = FileClientLogStore(dir)
        val e1 = entry(1, stack = "line1\nline2")
        val e2 = entry(2)
        store1.append(e1)
        store1.append(e2)

        assertTrue(File(dir, "client_logs.json").exists())
        assertFalse(File(dir, "client_logs.json.tmp").exists())

        val store2 = FileClientLogStore(dir)
        assertEquals(listOf(e1, e2), store2.snapshot())
    }

    @Test
    fun `exceeding 500 entries drops oldest and keeps latest 500 across restart`() {
        val dir = tmp.newFolder("cap-entries")
        val store = FileClientLogStore(dir)
        assertEquals(500, FileClientLogStore.MAX_ENTRIES)
        repeat(520) { i -> store.append(entry(i)) }

        val snapshot = store.snapshot()
        assertEquals(500, snapshot.size)
        assertEquals("msg-20", snapshot.first().message)
        assertEquals("msg-519", snapshot.last().message)

        val reloaded = FileClientLogStore(dir).snapshot()
        assertEquals(500, reloaded.size)
        assertEquals("msg-20", reloaded.first().message)
        assertEquals("msg-519", reloaded.last().message)
    }

    @Test
    fun `exceeding file byte cap drops oldest while keeping file within limit`() {
        val dir = tmp.newFolder("cap-bytes")
        assertEquals(512L * 1024L, FileClientLogStore.MAX_FILE_BYTES)

        val smallCap = 1024L
        val store = FileClientLogStore(dir, maxEntries = 500, maxFileBytes = smallCap)
        repeat(10) { i ->
            store.append(entry(i, stack = "x".repeat(180)))
        }

        val file = File(dir, "client_logs.json")
        assertTrue(file.exists())
        assertTrue("file=${file.length()} exceeded $smallCap", file.length() <= smallCap)
        val remaining = store.snapshot()
        assertTrue(remaining.isNotEmpty())
        assertEquals("msg-9", remaining.last().message)
    }

    @Test
    fun `corrupt json self heals to empty and continues accepting new entries`() {
        val dir = tmp.newFolder("corrupt-heal")
        val target = File(dir, "client_logs.json")

        val corruptPayloads = listOf(
            "{not valid json",
            "[{\"ts\": 123, \"level\": \"error\"",
            "{\"object\": \"instead-of-array\"}",
            "null",
            "[] trailing_garbage",
        )

        for (payload in corruptPayloads) {
            target.writeText(payload)
            val store = FileClientLogStore(dir)
            assertEquals(emptyList<PendingClientLog>(), store.snapshot())
            assertEquals(0, store.size())

            val fresh = entry(99)
            store.append(fresh)
            assertEquals(listOf(fresh), FileClientLogStore(dir).snapshot())
        }
    }

    @Test
    fun `removeProcessed deletes sent entries and preserves concurrently added entries`() {
        val dir = tmp.newFolder("remove-processed")
        val store = FileClientLogStore(dir)
        val e1 = entry(1)
        val e2 = entry(2)
        val e3 = entry(3)
        store.append(e1)
        store.append(e2)
        store.append(e3)

        store.removeProcessed(listOf(e1, e2))
        assertEquals(listOf(e3), FileClientLogStore(dir).snapshot())
    }
}
