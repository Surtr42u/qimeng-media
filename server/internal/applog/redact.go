package applog

import (
	"fmt"
	"log/slog"
	"regexp"
	"strings"
)

const (
	// redactedPlaceholder 是凭据/密钥/序列号等敏感值的统一脱敏占位符。
	redactedPlaceholder = "<redacted>"
	// redactedPathPlaceholder 是宿主机个人绝对路径的统一脱敏占位符。
	redactedPathPlaceholder = "<redacted-path>"
)

var (
	// 匹配 JSON 引号键名中的敏感字段（含转义引号字符串值及非字符串标量值，兼容 snake_case 与 camelCase）。
	reJSONSecretKV = regexp.MustCompile(`(?i)("(?:authorization|proxy-authorization|cookie|set-cookie|access_?token|refresh_?token|auth_?token|api_?key|token|sig|signature|password|passwd|secret|x-qimeng-dev-secret|serial(?:number|_?no|_?num)?|device_?serial|android_?id|imei|meid)"\s*:\s*)(?:"(?:[^"\\\r\n]|\\.)*"|'(?:[^'\\\r\n]|\\.)*'|[^\s,}\]\r\n]+)`)
	// 匹配 Authorization / Cookie / Set-Cookie 头部及值（行内截止到换行或引号）。
	reAuthHeader = regexp.MustCompile(`(?i)\b(authorization|cookie|set-cookie)\s*[:=]\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\r\n;,]+)`)
	// 匹配独立的 Bearer <token> 片段（含 JWT / hex / base64url）。
	reBearerToken = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{6,}`)
	// 匹配 query/kv 中的敏感参数（token=/sig=/password=/secret=/api_key= 等）。
	reSecretKV = regexp.MustCompile(`(?i)\b(access_token|refresh_token|api_?key|token|sig|signature|password|passwd|secret)\s*([=:])\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s&;,)"'\]\}]+)`)
	// 匹配 Windows 用户目录绝对路径（如 C:\Users\alice\... 或 C:/Users/alice/...）。
	reWindowsUserPath = regexp.MustCompile(`(?i)[A-Z]:[\\/]Users[\\/][^\s"'<>|;,\)\]]+`)
	// 匹配 macOS / Linux 家目录绝对路径（/Users/<name>... 或 /home/<name>...），保留前导分隔符。
	reUnixUserPath = regexp.MustCompile(`(^|[\s"'=(,:])(/(?:Users|home)/[^\s"'<>|;,\)\]]+)`)
	// 匹配显式标注的设备序列号/硬件标识字段。
	reDeviceSerialKV = regexp.MustCompile(`(?i)\b(serial(?:Number|_?no|_?num)?|ro\.serialno|android_id|imei|meid)\s*([=:])\s*(?:"[^"\r\n]*"|'[^'\r\n]*'|[A-Za-z0-9._-]{6,64})`)
	// 匹配 adb -s <serial> 命令行中的设备序列号。
	reADBSerial = regexp.MustCompile(`(?i)(\badb\s+-s\s+)[A-Za-z0-9._:-]{6,64}`)
)

// sensitiveKeyTokens 是属性键名命中即整体脱敏的子串集合（小写匹配）。
var sensitiveKeyTokens = []string{
	"authorization",
	"bearer",
	"cookie",
	"token",
	"password",
	"passwd",
	"secret",
	"apikey",
	"api_key",
	"serial",
	"imei",
	"meid",
	"signature",
}

// IsSensitiveKey 报告结构化日志属性键名是否属于凭据/密钥/设备序列号等敏感字段。
func IsSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	if lower == "sig" {
		return true
	}
	for _, token := range sensitiveKeyTokens {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// RedactString 清理文本中的 Authorization、Bearer、Cookie、token/sig/password/secret、
// 宿主机个人目录绝对路径（C:\Users\<user>\...、/Users/<user>/...、/home/<user>/...）与疑似设备序列号。
// 供服务端日志落盘与客户端异常上报（OBS-3/OBS-4）共用，保障零敏感信息落盘或外泄。
func RedactString(s string) string {
	if s == "" {
		return s
	}
	out := reJSONSecretKV.ReplaceAllString(s, `$1"`+redactedPlaceholder+`"`)
	out = reAuthHeader.ReplaceAllString(out, "$1: "+redactedPlaceholder)
	out = reBearerToken.ReplaceAllString(out, "Bearer "+redactedPlaceholder)
	out = reSecretKV.ReplaceAllString(out, "$1$2"+redactedPlaceholder)
	out = reWindowsUserPath.ReplaceAllString(out, redactedPathPlaceholder)
	out = reUnixUserPath.ReplaceAllString(out, "$1"+redactedPathPlaceholder)
	out = reDeviceSerialKV.ReplaceAllString(out, "$1$2"+redactedPlaceholder)
	out = reADBSerial.ReplaceAllString(out, "$1"+redactedPlaceholder)
	return out
}

// RedactAttrString 将单个结构化属性转换为脱敏后的字符串表示。
func RedactAttrString(key string, val slog.Value) string {
	if IsSensitiveKey(key) {
		return redactedPlaceholder
	}
	val = val.Resolve()
	switch val.Kind() {
	case slog.KindString:
		return RedactString(val.String())
	case slog.KindAny:
		return RedactString(fmt.Sprint(val.Any()))
	default:
		return RedactString(val.String())
	}
}
