package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/aiauth"
	"qimeng-media/server/internal/diagbundle"
	"qimeng-media/server/internal/httpapi/gen"
)

func sampleDiagBundleJSON(t *testing.T, id, trigger, summary string, extraDetail string) string {
	t.Helper()
	dev := "Pixel-Diag"
	page := "/app/detail"
	ev := gen.DiagnosticBundleEvent{
		TsMs: 1766217600000,
		Kind: "player",
		Name: "buffer_stall",
		Page: &page,
	}
	if extraDetail != "" {
		ev.Detail = &extraDetail
	}
	used := 120
	req := gen.DiagnosticBundleUpload{
		BundleId:      id,
		Trigger:       gen.DiagnosticBundleTrigger(trigger),
		TriggeredAtMs: 1766217601000,
		Summary:       summary,
		DeviceModel:   &dev,
		Page:          &page,
		MemorySummary: &gen.DiagnosticBundleMemorySummary{JavaUsedMb: &used},
		Events:        []gen.DiagnosticBundleEvent{ev},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestHTTPDiagBundlesUploadDedupRedactionAndAIPermissions(t *testing.T) {
	env := newTestEnv(t)

	fakeBearer := "demo" + strings.Repeat("k", 12)
	fakeSerial := "SN" + strings.Repeat("5", 8)
	body := sampleDiagBundleJSON(
		t,
		"diag-20261220-01",
		"player_stall",
		`播放卡顿 Bearer `+fakeBearer+` path=C:\Users\alice\video.mp4`,
		`serialNumber=`+fakeSerial+` /home/alice/secret.log`,
	)

	// 1) 首次上报返回 201 且 deduplicated=false。
	resp1 := env.do(t, http.MethodPost, "/api/v1/diagnostics/bundles", body)
	defer func() { _ = resp1.Body.Close() }()
	if resp1.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(resp1.Body)
		t.Fatalf("首次上报期望 201, got %d %s", resp1.StatusCode, raw)
	}
	var up1 gen.DiagnosticBundleUploadResponse
	if err := json.NewDecoder(resp1.Body).Decode(&up1); err != nil {
		t.Fatal(err)
	}
	if up1.Deduplicated || up1.BundleId != "diag-20261220-01" || up1.ReceivedAt == "" {
		t.Fatalf("首次上报响应异常: %+v", up1)
	}

	// 2) 同 bundleId 重复上报返回 200 且 deduplicated=true。
	resp2 := env.do(t, http.MethodPost, "/api/v1/diagnostics/bundles", body)
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("重复上报期望 200, got %d", resp2.StatusCode)
	}
	var up2 gen.DiagnosticBundleUploadResponse
	if err := json.NewDecoder(resp2.Body).Decode(&up2); err != nil {
		t.Fatal(err)
	}
	if !up2.Deduplicated || up2.ReceivedAt != up1.ReceivedAt {
		t.Fatalf("重复上报响应异常: %+v", up2)
	}

	// 3) AI read scope 可只读查阅列表与详情且内容已全字段脱敏；AI POST 必须返回 403。
	_, aiToken, err := env.s.aiAuth.CreateClient(context.Background(), aiauth.CreateClientInput{
		Label:  "diag-read-ai",
		Scopes: []aiauth.Scope{aiauth.ScopeRead},
	})
	if err != nil {
		t.Fatalf("创建 AI 客户端失败: %v", err)
	}

	reqList, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/diagnostics/bundles?trigger=player_stall&deviceModel=pixel", nil)
	reqList.Header.Set("Authorization", "Bearer "+aiToken)
	respList := env.doRaw(t, reqList)
	listRaw, _ := io.ReadAll(respList.Body)
	_ = respList.Body.Close()
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("AI read GET /diagnostics/bundles 期望 200, got %d %s", respList.StatusCode, listRaw)
	}
	for _, secret := range []string{fakeBearer, fakeSerial, "C:\\Users\\alice", "/home/alice"} {
		if strings.Contains(string(listRaw), secret) {
			t.Fatalf("列表响应泄露敏感信息 %q: %s", secret, listRaw)
		}
	}
	var list gen.DiagnosticBundleList
	if err := json.Unmarshal(listRaw, &list); err != nil {
		t.Fatal(err)
	}
	if list.TotalStored != 1 || list.TotalBytes <= 0 || len(list.Items) != 1 || list.Items[0].EventCount != 1 {
		t.Fatalf("列表响应字段异常: %+v", list)
	}

	reqDetail, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/diagnostics/bundles/diag-20261220-01", nil)
	reqDetail.Header.Set("Authorization", "Bearer "+aiToken)
	respDetail := env.doRaw(t, reqDetail)
	detailRaw, _ := io.ReadAll(respDetail.Body)
	_ = respDetail.Body.Close()
	if respDetail.StatusCode != http.StatusOK {
		t.Fatalf("AI read GET /diagnostics/bundles/{id} 期望 200, got %d %s", respDetail.StatusCode, detailRaw)
	}
	for _, secret := range []string{fakeBearer, fakeSerial, "C:\\Users\\alice", "/home/alice"} {
		if strings.Contains(string(detailRaw), secret) {
			t.Fatalf("详情响应泄露敏感信息 %q: %s", secret, detailRaw)
		}
	}

	reqPostAI, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/diagnostics/bundles", strings.NewReader(body))
	reqPostAI.Header.Set("Authorization", "Bearer "+aiToken)
	reqPostAI.Header.Set("Content-Type", "application/json")
	respPostAI := env.doRaw(t, reqPostAI)
	_ = respPostAI.Body.Close()
	if respPostAI.StatusCode != http.StatusForbidden {
		t.Fatalf("AI POST /diagnostics/bundles 期望 403, got %d", respPostAI.StatusCode)
	}
}

