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

func TestHTTPDuplicateIgnoresEndpointsAndPermissions(t *testing.T) {
	env := newTestEnv(t)
	jpg := makeJPG(t, t.TempDir(), 120, 90)

	upload := func(name string) string {
		t.Helper()
		resp := env.uploadBytes(t, env.libID, "", name, jpg)
		defer func() { _ = resp.Body.Close() }()
		var detail gen.AssetDetail
		if err := json.NewDecoder(resp.Body).Decode(&detail); err != nil {
			t.Fatal(err)
		}
		return detail.Id.String()
	}

	id1 := upload("ig1.jpg")
	id2 := upload("ig2.jpg")

	// 1) POST /api/v1/duplicates/ignores 创建成对忽略。
	createBody, _ := json.Marshal(gen.DuplicateIgnoreCreateRequest{
		Scope: gen.DuplicateIgnoreScopeExact,
		Pairs: &[]gen.DuplicateIgnorePairInput{{AssetIdA: id2, AssetIdB: id1}},
	})
	resp := env.do(t, http.MethodPost, "/api/v1/duplicates/ignores", string(createBody))
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /duplicates/ignores 状态码 = %d, want 200", resp.StatusCode)
	}
	var created gen.DuplicateIgnoreCreateResponse
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	if created.Scope != gen.DuplicateIgnoreScopeExact || created.CreatedOrUpdated != 1 {
		t.Fatalf("POST /duplicates/ignores 响应异常: %+v", created)
	}

	// 2) GET /api/v1/duplicates 隐藏已忽略组。
	dupResp := env.do(t, http.MethodGet, "/api/v1/duplicates", "")
	defer func() { _ = dupResp.Body.Close() }()
	var dupList gen.DuplicateGroupList
	if err := json.NewDecoder(dupResp.Body).Decode(&dupList); err != nil {
		t.Fatal(err)
	}
	if dupList.TotalGroups != 0 || len(dupList.Groups) != 0 {
		t.Fatalf("忽略后 GET /duplicates 应为空: %+v", dupList)
	}

	// 3) 创建 AI read 客户端：GET /api/v1/duplicates/ignores 放行 200，POST/DELETE 返回 403。
	_, aiToken, err := env.s.aiAuth.CreateClient(context.Background(), aiauth.CreateClientInput{
		Label:  "dup-read-ai",
		Scopes: []aiauth.Scope{aiauth.ScopeRead},
	})
	if err != nil {
		t.Fatalf("创建 AI 客户端失败: %v", err)
	}
	reqGetAI, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/duplicates/ignores?scope=exact", nil)
	reqGetAI.Header.Set("Authorization", "Bearer "+aiToken)
	respGetAI := env.doRaw(t, reqGetAI)
	defer func() { _ = respGetAI.Body.Close() }()
	if respGetAI.StatusCode != http.StatusOK {
		t.Fatalf("AI read GET /duplicates/ignores 状态码 = %d, want 200", respGetAI.StatusCode)
	}
	var igList gen.DuplicateIgnoreList
	if err := json.NewDecoder(respGetAI.Body).Decode(&igList); err != nil {
		t.Fatal(err)
	}
	if igList.Total != 1 || len(igList.Items) != 1 || igList.Items[0].AssetA.ThumbUrl == "" || igList.Items[0].AssetB.ThumbUrl == "" {
		t.Fatalf("GET /duplicates/ignores 响应异常: %+v", igList)
	}

	reqPostAI, _ := http.NewRequest(http.MethodPost, env.ts.URL+"/api/v1/duplicates/ignores", bytes.NewReader(createBody))
	reqPostAI.Header.Set("Authorization", "Bearer "+aiToken)
	reqPostAI.Header.Set("Content-Type", "application/json")
	respPostAI := env.doRaw(t, reqPostAI)
	_ = respPostAI.Body.Close()
	if respPostAI.StatusCode != http.StatusForbidden {
		t.Fatalf("AI POST /duplicates/ignores 应返回 403, got %d", respPostAI.StatusCode)
	}

	reqDelAI, _ := http.NewRequest(http.MethodDelete, env.ts.URL+"/api/v1/duplicates/ignores?scope=exact&assetIdA="+id1+"&assetIdB="+id2, nil)
	reqDelAI.Header.Set("Authorization", "Bearer "+aiToken)
	respDelAI := env.doRaw(t, reqDelAI)
	_ = respDelAI.Body.Close()
	if respDelAI.StatusCode != http.StatusForbidden {
		t.Fatalf("AI DELETE /duplicates/ignores 应返回 403, got %d", respDelAI.StatusCode)
	}

	// 4) 管理员撤销忽略 -> 204，GET /api/v1/duplicates 恢复显示。
	delResp := env.do(t, http.MethodDelete, "/api/v1/duplicates/ignores?scope=exact&assetIdA="+id1+"&assetIdB="+id2, "")
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /duplicates/ignores 状态码 = %d, want 204", delResp.StatusCode)
	}
	dupResp2 := env.do(t, http.MethodGet, "/api/v1/duplicates", "")
	defer func() { _ = dupResp2.Body.Close() }()
	var dupList2 gen.DuplicateGroupList
	if err := json.NewDecoder(dupResp2.Body).Decode(&dupList2); err != nil {
		t.Fatal(err)
	}
	if dupList2.TotalGroups != 1 || len(dupList2.Groups) != 1 {
		t.Fatalf("撤销后 GET /duplicates 应恢复 1 组: %+v", dupList2)
	}
}
