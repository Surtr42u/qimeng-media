package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
)

// TestIngestLocalEndpoint 覆盖 POST /libraries/{id}/ingest-local 的协议面：
// 真移动入库（201）、重复内容幂等（200 already_present，源不动）、撞名冲突（409）、
// 未配置读根（403）。库与源都在隔离临时目录，不接触真实库。
func TestIngestLocalEndpoint(t *testing.T) {
	env := newTestEnv(t)
	srcDir := t.TempDir()
	env.cfg.IngestLocal.ReadRoots = []string{srcDir}

	src := filepath.Join(srcDir, "incoming.jpg")
	writeTestJPG(t, src, 8, 8)

	post := func(body string) (*http.Response, gen.IngestLocalResult) {
		t.Helper()
		resp := env.do(t, http.MethodPost, "/api/v1/libraries/"+env.libID+"/ingest-local", body)
		var out gen.IngestLocalResult
		if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				t.Fatalf("解析响应失败: %v", err)
			}
		}
		closeBody(resp)
		return resp, out
	}

	req := `{"sourcePath":"` + jsonPath(src) + `","fileName":"本地 1.jpg","directory":"合集 (1)","move":true}`
	resp, first := post(req)
	if resp.StatusCode != http.StatusCreated || first.Status != gen.Ingested || first.SourceKept {
		t.Fatalf("首次入库应 201 ingested: status=%d body=%+v", resp.StatusCode, first)
	}
	if first.RelPath != "合集 (1)/本地 1.jpg" || first.SizeBytes == 0 || first.AssetId == "" {
		t.Fatalf("响应字段不符: %+v", first)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("move=true 源应已移走: %v", err)
	}
	// 索引可见：走真实列表端点（不直查库）
	if _, ok := env.assetIDByName(t, "本地 1.jpg"); !ok {
		t.Fatal("入库后列表应能查到新资产")
	}

	// 同内容副本：already_present，源保留，资产 ID 与首次一致
	dup := filepath.Join(srcDir, "dup.jpg")
	body, err := os.ReadFile(filepath.Join(env.media, "合集 (1)", "本地 1.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dup, body, 0o644); err != nil {
		t.Fatal(err)
	}
	dupReq := `{"sourcePath":"` + jsonPath(dup) + `","fileName":"本地 1.jpg","directory":"合集 (1)","move":true}`
	resp, again := post(dupReq)
	if resp.StatusCode != http.StatusOK || again.Status != gen.AlreadyPresent || !again.SourceKept {
		t.Fatalf("重复内容应 200 already_present: status=%d body=%+v", resp.StatusCode, again)
	}
	if again.AssetId != first.AssetId || again.Sha256 == nil || *again.Sha256 == "" {
		t.Fatalf("幂等应返回既有资产与摘要: %+v", again)
	}
	if _, err := os.Stat(dup); err != nil {
		t.Fatalf("already_present 不得动源: %v", err)
	}

	// 不同内容撞名：409，源与目标都不动
	other := filepath.Join(srcDir, "other.jpg")
	writeTestJPG(t, other, 16, 16)
	conflictReq := `{"sourcePath":"` + jsonPath(other) + `","fileName":"本地 1.jpg","directory":"合集 (1)","move":true}`
	resp, _ = post(conflictReq)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("撞名不同内容应 409，得到 %d", resp.StatusCode)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("冲突时源不应被动: %v", err)
	}

	// 未配置读根：403
	env.cfg.IngestLocal.ReadRoots = nil
	resp, _ = post(conflictReq)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("未配置读根应 403，得到 %d", resp.StatusCode)
	}
}

// jsonPath 把 Windows 路径转成 JSON 字符串字面量（反斜杠转义由 json.Marshal 负责）。
func jsonPath(p string) string {
	b, _ := json.Marshal(p)
	return string(b[1 : len(b)-1])
}

