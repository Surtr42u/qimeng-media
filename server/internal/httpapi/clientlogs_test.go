package httpapi

// clientlogs.go（POST/GET /api/v1/client-logs）测试：
// 批量存入 + GET 新→旧序、环形覆盖（250 条后剩最新 200）、
// 批量/单条校验 400、无 token 401。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/authoring"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// batchJSON 把条目序列化成请求体。
func batchJSON(t *testing.T, entries ...gen.ClientLogEntry) string {
	t.Helper()
	raw, err := json.Marshal(gen.ClientLogBatch{Events: entries})
	if err != nil {
		t.Fatalf("序列化批量请求失败: %v", err)
	}
	return string(raw)
}

// postLogs 带 token 上报一批，返回响应（调用方 close）。
func (e *testEnv) postLogs(t *testing.T, body string) *http.Response {
	t.Helper()
	return e.do(t, http.MethodPost, "/api/v1/client-logs", body)
}

// getLogs 带 token 读异常列表。
func getLogs(t *testing.T, env *testEnv) []gen.ClientLogEntry {
	t.Helper()
	resp := env.do(t, http.MethodGet, "/api/v1/client-logs", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /client-logs 期望 200，得到 %d", resp.StatusCode)
	}
	var page gen.ClientLogPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatalf("解析异常列表失败: %v", err)
	}
	return page.Items
}

// TestClientLogsGetEmpty：空库 GET 响应体必须含 "items":[] 而非 null——
// 生成类型 nil 切片会被序列化成 JSON null，前端 `const { data = [] }` 的
// 默认值只救 undefined 不救 null，会直接 TypeError 崩页（P1 修复锁行为）。
func TestClientLogsGetEmpty(t *testing.T) {
	env := newTestEnv(t)
	resp := env.do(t, http.MethodGet, "/api/v1/client-logs", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("空库 GET 期望 200，得到 %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读响应体失败: %v", err)
	}
	if !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf(`空库 GET 响应体应含 "items":[]，得到 %s`, raw)
	}
}

// TestClientLogsCorruptKvSelfHeals：kv 值损坏（坏 JSON）→ GET 按空表返回
// （不 500），POST 后从空表追加覆盖写回自愈（与 config 侧回落口径一致）。
func TestClientLogsCorruptKvSelfHeals(t *testing.T) {
	env := newTestEnv(t)
	if err := env.q.UpsertSetting(context.Background(), db.UpsertSettingParams{
		Key:       authoring.SettingKeyClientLogs,
		Value:     `{"broken":`,
		UpdatedAt: store.FormatTimestamp(time.Now()),
	}); err != nil {
		t.Fatalf("写入损坏 kv 失败: %v", err)
	}
	resp := env.do(t, http.MethodGet, "/api/v1/client-logs", "")
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf("损坏 kv GET 期望 200+空表，得到 %d %s", resp.StatusCode, raw)
	}
	resp = env.postLogs(t, batchJSON(t,
		gen.ClientLogEntry{Ts: 1, Level: gen.ClientLogEntryLevelInfo, Message: "自愈"}))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("损坏后 POST 期望 204，得到 %d", resp.StatusCode)
	}
	items := getLogs(t, env)
	if len(items) != 1 || items[0].Message != "自愈" {
		t.Fatalf("自愈后 GET = %+v, want 单条「自愈」", items)
	}
}

