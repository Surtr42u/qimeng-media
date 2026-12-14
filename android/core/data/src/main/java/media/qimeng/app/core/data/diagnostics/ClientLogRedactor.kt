package media.qimeng.app.core.data.diagnostics

/**
 * 客户端诊断日志脱敏器（纯 Kotlin，无 Android 运行时依赖，JVM 单测可直接覆盖）。
 *
 * 在日志写入磁盘队列及网络上报前统一擦除高敏凭证、签名参数、本机/外置存储绝对路径及
 * 疑似设备序列号，确保 `Authorization`、`Bearer `、`Cookie`、`token=`、`sig=` 等
 * 敏感信息零落盘、零出网（`SECURITY.md` 红线 7 / 仓库卫生口径）。
 */
object ClientLogRedactor {

    /** 最大扫描长度防御，防止畸形巨字符串拖慢主/崩溃路径正则匹配 */
    private const val MAX_SCAN_CHARS = 32_768

    private val BEARER_REGEX = Regex(
        pattern = """\bBearer\s+[A-Za-z0-9\-._~+/]+=*""",
        option = RegexOption.IGNORE_CASE,
    )

    private val HEADER_COLON_REGEX = Regex(
        pattern = """\b(proxy-authorization|authorization|set-cookie|cookie|x-qimeng-dev-secret)\s*:\s*[^\r\n]+""",
        option = RegexOption.IGNORE_CASE,
    )

    private val HEADER_EQUALS_REGEX = Regex(
        pattern = """\b(proxy-authorization|authorization|set-cookie|cookie|x-qimeng-dev-secret)\s*=\s*[^\s"',}\]\r\n]+""",
        option = RegexOption.IGNORE_CASE,
    )

    private val JSON_SECRET_REGEX = Regex(
        pattern = """"(authorization|cookie|set-cookie|token|access_token|refresh_token|auth_token|sig|signature|secret|password|passwd|x-qimeng-dev-secret|serial|serialno|device_serial|android_id|androidid)"\s*:\s*"[^"]*"""",
        option = RegexOption.IGNORE_CASE,
    )

    private val QUERY_KV_REGEX = Regex(
        pattern = """([?&;,\s\[(]|^)(token|access_token|refresh_token|auth_token|sig|signature|secret|password|passwd|x-qimeng-dev-secret)\s*=\s*[^\s&"'`),;\]\}\r\n]+""",
        option = RegexOption.IGNORE_CASE,
    )

    private val SERIAL_KV_REGEX = Regex(
        pattern = """\b(ro\.[\w.]*serial[\w.]*|device[_-]?serial|serial(?:[_-]?no|number)?|android[_-]?id|imei|imsi|iccid)\s*[:=]\s*[^\s,;)"'\]\}\r\n]+""",
        option = RegexOption.IGNORE_CASE,
    )

    private val ADB_SERIAL_REGEX = Regex(
        pattern = """\badb\s+-s\s+[^\s"'`;]+""",
        option = RegexOption.IGNORE_CASE,
    )

    private val WINDOWS_PATH_REGEX = Regex(
        pattern = """(?<![A-Za-z0-9_])[a-zA-Z]:[\\/]+[^\s"'<>|\r\n,;)\]]+""",
    )

    private val UNIX_ANDROID_PATH_REGEX = Regex(
        pattern = """(?<![A-Za-z0-9._-])/(?:storage|sdcard|mnt|volume\d*|Users|home)(?:/[^\s"'<>),;\]\}\r\n]*)?""",
    )

    private val ANDROID_APP_DATA_PATH_REGEX = Regex(
        pattern = """(?<![A-Za-z0-9._-])/data/(?:user|data|local|media)/[^\s"'<>),;\]\}\r\n]+""",
    )

    /** 对任意日志文本（消息、堆栈、页面、播放器状态）执行全量幂等脱敏。 */
    fun redact(input: String): String {
        if (input.isEmpty()) return input
        var out = if (input.length > MAX_SCAN_CHARS) input.take(MAX_SCAN_CHARS) else input
        out = JSON_SECRET_REGEX.replace(out) { "\"${it.groupValues[1]}\":\"[REDACTED]\"" }
        out = HEADER_COLON_REGEX.replace(out) { "${it.groupValues[1]}: [REDACTED]" }
        out = HEADER_EQUALS_REGEX.replace(out) { "${it.groupValues[1]}=[REDACTED]" }
        out = BEARER_REGEX.replace(out, "Bearer [REDACTED]")
        out = QUERY_KV_REGEX.replace(out) { "${it.groupValues[1]}${it.groupValues[2]}=[REDACTED]" }
        out = SERIAL_KV_REGEX.replace(out) { "${it.groupValues[1]}=[REDACTED]" }
        out = ADB_SERIAL_REGEX.replace(out, "adb -s [REDACTED]")
        out = WINDOWS_PATH_REGEX.replace(out, "[REDACTED_PATH]")
        out = UNIX_ANDROID_PATH_REGEX.replace(out, "[REDACTED_PATH]")
        out = ANDROID_APP_DATA_PATH_REGEX.replace(out, "[REDACTED_PATH]")
        return out
    }
}
