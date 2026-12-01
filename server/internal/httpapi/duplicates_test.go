package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/aiauth"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func TestHTTPDuplicatesListMergeAndPermissions(t *testing.T) {
	env := newTestEnv(t)
	jpg := makeJPG(t, t.TempDir(), 160, 120)

	// 1) 同 normal 库上传 2 份同指纹文件。
	r1 := env.uploadBytes(t, env.libID, "", "dup1.jpg", jpg)
	defer func() { _ = r1.Body.Close() }()
	var a1 gen.AssetDetail
	if err := json.NewDecoder(r1.Body).Decode(&a1); err != nil {
		t.Fatal(err)
	}
	r2 := env.uploadBytes(t, env.libID, "", "dup2.jpg", jpg)
	defer func() { _ = r2.Body.Close() }()
	var a2 gen.AssetDetail
	if err := json.NewDecoder(r2.Body).Decode(&a2); err != nil {
		t.Fatal(err)
	}

	// 另建 1 个 cos 库上传同指纹文件验证跨 kind 拦截与只读标识。
	cosDir := filepath.Join(t.TempDir(), "cos")
	if err := os.MkdirAll(cosDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cosLibID := uuid.NewString()
	if _, err := env.q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: cosLibID, Name: "cos", RootPath: cosDir, Kind: "cos",
		CreatedAt: store.FormatTimestamp(time.Now()),
	}); err != nil {
		t.Fatal(err)
	}
	r3 := env.uploadBytes(t, cosLibID, "CoserX/Set1", "dup3.jpg", jpg)
	defer func() { _ = r3.Body.Close() }()
	var a3 gen.AssetDetail
	if err := json.NewDecoder(r3.Body).Decode(&a3); err != nil {
		t.Fatal(err)
	}

	// 2) GET /api/v1/duplicates 返回 1 组 3 条（crossKind=true, mergeable=true）。
	reqList, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/duplicates?limit=20", nil)
	reqList.Header.Set("Authorization", "Bearer "+env.token)
	respList := env.doRaw(t, reqList)
	defer func() { _ = respList.Body.Close() }()
	if respList.StatusCode != http.StatusOK {
		t.Fatalf("GET /duplicates 状态码 = %d, want 200", respList.StatusCode)
	}
	var list gen.DuplicateGroupList
	if err := json.NewDecoder(respList.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	if list.TotalGroups != 1 || len(list.Groups) != 1 || !list.Groups[0].CrossKind || !list.Groups[0].Mergeable || len(list.Groups[0].Items) != 3 {
		t.Fatalf("GET /duplicates 结果异常: %+v", list)
	}

	// 3) 跨 kind 合并返回 409 CROSS_LIBRARY_KIND_MERGE_FORBIDDEN。
	crossBody, _ := json.Marshal(gen.MergeDuplicatesRequest{
		KeepAssetId:   a1.Id.String(),
		MergeAssetIds: []string{a3.Id.String()},
	})
	reqCross, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/duplicates/merge", bytes.NewReader(crossBody))
	reqCross.Header.Set("Authorization", "Bearer "+env.token)
	reqCross.Header.Set("Content-Type", "application/json")
	respCross := env.doRaw(t, reqCross)
	defer func() { _ = respCross.Body.Close() }()
	if respCross.StatusCode != http.StatusConflict {
		t.Fatalf("跨 kind 合并状态码 = %d, want 409", respCross.StatusCode)
	}
	var crossErr struct {
		Code string `json:"code"`
	}
	_ = json.NewDecoder(respCross.Body).Decode(&crossErr)
	if crossErr.Code != codeCrossLibraryKindMergeForbidden {
		t.Fatalf("跨 kind 合并错误码 = %q, want %q", crossErr.Code, codeCrossLibraryKindMergeForbidden)
	}

	// 4) 同 kind 合并（带 Idempotency-Key 头）：首次 200 replayed=false，重放 200 replayed=true。
	okBody, _ := json.Marshal(gen.MergeDuplicatesRequest{
		KeepAssetId:   a1.Id.String(),
		MergeAssetIds: []string{a2.Id.String()},
	})
	sendMerge := func() gen.MergeDuplicatesResult {
		req, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/duplicates/merge", bytes.NewReader(okBody))
		req.Header.Set("Authorization", "Bearer "+env.token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "http-merge-key-1")
		resp := env.doRaw(t, req)
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /duplicates/merge 状态码 = %d, want 200", resp.StatusCode)
		}
		var out gen.MergeDuplicatesResult
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := sendMerge()
	if first.Replayed || first.KeepAssetId != a1.Id.String() || len(first.TrashedItems) != 1 {
		t.Fatalf("首次合并回执异常: %+v", first)
	}
	second := sendMerge()
	if !second.Replayed || second.MergeId != first.MergeId {
		t.Fatalf("幂等重放回执异常: %+v", second)
	}

	// 5) 核实 AI 权限映射：GET /api/v1/duplicates 映射 read，POST /api/v1/duplicates/merge 未映射（仅管理员）。
	if scope, _, mapped := requiredAIScope(http.MethodGet, "/api/v1/duplicates"); !mapped || scope != aiauth.ScopeRead {
		t.Fatalf("GET /api/v1/duplicates AI scope = (%q,%v), want (read,true)", scope, mapped)
	}
	if _, _, mapped := requiredAIScope(http.MethodPost, "/api/v1/duplicates/merge"); mapped {
		t.Fatalf("POST /api/v1/duplicates/merge 不应对 AI 开放")
	}
}