// TestClientLogsPostAndGet：两批上报后 GET 按新→旧返回，字段完整回读。
func TestClientLogsPostAndGet(t *testing.T) {
	env := newTestEnv(t)
	stack := "TypeError: x is not a function\n    at foo (bar.ts:1:1)"
	page := "/app/asset/123"
	resp := env.postLogs(t, batchJSON(t,
		gen.ClientLogEntry{Ts: 1000, Level: gen.ClientLogEntryLevelWarn, Message: "第一批-警告"},
		gen.ClientLogEntry{Ts: 2000, Level: gen.ClientLogEntryLevelError, Message: "第一批-崩溃", Stack: &stack, Page: &page},
	))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /client-logs 期望 204，得到 %d", resp.StatusCode)
	}
	resp = env.postLogs(t, batchJSON(t, gen.ClientLogEntry{Ts: 3000, Level: gen.ClientLogEntryLevelInfo, Message: "第二批-信息"}))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("第二次 POST 期望 204，得到 %d", resp.StatusCode)
	}

	items := getLogs(t, env)
	if len(items) != 3 {
		t.Fatalf("GET 条数 = %d, want 3", len(items))
	}
	// 新→旧：最后上报的信息条排第一
	if items[0].Message != "第二批-信息" || items[0].Level != gen.ClientLogEntryLevelInfo {
		t.Errorf("items[0] = %+v, want 第二批-信息/info", items[0])
	}
	// 字段完整回读（含可选 stack/page）
	crash := items[1]
	if crash.Message != "第一批-崩溃" || crash.Ts != 2000 ||
		crash.Stack == nil || *crash.Stack != stack ||
		crash.Page == nil || *crash.Page != page {
		t.Errorf("可选字段回读不一致: %+v", crash)
	}
	if items[2].Message != "第一批-警告" || items[2].Level != gen.ClientLogEntryLevelWarn {
		t.Errorf("items[2] = %+v, want 第一批-警告/warn", items[2])
	}
}

// TestClientLogsRingBuffer：累计 250 条（5 批 × 50）→ 只剩最新 200 条，
// items[0]=第 250 条、items[199]=第 51 条（最旧被丢弃的是 1~50）。
func TestClientLogsRingBuffer(t *testing.T) {
	env := newTestEnv(t)
	for start := 1; start <= 250; start += 50 {
		batch := make([]gen.ClientLogEntry, 0, 50)
		for i := start; i < start+50; i++ {
			batch = append(batch, gen.ClientLogEntry{
				Ts: int64(i), Level: gen.ClientLogEntryLevelError, Message: fmt.Sprintf("m%d", i),
			})
		}
		resp := env.postLogs(t, batchJSON(t, batch...))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("第 %d 批 POST 期望 204，得到 %d", start, resp.StatusCode)
		}
	}
	items := getLogs(t, env)
	if len(items) != 200 {
		t.Fatalf("环形缓冲条数 = %d, want 200", len(items))
	}
	if items[0].Message != "m250" {
		t.Errorf("items[0] = %s, want m250（最新）", items[0].Message)
	}
	if items[199].Message != "m51" {
		t.Errorf("items[199] = %s, want m51（最旧保留边界）", items[199].Message)
	}
}

