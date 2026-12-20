// clientlogs.go：客户端异常与诊断上报通道（维护页「客户端异常」与 AI 只读排障数据源，OBS-3）。
//
// 存储：kv_settings 表，键 authoring.SettingKeyClientLogs，值为
// gen.ClientLogEntry 数组的 JSON（与 openapi ClientLogEntry 结构一致），
// 存储顺序旧→新；环形缓冲容量 1000 条，超出丢最旧（GET 返回新→旧）。
//
// 安全与稳定性：
//   - 写入与读取均经 applog.RedactString 清理凭据、本机绝对路径与疑似设备序列号；
//   - 支持按非空 eventId 幂等去重（重复上报不重复存储）；
//   - 单 IP/会话令牌桶限速（60 次/分、burst 20，最多追踪 256 个活跃键），超限 429 RATE_LIMITED；
//   - 进程内互斥串行化读改写，避免并发批量上报丢条目（不持有 DB 事务）。
//
// 校验口径（协议写明）：批量条数 1~50、level 三枚举、message 超 2000 字
// 一律 400（不截断——截断会静默破坏排障现场）。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"qimeng-media/server/internal/applog"
	"qimeng-media/server/internal/auth"
	"qimeng-media/server/internal/authoring"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// clientLogsCapacity 环形缓冲容量：保留最新 1000 条（超出丢最旧，OBS-3）。
const (
	clientLogsCapacity     = 1000
	clientLogsDefaultLimit = 200
	clientLogsMaxLimit     = 1000
)

// 客户端上报的校验边界（openapi ClientLogBatch/ClientLogEntry 约束锚点）。
const (
	clientLogsBatchMin, clientLogsBatchMax = 1, 50
	clientLogMessageMaxRunes               = 2000
	clientLogEventIDMaxRunes               = 64
	clientLogCategoryMaxRunes              = 32
	clientLogAppVersionMaxRunes            = 32
	clientLogRevisionMaxRunes              = 48
	clientLogDeviceModelMaxRunes           = 64
	clientLogNetworkTypeMaxRunes           = 24
	clientLogPlayerStateMaxRunes           = 256
)

// 客户端日志上报限速参数（每 IP/会话令牌桶，有界键表防内存放大）。
const (
	clientLogsRatePerMinute  = 60
	clientLogsRateBurst      = 20
	clientLogsLimiterMaxKeys = 256
)

type clientLogBucket struct {
	tokens float64
	last   time.Time
}

type clientLogLimiter struct {
	mu         sync.Mutex
	ratePerSec float64
	burst      float64
	maxKeys    int
	buckets    map[string]*clientLogBucket
}

func newClientLogLimiter(perMinute, burst, maxKeys int) *clientLogLimiter {
	if perMinute <= 0 {
		perMinute = clientLogsRatePerMinute
	}
	if burst <= 0 {
		burst = clientLogsRateBurst
	}
	if maxKeys <= 0 {
		maxKeys = clientLogsLimiterMaxKeys
	}
	return newTokenBucketLimiter(float64(perMinute)/60.0, burst, maxKeys)
}

func newTokenBucketLimiter(ratePerSec float64, burst, maxKeys int) *clientLogLimiter {
	if ratePerSec <= 0 {
		ratePerSec = 1.0 / 60.0
	}
	if burst <= 0 {
		burst = 1
	}
	if maxKeys <= 0 {
		maxKeys = clientLogsLimiterMaxKeys
	}
	return &clientLogLimiter{
		ratePerSec: ratePerSec,
		burst:      float64(burst),
		maxKeys:    maxKeys,
		buckets:    make(map[string]*clientLogBucket),
	}
}

func (l *clientLogLimiter) allow(key string, now time.Time) (time.Duration, bool) {
	if l == nil {
		return 0, true
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	bucket, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxKeys {
			l.evictOldestLocked()
		}
		bucket = &clientLogBucket{tokens: l.burst, last: now}
		l.buckets[key] = bucket
	}
	if elapsed := now.Sub(bucket.last).Seconds(); elapsed > 0 {
		bucket.tokens += elapsed * l.ratePerSec
		if bucket.tokens > l.burst {
			bucket.tokens = l.burst
		}
		bucket.last = now
	}
	if bucket.tokens >= 1 {
		bucket.tokens -= 1
		return 0, true
	}
	wait := time.Duration(((1.0 - bucket.tokens) / l.ratePerSec) * float64(time.Second))
	if wait < time.Second {
		wait = time.Second
	}
	return wait, false
}

