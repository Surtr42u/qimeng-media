package media.qimeng.app.core.data.diagnostics

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * [ClientLogRedactor] 脱敏规则单测：
 * 覆盖 Authorization / Bearer / Cookie / token= / sig= / 绝对路径 / 疑似设备序列号，
 * 同时验证正常播放器状态、API 路径与堆栈行不被误伤。
 */
class ClientLogRedactorTest {

    @Test
    fun `redacts authorization bearer and cookie headers`() {
        val raw = "HTTP fail Authorization: Bearer demo-bearer-token-999\n" +
            "Cookie: qm_session=demoSessionVal; theme=dark\n" +
            "Set-Cookie: sid=demoSidVal; HttpOnly\n" +
            "Fallback Bearer demo-tok-xyz"
        val clean = ClientLogRedactor.redact(raw)

        assertFalse(clean.contains("demo-bearer-token-999"))
        assertFalse(clean.contains("demoSessionVal"))
        assertFalse(clean.contains("demoSidVal"))
        assertFalse(clean.contains("demo-tok-xyz"))
        assertTrue(clean.contains("Authorization: [REDACTED]"))
        assertTrue(clean.contains("Cookie: [REDACTED]"))
        assertTrue(clean.contains("Bearer [REDACTED]"))
    }

    @Test
    fun `redacts sig token password and secret parameters in urls and json`() {
        val raw = "GET http://nas.local:8420/media/orig/abc?exp=1765700000&sig=demosigvalue99&v=2 " +
            "token=demotok98765 access_token=acc123 password=pass! {\"token\":\"jsonTok\"}"
        val clean = ClientLogRedactor.redact(raw)

        assertFalse(clean.contains("demosigvalue99"))
        assertFalse(clean.contains("demotok98765"))
        assertFalse(clean.contains("acc123"))
        assertFalse(clean.contains("pass!"))
        assertFalse(clean.contains("jsonTok"))
        assertTrue(clean.contains("sig=[REDACTED]"))
        assertTrue(clean.contains("token=[REDACTED]"))
        assertTrue(clean.contains("\"token\":\"[REDACTED]\""))
        assertTrue(clean.contains("exp=1765700000"))
        assertTrue(clean.contains("&v=2"))
    }

    @Test
    fun `redacts local windows android and unix absolute paths`() {
        val raw = "win=C:\\Users\\alice\\Videos\\clip.mp4 " +
            "ext=/storage/emulated/0/DCIM/Camera/a.jpg " +
            "sd=/sdcard/Download/b.png " +
            "app=/data/user/0/media.qimeng.app/files/tmp " +
            "mac=/Users/bob/Desktop/notes.txt " +
            "linux=/home/user/media/1.mp4"
        val clean = ClientLogRedactor.redact(raw)

        assertFalse(clean.contains("alice"))
        assertFalse(clean.contains("bob"))
        assertFalse(clean.contains("/storage/emulated"))
        assertFalse(clean.contains("/sdcard/Download"))
        assertFalse(clean.contains("/data/user/0"))
        assertFalse(clean.contains("/Users/bob"))
        assertFalse(clean.contains("/home/user"))
        assertTrue(clean.contains("[REDACTED_PATH]"))
    }

    @Test
    fun `redacts suspected device serial identifiers`() {
        val raw = "device serial=SN99887766AA android_id=deadbeef00112233 adb -s TESTDEV9999X"
        val clean = ClientLogRedactor.redact(raw)

        assertFalse(clean.contains("SN99887766AA"))
        assertFalse(clean.contains("deadbeef00112233"))
        assertFalse(clean.contains("TESTDEV9999X"))
        assertTrue(clean.contains("[REDACTED]"))
    }

    @Test
    fun `preserves benign player breadcrumbs stack frames and api paths`() {
        val benign = "state=BUFFERING pos=12300ms surface=attached fs=false playing=true\n" +
            "POST http://192.168.1.2:8420/api/v1/client-logs\n" +
            "at media.qimeng.app.feature.detail.VideoStageKt.VideoStage(VideoStage.kt:120)"
        assertEquals(benign, ClientLogRedactor.redact(benign))
    }
}