// TestClientLogsValidation：空批量/超 50 条/非法 level/message 超 2000 字 → 400；
// message 恰 2000 字放行（边界）。
func TestClientLogsValidation(t *testing.T) {
	env := newTestEnv(t)
	base := func(level gen.ClientLogEntryLevel, msg string) string {
		return batchJSON(t, gen.ClientLogEntry{Ts: 1, Level: level, Message: msg})
	}

	// 空批量（条数 0）
	resp := env.postLogs(t, `{"events":[]}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("空批量期望 400，得到 %d", resp.StatusCode)
	}
	// 51 条
	over := make([]gen.ClientLogEntry, 0, 51)
	for i := 0; i < 51; i++ {
		over = append(over, gen.ClientLogEntry{Ts: int64(i), Level: gen.ClientLogEntryLevelInfo, Message: "x"})
	}
	resp = env.postLogs(t, batchJSON(t, over...))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("51 条批量期望 400，得到 %d", resp.StatusCode)
	}
	// 非法 level
	resp = env.postLogs(t, base("debug", "x"))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("非法 level 期望 400，得到 %d", resp.StatusCode)
	}
	// message 2001 字（rune 计数）→ 400；2000 字 → 204（不截断、边界放行）
	resp = env.postLogs(t, base(gen.ClientLogEntryLevelError, strings.Repeat("字", 2001)))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("message 2001 字期望 400，得到 %d", resp.StatusCode)
	}
	resp = env.postLogs(t, base(gen.ClientLogEntryLevelError, strings.Repeat("字", 2000)))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Errorf("message 2000 字（边界）期望 204，得到 %d", resp.StatusCode)
	}
}

// TestClientLogsUnauthorized：无 token POST/GET 均 401。
func TestClientLogsUnauthorized(t *testing.T) {
	env := newTestEnv(t)
	resp, err := http.Post(env.ts.URL+"/api/v1/client-logs", "application/json",
		strings.NewReader(`{"events":[{"ts":1,"level":"error","message":"x"}]}`))
	if err != nil {
		t.Fatalf("POST 请求失败: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无 token POST 期望 401，得到 %d", resp.StatusCode)
	}
	resp2, err := http.Get(env.ts.URL + "/api/v1/client-logs")
	if err != nil {
		t.Fatalf("GET 请求失败: %v", err)
	}
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("无 token GET 期望 401，得到 %d", resp2.StatusCode)
	}
}

func strPtr(v string) *string { return &v }
func int32Ptr(v int32) *int32 { return &v }

// TestClientLogsExtendedFieldsDedupAndRedaction 验证 OBS-3 扩展字段、eventId 幂等去重、
// 敏感信息脱敏与多维查询参数过滤。
func TestClientLogsExtendedFieldsDedupAndRedaction(t *testing.T) {
	env := newTestEnv(t)
	fakeBearer := "demo" + strings.Repeat("a", 10)
	fakeSig := strings.Repeat("9", 10)
	fakeSerial := "SN" + strings.Repeat("6", 8)
	fakeStateTok := "demo" + strings.Repeat("b", 8)
	e1 := gen.ClientLogEntry{
		Ts:          1000,
		Level:       gen.ClientLogEntryLevelError,
		Message:     `播放器失败 Authorization: Bearer ` + fakeBearer + ` path=C:\Users\alice\v.mp4 sig=` + fakeSig + ` serialNumber=` + fakeSerial,
		Page:        strPtr("/detail/video"),
		EventId:     strPtr("evt-001"),
		Category:    strPtr("player"),
		AppVersion:  strPtr("0.2.4"),
		Revision:    strPtr("a3c7c1ac"),
		DeviceModel: strPtr("NX721J"),
		OsApi:       int32Ptr(35),
		NetworkType: strPtr("wifi"),
		PlayerState: strPtr("STATE_BUFFERING tok" + "en=" + fakeStateTok),
	}
	e2 := gen.ClientLogEntry{
		Ts:          2000,
		Level:       gen.ClientLogEntryLevelWarn,
		Message:     "弱网重连",
		Page:        strPtr("/home"),
		EventId:     strPtr("evt-002"),
		Category:    strPtr("network"),
		DeviceModel: strPtr("Pixel 9"),
	}

	// 同批含重复 eventId + 二次重传同一 eventId，均须幂等只保留 1 条。
	resp := env.postLogs(t, batchJSON(t, e1, e1, e2))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("首次上报期望 204，得到 %d", resp.StatusCode)
	}
	resp = env.postLogs(t, batchJSON(t, e1))
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("重复上报期望 204，得到 %d", resp.StatusCode)
	}

	items := getLogs(t, env)
	if len(items) != 2 {
		t.Fatalf("去重后条数 = %d，期望 2", len(items))
	}
	// 新→旧：items[1] 为 e1。
	got := items[1]
	for _, secret := range []string{fakeBearer, "alice", fakeSig, fakeSerial, fakeStateTok} {
		if strings.Contains(got.Message, secret) || (got.PlayerState != nil && strings.Contains(*got.PlayerState, secret)) {
			t.Errorf("脱敏失败，仍含 %q: msg=%q state=%v", secret, got.Message, got.PlayerState)
		}
	}
	if got.EventId == nil || *got.EventId != "evt-001" ||
		got.Category == nil || *got.Category != "player" ||
		got.DeviceModel == nil || *got.DeviceModel != "NX721J" ||
		got.OsApi == nil || *got.OsApi != 35 {
		t.Errorf("扩展字段回读异常: %+v", got)
	}

	// 组合查询过滤：level + sinceTs + page + deviceModel + category + limit。
	qResp := env.do(t, http.MethodGet, "/api/v1/client-logs?level=error&sinceTs=500&page=video&deviceModel=nx721j&category=player&limit=10", "")
	defer func() { _ = qResp.Body.Close() }()
	if qResp.StatusCode != http.StatusOK {
		t.Fatalf("过滤查询期望 200，得到 %d", qResp.StatusCode)
	}
	var filtered gen.ClientLogPage
	if err := json.NewDecoder(qResp.Body).Decode(&filtered); err != nil {
		t.Fatalf("解码过滤结果失败: %v", err)
	}
	if len(filtered.Items) != 1 || filtered.Items[0].Ts != 1000 {
		t.Fatalf("过滤结果异常: %+v", filtered.Items)
	}
}

// TestClientLogsCapacity1000AndRateLimit 验证 1000 条环形容量与限速 429 RATE_LIMITED。
func TestClientLogsCapacity1000AndRateLimit(t *testing.T) {
	env := newTestEnv(t)
	// 写 21 批 × 50 = 1050 条（每批前推进 2s 确保不撞限速）。
	for batchIdx := 0; batchIdx < 21; batchIdx++ {
		env.clock.advance(2 * time.Second)
		batch := make([]gen.ClientLogEntry, 0, 50)
		for j := 1; j <= 50; j++ {
			num := batchIdx*50 + j
			batch = append(batch, gen.ClientLogEntry{
				Ts: int64(num), Level: gen.ClientLogEntryLevelInfo, Message: fmt.Sprintf("k%d", num),
			})
		}
		resp := env.postLogs(t, batchJSON(t, batch...))
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("第 %d 批上报期望 204，得到 %d", batchIdx, resp.StatusCode)
		}
	}
	resp := env.do(t, http.MethodGet, "/api/v1/client-logs?limit=1000", "")
	defer func() { _ = resp.Body.Close() }()
	var page gen.ClientLogPage
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatalf("解码失败: %v", err)
	}
	if len(page.Items) != 1000 {
		t.Fatalf("1000 条环形容量异常: len=%d", len(page.Items))
	}
	if page.Items[0].Message != "k1050" || page.Items[999].Message != "k51" {
		t.Fatalf("1000 条环形边界异常: first=%v last=%v", page.Items[0].Message, page.Items[999].Message)
	}

	// 同刻突发 20 次放行，第 21 次 429 RATE_LIMITED，推进时钟后恢复。
	env.clock.advance(2 * time.Minute)
	payload := batchJSON(t, gen.ClientLogEntry{Ts: 9999, Level: gen.ClientLogEntryLevelWarn, Message: "burst"})
	for i := 0; i < clientLogsRateBurst; i++ {
		r := env.postLogs(t, payload)
		_ = r.Body.Close()
		if r.StatusCode != http.StatusNoContent {
			t.Fatalf("突发第 %d 次期望 204，得到 %d", i+1, r.StatusCode)
		}
	}
	limited := env.postLogs(t, payload)
	body, _ := io.ReadAll(limited.Body)
	_ = limited.Body.Close()
	if limited.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body), codeRateLimited) || limited.Header.Get("Retry-After") == "" {
		t.Fatalf("超限期望 429 RATE_LIMITED + Retry-After，得到 %d %s retry=%q", limited.StatusCode, body, limited.Header.Get("Retry-After"))
	}
	env.clock.advance(2 * time.Second)
	recovered := env.postLogs(t, payload)
	_ = recovered.Body.Close()
	if recovered.StatusCode != http.StatusNoContent {
		t.Fatalf("时钟推进后应恢复 204，得到 %d", recovered.StatusCode)
	}
}