// TestMediaGuardHTTPErrorCodes 验证防写入中抢跑（409 SOURCE_BUSY）与容器不完整（422 INCOMPLETE_MEDIA）
// 在本机入库、批量入库、直传上传与无损替换四条 HTTP 通道上的协议错误码与中文提示。
func TestMediaGuardHTTPErrorCodes(t *testing.T) {
	env := newTestEnv(t)
	srcDir := t.TempDir()
	env.cfg.IngestLocal.ReadRoots = []string{srcDir}

	truncMP4 := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'i', 's', 'o', '2',
		0x00, 0x10, 0x00, 0x00, 'm', 'd', 'a', 't', 0x01, 0x02, 0x03, 0x04,
	}
	truncMP4Path := filepath.Join(srcDir, "half.mp4")
	if err := os.WriteFile(truncMP4Path, truncMP4, 0o600); err != nil {
		t.Fatal(err)
	}
	tdlPath := filepath.Join(srcDir, "clip.mp4.tdl")
	validMP4 := append(append([]byte(nil), truncMP4[:24]...), 0, 0, 0, 8, 'm', 'o', 'o', 'v')
	if err := os.WriteFile(tdlPath, validMP4, 0o600); err != nil {
		t.Fatal(err)
	}
	okJPGPath := filepath.Join(srcDir, "ok.jpg")
	writeTestJPG(t, okJPGPath, 16, 16)

	assertErrCode := func(t *testing.T, resp *http.Response, wantStatus int, wantCode string) {
		t.Helper()
		defer closeBody(resp)
		if resp.StatusCode != wantStatus {
			t.Fatalf("HTTP 状态码 = %d, want %d", resp.StatusCode, wantStatus)
		}
		var errBody struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&errBody); err != nil {
			t.Fatalf("解析错误响应失败: %v", err)
		}
		if errBody.Code != wantCode || !strings.Contains(errBody.Message, "请等待下载完成后重试") {
			t.Fatalf("错误响应异常: %+v (want code=%s)", errBody, wantCode)
		}
	}

	// 1) ingest-local 半截 MP4 → 422 INCOMPLETE_MEDIA。
	resp := env.do(t, http.MethodPost, "/api/v1/libraries/"+env.libID+"/ingest-local",
		`{"sourcePath":"`+jsonPath(truncMP4Path)+`","fileName":"half.mp4","move":true}`)
	assertErrCode(t, resp, http.StatusUnprocessableEntity, codeIncompleteMedia)

	// 2) ingest-local .tdl 临时后缀 → 422 INCOMPLETE_MEDIA。
	resp = env.do(t, http.MethodPost, "/api/v1/libraries/"+env.libID+"/ingest-local",
		`{"sourcePath":"`+jsonPath(tdlPath)+`","fileName":"clip.mp4","move":true}`)
	assertErrCode(t, resp, http.StatusUnprocessableEntity, codeIncompleteMedia)

	// 3) ingest-local/batch 混合完整图与半截视频 → 200，单项报 INCOMPLETE_MEDIA 不中断整批。
	batchResp := env.do(t, http.MethodPost, "/api/v1/libraries/"+env.libID+"/ingest-local/batch",
		`{"items":[{"sourcePath":"`+jsonPath(okJPGPath)+`","fileName":"ok.jpg"},{"sourcePath":"`+jsonPath(truncMP4Path)+`","fileName":"half.mp4"}]}`)
	defer closeBody(batchResp)
	if batchResp.StatusCode != http.StatusOK {
		t.Fatalf("batch 状态码 = %d, want 200", batchResp.StatusCode)
	}
	var batchOut gen.IngestLocalBatchResult
	if err := json.NewDecoder(batchResp.Body).Decode(&batchOut); err != nil {
		t.Fatalf("解析 batch 响应失败: %v", err)
	}
	if batchOut.Ingested != 1 || batchOut.Failed != 1 || batchOut.Items[1].ErrorCode == nil || *batchOut.Items[1].ErrorCode != codeIncompleteMedia {
		t.Fatalf("batch 单项错误映射异常: %+v", batchOut)
	}

	// 4) 直传截断 JPEG → 422 INCOMPLETE_MEDIA。
	fullJPG := makeJPG(t, t.TempDir(), 32, 32)
	truncJPG := fullJPG[:len(fullJPG)-4]
	resp = env.uploadBytes(t, env.libID, "", "trunc.jpg", truncJPG)
	assertErrCode(t, resp, http.StatusUnprocessableEntity, codeIncompleteMedia)

	// 5) 原件无损替换截断 JPEG → 422 INCOMPLETE_MEDIA。
	assetID, ok := env.assetIDByName(t, "ok.jpg")
	if !ok {
		t.Fatal("前置入库资产 ok.jpg 未找到")
	}
	ct, body := buildReplaceMultipart(t, false, "", 1, truncJPG)
	reqRep, err := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/assets/"+assetID+"/replace", body)
	if err != nil {
		t.Fatal(err)
	}
	reqRep.Header.Set("Authorization", "Bearer "+env.token)
	reqRep.Header.Set("Content-Type", ct)
	resp = env.doRaw(t, reqRep)
	assertErrCode(t, resp, http.StatusUnprocessableEntity, codeIncompleteMedia)

	// 6) ErrSourceBusy → 409 SOURCE_BUSY。
	rec := httptest.NewRecorder()
	env.s.writeIngestLocalError(rec, mediawrite.IngestLocalResult{}, filing.ErrSourceBusy)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), codeSourceBusy) {
		t.Fatalf("ErrSourceBusy HTTP 映射异常: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 7) ErrVideoProbeTimeout → 503 VIDEO_PROBE_TIMEOUT（ingest-local / upload / replace 均一致，且不误报 INCOMPLETE_MEDIA）。
	timeoutErr := &filing.VideoProbeTimeoutError{Attempts: 2, Reason: "timeout"}
	for _, tc := range []struct {
		name  string
		write func(*httptest.ResponseRecorder)
	}{
		{"ingest-local", func(r *httptest.ResponseRecorder) {
			env.s.writeIngestLocalError(r, mediawrite.IngestLocalResult{}, timeoutErr)
		}},
		{"upload", func(r *httptest.ResponseRecorder) { env.s.writeUploadServiceError(r, timeoutErr) }},
		{"replace", func(r *httptest.ResponseRecorder) { env.s.writeReplaceError(r, timeoutErr) }},
	} {
		wRec := httptest.NewRecorder()
		tc.write(wRec)
		body := wRec.Body.String()
		if wRec.Code != http.StatusServiceUnavailable || !strings.Contains(body, codeVideoProbeTimeout) || !strings.Contains(body, "勿删除或重新下载") {
			t.Fatalf("%s ErrVideoProbeTimeout HTTP 映射异常: status=%d body=%s", tc.name, wRec.Code, body)
		}
	}
}