func (l *clientLogLimiter) evictOldestLocked() {
	var oldestKey string
	var oldestTime time.Time
	first := true
	for k, b := range l.buckets {
		if first || b.last.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.last
			first = false
		}
	}
	if !first {
		delete(l.buckets, oldestKey)
	}
}

func clientLogRateKey(r *http.Request) string {
	if token, ok := parseBearerToken(r.Header.Get("Authorization")); ok && token != "" {
		hash := auth.TokenHash(token)
		if len(hash) > 16 {
			hash = hash[:16]
		}
		return "tok:" + hash
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" {
		host = "unknown"
	}
	return "ip:" + host
}

// loadClientLogsAsc 读环形缓冲（存储序=旧→新）；无记录 → nil。
// kv 值损坏（手工改库/半截写入）与 config 侧同口径：解析失败按空表处理
// 返回 nil（GET 显示空、POST 从空表追加后覆盖写回自然自愈），不 500。
func (s *Server) loadClientLogsAsc(ctx context.Context) ([]gen.ClientLogEntry, error) {
	v, err := s.q.GetSetting(ctx, authoring.SettingKeyClientLogs)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []gen.ClientLogEntry
	if err := json.Unmarshal([]byte(v), &items); err != nil {
		return nil, nil
	}
	return items, nil
}