func TestHTTPDiagBundlesOversizeTraversalNotFoundAndRateLimit(t *testing.T) {
	env := newTestEnv(t)

	// 1) 超过 256 KiB 的单包 JSON 返回 400。
	oversizeBody := `{"bundleId":"big-1","trigger":"jank","triggeredAtMs":1000,"summary":"` + strings.Repeat("a", diagbundle.MaxBundleBytes) + `","events":[{"tsMs":1000,"kind":"k","name":"n"}]}`
	respBig := env.do(t, http.MethodPost, "/api/v1/diagnostics/bundles", oversizeBody)
	_ = respBig.Body.Close()
	if respBig.StatusCode != http.StatusBadRequest {
		t.Fatalf("超 256 KiB 上报期望 400, got %d", respBig.StatusCode)
	}

	// 2) 非法/路径穿越 bundleId 返回 400；不存在的合法 bundleId 返回 404。
	respBadID := env.do(t, http.MethodGet, "/api/v1/diagnostics/bundles/bad.id", "")
	_ = respBadID.Body.Close()
	if respBadID.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法 bundleId 期望 400, got %d", respBadID.StatusCode)
	}
	respTraversal := env.do(t, http.MethodPost, "/api/v1/diagnostics/bundles", sampleDiagBundleJSON(t, "../escape", "jank", "bad", ""))
	_ = respTraversal.Body.Close()
	if respTraversal.StatusCode != http.StatusBadRequest {
		t.Fatalf("路径穿越 bundleId 上报期望 400, got %d", respTraversal.StatusCode)
	}
	respMissing := env.do(t, http.MethodGet, "/api/v1/diagnostics/bundles/not-found-bundle", "")
	_ = respMissing.Body.Close()
	if respMissing.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在诊断包期望 404, got %d", respMissing.StatusCode)
	}

	// 3) 独立限速（burst=4）：重置限速器并用固定时钟连续上报 5 次，第 5 次返回 429 RATE_LIMITED + Retry-After。
	fixedNow := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	env.s.now = func() time.Time { return fixedNow }
	env.s.diagBundlesLimit = newTokenBucketLimiter(float64(diagBundlesRatePerHour)/3600.0, diagBundlesRateBurst, diagBundlesLimiterMaxKeys)
	smallStore, err := diagbundle.NewStore(diagbundle.Options{
		Dir:        filepath.Join(t.TempDir(), "bundles"),
		MaxBundles: 2,
		Now: func() time.Time {
			fixedNow = fixedNow.Add(time.Millisecond)
			return fixedNow
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.s.diagBundles = smallStore

	for i := 1; i <= diagBundlesRateBurst; i++ {
		r := env.do(t, http.MethodPost, "/api/v1/diagnostics/bundles", sampleDiagBundleJSON(t, fmt.Sprintf("rl-%d", i), "jank", "burst ok", ""))
		_ = r.Body.Close()
		if r.StatusCode != http.StatusCreated {
			t.Fatalf("第 %d 次 burst 上报期望 201, got %d", i, r.StatusCode)
		}
	}
	rLimited := env.do(t, http.MethodPost, "/api/v1/diagnostics/bundles", sampleDiagBundleJSON(t, "rl-5", "jank", "should limit", ""))
	limitedBody, _ := io.ReadAll(rLimited.Body)
	_ = rLimited.Body.Close()
	if rLimited.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(limitedBody), codeRateLimited) || rLimited.Header.Get("Retry-After") == "" {
		t.Fatalf("第 5 次上报期望 429 RATE_LIMITED + Retry-After, got status=%d retryAfter=%q body=%s",
			rLimited.StatusCode, rLimited.Header.Get("Retry-After"), limitedBody)
	}

	// 同时验证轮转淘汰仅保留最新 2 份（rl-3 / rl-4）。
	rList := env.do(t, http.MethodGet, "/api/v1/diagnostics/bundles", "")
	defer func() { _ = rList.Body.Close() }()
	var list gen.DiagnosticBundleList
	if err := json.NewDecoder(rList.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if list.TotalStored != 2 || len(list.Items) != 2 {
		t.Fatalf("轮转后应仅留 2 份, got %+v", list)
	}
}
