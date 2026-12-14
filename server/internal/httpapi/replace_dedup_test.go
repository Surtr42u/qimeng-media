package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store/db"
)

func buildReplaceMultipart(t *testing.T, fileFirst bool, fileNameField string, expectedVersion int64, fileBytes []byte) (string, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	writeMeta := func() {
		if err := w.WriteField("expectedContentVersion", strconv.FormatInt(expectedVersion, 10)); err != nil {
			t.Fatal(err)
		}
		if fileNameField != "" {
			if err := w.WriteField("filename", fileNameField); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeFile := func() {
		fw, err := w.CreateFormFile("file", "upload.jpg")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(fileBytes); err != nil {
			t.Fatal(err)
		}
	}
	if fileFirst {
		writeFile()
		writeMeta()
	} else {
		writeMeta()
		writeFile()
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return w.FormDataContentType(), &buf
}

func TestHTTPDirectUploadDuplicatePolicyAndReplaceFlow(t *testing.T) {
	env := newTestEnv(t)
	jpg1 := makeJPG(t, t.TempDir(), 120, 80)
	jpg2 := makeJPG(t, t.TempDir(), 200, 140)

	// 1) 首次直传：201，返回 contentSha256 与 contentVersion=1。
	resp1 := env.uploadBytes(t, env.libID, "", "base.jpg", jpg1)
	defer func() { _ = resp1.Body.Close() }()
	if resp1.StatusCode != http.StatusCreated {
		t.Fatalf("首次直传状态码 = %d, want 201", resp1.StatusCode)
	}
	var d1 gen.AssetDetail
	if err := json.NewDecoder(resp1.Body).Decode(&d1); err != nil {
		t.Fatalf("解析首次直传响应失败: %v", err)
	}
	if d1.ContentSha256 == nil || *d1.ContentSha256 == "" || d1.ContentVersion == nil || *d1.ContentVersion != 1 {
		t.Fatalf("首次直传缺少 contentSha256/contentVersion: sha=%v ver=%v", d1.ContentSha256, d1.ContentVersion)
	}
	if d1.OrigUrl == nil || !strings.Contains(*d1.OrigUrl, "&v=1") {
		t.Fatalf("首次直传 origUrl 应附 &v=1: %v", d1.OrigUrl)
	}

	// 2) 同内容 duplicatePolicy=skip：200 + duplicateSkipped=true + duplicateMatches。
	reqSkip, err := http.NewRequest(http.MethodPost,
		env.ts.URL+"/api/v1/assets/upload?libraryId="+env.libID+"&dir=&filename=dup.jpg&duplicatePolicy=skip",
		bytes.NewReader(jpg1))
	if err != nil {
		t.Fatal(err)
	}
	reqSkip.Header.Set("Authorization", "Bearer "+env.token)
	reqSkip.Header.Set("Content-Type", "application/octet-stream")
	respSkip := env.doRaw(t, reqSkip)
	defer func() { _ = respSkip.Body.Close() }()
	if respSkip.StatusCode != http.StatusOK {
		t.Fatalf("duplicatePolicy=skip 状态码 = %d, want 200", respSkip.StatusCode)
	}
	var dSkip gen.AssetDetail
	if err := json.NewDecoder(respSkip.Body).Decode(&dSkip); err != nil {
		t.Fatalf("解析 skip 响应失败: %v", err)
	}
	if dSkip.DuplicateSkipped == nil || !*dSkip.DuplicateSkipped || dSkip.DuplicateMatches == nil || len(*dSkip.DuplicateMatches) != 1 {
		t.Fatalf("skip 响应不符: skipped=%v matches=%v", dSkip.DuplicateSkipped, dSkip.DuplicateMatches)
	}

	// 3) 同内容 duplicatePolicy=reject：409 DUPLICATE_ASSET + details.duplicates。
	reqRej, err := http.NewRequest(http.MethodPost,
		env.ts.URL+"/api/v1/assets/upload?libraryId="+env.libID+"&dir=&filename=rej.jpg&duplicatePolicy=reject",
		bytes.NewReader(jpg1))
	if err != nil {
		t.Fatal(err)
	}
	reqRej.Header.Set("Authorization", "Bearer "+env.token)
	reqRej.Header.Set("Content-Type", "application/octet-stream")
	respRej := env.doRaw(t, reqRej)
	defer func() { _ = respRej.Body.Close() }()
	if respRej.StatusCode != http.StatusConflict {
		t.Fatalf("duplicatePolicy=reject 状态码 = %d, want 409", respRej.StatusCode)
	}
	var rejErr struct {
		Code    string `json:"code"`
		Details struct {
			Duplicates []gen.DuplicateAssetSummary `json:"duplicates"`
		} `json:"details"`
	}
	if err := json.NewDecoder(respRej.Body).Decode(&rejErr); err != nil {
		t.Fatalf("解析 reject 错误响应失败: %v", err)
	}
	if rejErr.Code != codeDuplicateAsset || len(rejErr.Details.Duplicates) != 1 || rejErr.Details.Duplicates[0].AssetId != d1.Id.String() {
		t.Fatalf("reject 错误体不符: %+v", rejErr)
	}

	// 4) GET /api/v1/assets/{id} 返回 contentSha256 与 contentVersion=1。
	reqGet, err := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/assets/"+d1.Id.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	reqGet.Header.Set("Authorization", "Bearer "+env.token)
	respGet := env.doRaw(t, reqGet)
	defer func() { _ = respGet.Body.Close() }()
	if respGet.StatusCode != http.StatusOK {
		t.Fatalf("GET 详情状态码 = %d, want 200", respGet.StatusCode)
	}
	var detail gen.AssetDetail
	if err := json.NewDecoder(respGet.Body).Decode(&detail); err != nil {
		t.Fatal(err)
	}
	if detail.ContentSha256 == nil || *detail.ContentSha256 != *d1.ContentSha256 || detail.ContentVersion == nil || *detail.ContentVersion != 1 {
		t.Fatalf("详情缺少 contentSha256/contentVersion: sha=%v ver=%v", detail.ContentSha256, detail.ContentVersion)
	}
	if detail.OrigUrl == nil || !strings.Contains(*detail.OrigUrl, "&v=1") {
		t.Fatalf("替换前详情 origUrl 应附 &v=1: %v", detail.OrigUrl)
	}

	// 5) POST /api/v1/assets/{id}/replace（file 字段在 expectedContentVersion 之前传入）：200 + contentVersion=2。
	ct, body := buildReplaceMultipart(t, true, "base_v2.jpg", 1, jpg2)
	reqRep, err := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/assets/"+d1.Id.String()+"/replace", body)
	if err != nil {
		t.Fatal(err)
	}
	reqRep.Header.Set("Authorization", "Bearer "+env.token)
	reqRep.Header.Set("Content-Type", ct)
	respRep := env.doRaw(t, reqRep)
	defer func() { _ = respRep.Body.Close() }()
	if respRep.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(respRep.Body)
		t.Fatalf("replace 状态码 = %d, body=%s", respRep.StatusCode, string(raw))
	}
	var repRes gen.ReplaceAssetResult
	if err := json.NewDecoder(respRep.Body).Decode(&repRes); err != nil {
		t.Fatalf("解析 replace 响应失败: %v", err)
	}
	if repRes.AssetId != d1.Id.String() || repRes.Path != "base_v2.jpg" || repRes.ContentVersion != 2 || repRes.PreviousTrashId == "" {
		t.Fatalf("replace 结果不符: %+v", repRes)
	}

	// 5b) 替换后重新拉取详情：origUrl 必须升级至 &v=2 且直链验签通过、返回新内容 bytes。
	detailAfter := env.detail(t, d1.Id.String())
	if detailAfter.ContentVersion == nil || *detailAfter.ContentVersion != 2 {
		t.Fatalf("替换后详情 contentVersion = %v, want 2", detailAfter.ContentVersion)
	}
	if detailAfter.OrigUrl == nil || !strings.Contains(*detailAfter.OrigUrl, "&v=2") || *detailAfter.OrigUrl == *detail.OrigUrl {
		t.Fatalf("替换后 origUrl 未随版本轮换: before=%v after=%v", detail.OrigUrl, detailAfter.OrigUrl)
	}
	origResp, err := http.Get(env.ts.URL + *detailAfter.OrigUrl)
	if err != nil {
		t.Fatal(err)
	}
	origBody := readAll(t, origResp)
	if origResp.StatusCode != http.StatusOK || !bytes.Equal(origBody, jpg2) {
		t.Fatalf("替换后带 &v=2 的 origUrl 验签或内容失败: status=%d len=%d", origResp.StatusCode, len(origBody))
	}

	// 6) 用旧版本号 1 再次 replace：409 CONTENT_VERSION_CONFLICT。
	ct2, body2 := buildReplaceMultipart(t, false, "", 1, jpg1)
	reqConflict, err := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/assets/"+d1.Id.String()+"/replace", body2)
	if err != nil {
		t.Fatal(err)
	}
	reqConflict.Header.Set("Authorization", "Bearer "+env.token)
	reqConflict.Header.Set("Content-Type", ct2)
	respConflict := env.doRaw(t, reqConflict)
	defer func() { _ = respConflict.Body.Close() }()
	if respConflict.StatusCode != http.StatusConflict {
		t.Fatalf("过期版本 replace 状态码 = %d, want 409", respConflict.StatusCode)
	}
	var verErr struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(respConflict.Body).Decode(&verErr); err != nil {
		t.Fatal(err)
	}
	if verErr.Code != codeContentVersionConflict {
		t.Fatalf("过期版本错误码 = %q, want %q", verErr.Code, codeContentVersionConflict)
	}
}

func TestHTTPReplaceAssetAllowedMediaTypesDisallowed(t *testing.T) {
	env := newTestEnv(t)
	jpg := makeJPG(t, t.TempDir(), 120, 80)

	respUp := env.uploadBytes(t, env.libID, "", "only_img.jpg", jpg)
	defer func() { _ = respUp.Body.Close() }()
	if respUp.StatusCode != http.StatusCreated {
		t.Fatalf("预置直传状态码 = %d, want 201", respUp.StatusCode)
	}
	var uploaded gen.AssetDetail
	if err := json.NewDecoder(respUp.Body).Decode(&uploaded); err != nil {
		t.Fatal(err)
	}

	if _, err := env.q.UpdateLibraryAllowedMediaTypes(context.Background(), db.UpdateLibraryAllowedMediaTypesParams{
		AllowedMediaTypes: `["image"]`,
		ID:                env.libID,
	}); err != nil {
		t.Fatal(err)
	}

	mp4Bytes := []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm',
		0x00, 0x00, 0x02, 0x00, 'i', 's', 'o', 'm', 'i', 's', 'o', '2',
		0x00, 0x00, 0x00, 0x08, 'm', 'o', 'o', 'v',
	}
	ct, body := buildReplaceMultipart(t, true, "clip.mp4", 1, mp4Bytes)
	req, err := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/assets/"+uploaded.Id.String()+"/replace", body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)
	req.Header.Set("Content-Type", ct)
	resp := env.doRaw(t, req)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadRequest {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("白名单拦截状态码 = %d, want 400, body=%s", resp.StatusCode, string(raw))
	}
	var errResp struct {
		Code    string `json:"code"`
		Details struct {
			DetectedMediaType string   `json:"detectedMediaType"`
			AllowedMediaTypes []string `json:"allowedMediaTypes"`
		} `json:"details"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&errResp); err != nil {
		t.Fatal(err)
	}
	if errResp.Code != codeLibraryMediaTypeDisallowed || errResp.Details.DetectedMediaType != "video" {
		t.Fatalf("白名单拦截错误响应不符: %+v", errResp)
	}
}