// PostApiV1ClientLogs 批量上报客户端异常：限速 → 校验 → 脱敏与 eventId 幂等去重 →
// 追加环形缓冲（容量 1000，超出丢最旧）→ 204。
func (s *Server) PostApiV1ClientLogs(w http.ResponseWriter, r *http.Request) {
	if retryAfter, allowed := s.clientLogsLimit.allow(clientLogRateKey(r), s.now()); !allowed {
		seconds := int(retryAfter.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeErr(w, http.StatusTooManyRequests, codeRateLimited, "客户端日志上报过于频繁，请稍后重试")
		return
	}
	var body gen.ClientLogBatch
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Events) < clientLogsBatchMin || len(body.Events) > clientLogsBatchMax {
		writeErr(w, http.StatusBadRequest, codeInvalidParam,
			fmt.Sprintf("events 条数须在 %d–%d", clientLogsBatchMin, clientLogsBatchMax))
		return
	}
	for _, e := range body.Events {
		if msg, ok := validateClientLogEntry(e); !ok {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, msg)
			return
		}
	}

	s.clientLogsMu.Lock()
	defer s.clientLogsMu.Unlock()

	existing, err := s.loadClientLogsAsc(r.Context())
	if err != nil {
		s.internalErr(w, "读取客户端异常缓冲", err)
		return
	}
	seenIDs := make(map[string]struct{}, len(existing))
	for _, item := range existing {
		if id := normalizedEventID(item.EventId); id != "" {
			seenIDs[id] = struct{}{}
		}
	}
	added := false
	for _, rawEntry := range body.Events {
		clean := sanitizeClientLogEntry(rawEntry)
		if id := normalizedEventID(clean.EventId); id != "" {
			if _, dup := seenIDs[id]; dup {
				continue
			}
			seenIDs[id] = struct{}{}
		}
		existing = append(existing, clean)
		added = true
	}
	if !added {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if overflow := len(existing) - clientLogsCapacity; overflow > 0 {
		existing = existing[overflow:]
	}
	raw, err := json.Marshal(existing)
	if err != nil {
		s.internalErr(w, "序列化客户端异常缓冲", err)
		return
	}
	if err := s.q.UpsertSetting(r.Context(), db.UpsertSettingParams{
		Key:       authoring.SettingKeyClientLogs,
		Value:     string(raw),
		UpdatedAt: store.FormatTimestamp(s.now()),
	}); err != nil {
		s.internalErr(w, "保存客户端异常上报", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validateClientLogEntry(e gen.ClientLogEntry) (string, bool) {
	if !e.Level.Valid() {
		return "level 须为 error/warn/info", false
	}
	if utf8.RuneCountInString(e.Message) > clientLogMessageMaxRunes {
		return fmt.Sprintf("message 超 %d 字（不截断，整批拒绝）", clientLogMessageMaxRunes), false
	}
	checks := []struct {
		name string
		val  *string
		max  int
	}{
		{"eventId", e.EventId, clientLogEventIDMaxRunes},
		{"category", e.Category, clientLogCategoryMaxRunes},
		{"appVersion", e.AppVersion, clientLogAppVersionMaxRunes},
		{"revision", e.Revision, clientLogRevisionMaxRunes},
		{"deviceModel", e.DeviceModel, clientLogDeviceModelMaxRunes},
		{"networkType", e.NetworkType, clientLogNetworkTypeMaxRunes},
		{"playerState", e.PlayerState, clientLogPlayerStateMaxRunes},
	}
	for _, c := range checks {
		if c.val != nil && utf8.RuneCountInString(*c.val) > c.max {
			return fmt.Sprintf("%s 超过 %d 字符上限", c.name, c.max), false
		}
	}
	return "", true
}

func sanitizeClientLogEntry(e gen.ClientLogEntry) gen.ClientLogEntry {
	out := gen.ClientLogEntry{
		Ts:      e.Ts,
		Level:   e.Level,
		Message: applog.RedactString(e.Message),
		OsApi:   e.OsApi,
	}
	out.Stack = redactOptionalPtr(e.Stack)
	out.Page = redactOptionalPtr(e.Page)
	out.EventId = redactOptionalPtr(e.EventId)
	out.Category = redactOptionalPtr(e.Category)
	out.AppVersion = redactOptionalPtr(e.AppVersion)
	out.Revision = redactOptionalPtr(e.Revision)
	out.DeviceModel = redactOptionalPtr(e.DeviceModel)
	out.NetworkType = redactOptionalPtr(e.NetworkType)
	out.PlayerState = redactOptionalPtr(e.PlayerState)
	return out
}

func redactOptionalPtr(v *string) *string {
	if v == nil {
		return nil
	}
	clean := applog.RedactString(*v)
	return &clean
}

func normalizedEventID(v *string) string {
	if v == nil {
		return ""
	}
	return strings.TrimSpace(*v)
}

type clientLogQueryFilter struct {
	level       string
	sinceTs     *int64
	page        string
	deviceModel string
	category    string
	limit       int
}

func parseClientLogQuery(w http.ResponseWriter, params gen.GetApiV1ClientLogsParams) (clientLogQueryFilter, bool) {
	f := clientLogQueryFilter{limit: clientLogsDefaultLimit}
	if params.Level != nil {
		lv := strings.ToLower(strings.TrimSpace(string(*params.Level)))
		switch lv {
		case "error", "warn", "info":
			f.level = lv
		default:
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "level 须为 error/warn/info")
			return clientLogQueryFilter{}, false
		}
	}
	f.sinceTs = params.SinceTs
	if params.Page != nil {
		f.page = strings.ToLower(strings.TrimSpace(*params.Page))
	}
	if params.DeviceModel != nil {
		f.deviceModel = strings.ToLower(strings.TrimSpace(*params.DeviceModel))
	}
	if params.Category != nil {
		f.category = strings.TrimSpace(*params.Category)
	}
	if params.Limit != nil {
		if *params.Limit < 1 || *params.Limit > clientLogsMaxLimit {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, fmt.Sprintf("limit 须在 1–%d 之间", clientLogsMaxLimit))
			return clientLogQueryFilter{}, false
		}
		f.limit = *params.Limit
	}
	return f, true
}

func matchClientLogEntry(e gen.ClientLogEntry, f clientLogQueryFilter) bool {
	if f.level != "" && !strings.EqualFold(string(e.Level), f.level) {
		return false
	}
	if f.sinceTs != nil && e.Ts < *f.sinceTs {
		return false
	}
	if f.page != "" && (e.Page == nil || !strings.Contains(strings.ToLower(*e.Page), f.page)) {
		return false
	}
	if f.deviceModel != "" && (e.DeviceModel == nil || !strings.Contains(strings.ToLower(*e.DeviceModel), f.deviceModel)) {
		return false
	}
	if f.category != "" && (e.Category == nil || !strings.EqualFold(strings.TrimSpace(*e.Category), f.category)) {
		return false
	}
	return true
}

// GetApiV1ClientLogs 异常列表（新→旧）：支持级别/时间/页面/设备型号/分类过滤与 limit 截断，
// 读取前统一脱敏（兼容存量历史行）。Items 恒非 nil（空表输出 [] 而非 null）。
func (s *Server) GetApiV1ClientLogs(w http.ResponseWriter, r *http.Request, params gen.GetApiV1ClientLogsParams) {
	filter, ok := parseClientLogQuery(w, params)
	if !ok {
		return
	}
	stored, err := s.loadClientLogsAsc(r.Context())
	if err != nil {
		s.internalErr(w, "读取客户端异常缓冲", err)
		return
	}
	items := make([]gen.ClientLogEntry, 0, min(filter.limit, len(stored)))
	for i := len(stored) - 1; i >= 0 && len(items) < filter.limit; i-- {
		entry := sanitizeClientLogEntry(stored[i])
		if !matchClientLogEntry(entry, filter) {
			continue
		}
		items = append(items, entry)
	}
	writeJSON(w, http.StatusOK, gen.ClientLogPage{Items: items})
}
