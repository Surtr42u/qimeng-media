package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/creatorprofile"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

func TestLibraryAllowedMediaTypesHTTP(t *testing.T) {
	env := newTestEnv(t)

	// 1) 更新库级允许媒体类型白名单并经 GET /libraries 回显。
	resp := env.do(t, http.MethodPut, "/api/v1/libraries/"+env.libID+"/allowed-media-types",
		`{"allowedMediaTypes":["video","image","image"]}`)
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT allowed-media-types = %d, want 200", resp.StatusCode)
	}
	var updated struct {
		AllowedMediaTypes []string `json:"allowedMediaTypes"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&updated); err != nil {
		t.Fatal(err)
	}
	if len(updated.AllowedMediaTypes) != 2 || updated.AllowedMediaTypes[0] != "image" || updated.AllowedMediaTypes[1] != "video" {
		t.Fatalf("规范化白名单异常: %+v", updated.AllowedMediaTypes)
	}

	// 2) 非法枚举与不存在库均返回 400 / 404。
	bad := env.do(t, http.MethodPut, "/api/v1/libraries/"+env.libID+"/allowed-media-types", `{"allowedMediaTypes":["audio"]}`)
	closeBody(bad)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("非法媒体类型 = %d, want 400", bad.StatusCode)
	}
	missing := env.do(t, http.MethodPut, "/api/v1/libraries/no-such-lib/allowed-media-types", `{"allowedMediaTypes":[]}`)
	closeBody(missing)
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("不存在库 = %d, want 404", missing.StatusCode)
	}
}

func TestSequenceGapsInboxFiltersAuthorsAndHashBackfillHTTP(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	now := env.clock.Now()
	nowStr := store.FormatTimestamp(now)
	oldStr := store.FormatTimestamp(now.Add(-30 * 24 * time.Hour))

	// 写入带外挂字幕的视频资产与老资产，检验 sequence-gaps + inbox 筛选 + hash-backfill。
	vidID := uuid.NewString()
	if _, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: vidID, LibraryID: env.libID, RelPath: "原神 甘雨 3.mp4", FileName: "原神 甘雨 3.mp4",
		MediaType: "video", SizeBytes: 128, Mtime: nowStr, CreatedAt: nowStr, UpdatedAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.q.UpdateAssetSourceWithOrigin(ctx, db.UpdateAssetSourceWithOriginParams{
		Source: sql.NullString{String: "原神", Valid: true}, SourceOrigin: store.SourceOriginExplicit,
		UpdatedAt: nowStr, AssetID: vidID,
	}); err != nil {
		t.Fatal(err)
	}
	oldID := uuid.NewString()
	if _, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: oldID, LibraryID: env.libID, RelPath: "原神 甘雨 1.jpg", FileName: "原神 甘雨 1.jpg",
		MediaType: "image", SizeBytes: 64, Mtime: oldStr, CreatedAt: oldStr, UpdatedAt: oldStr,
	}); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(filepath.Dir(env.media), subtitle.DirName, filepath.Base(env.media))
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "原神 甘雨 3.zh.ass"), []byte("[Script Info]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	assertSequenceGapsResp(t, env, vidID)
	assertInboxAssetFiltersResp(t, env, vidID)
	assertAuthorsFilterWithProfileHandle(t, env, ctx, now)
	assertHashBackfillProgressHTTP(t, env)
}

func assertSequenceGapsResp(t *testing.T, env *testEnv, vidID string) {
	t.Helper()
	resp := env.do(t, http.MethodGet, "/api/v1/assets/sequence-gaps?libraryId="+env.libID, "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET sequence-gaps = %d, want 200", resp.StatusCode)
	}
	var out struct {
		Existing []int `json:"existing"`
		Gaps     []int `json:"gaps"`
		Next     int   `json:"next"`
		Items    []struct {
			AssetID       string   `json:"assetId"`
			SubtitleCount int      `json:"subtitleCount"`
			SubtitleLangs []string `json:"subtitleLangs"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.Next != 4 || len(out.Gaps) != 1 || out.Gaps[0] != 2 {
		t.Fatalf("sequence-gaps 缺号结果异常: %+v", out)
	}
	foundSub := false
	for _, it := range out.Items {
		if it.AssetID == vidID && it.SubtitleCount == 1 && len(it.SubtitleLangs) == 1 && it.SubtitleLangs[0] == "zh-Hans" {
			foundSub = true
		}
	}
	if !foundSub {
		t.Fatalf("sequence-gaps 未返回外挂字幕信息: %+v", out.Items)
	}
}

func assertInboxAssetFiltersResp(t *testing.T, env *testEnv, wantID string) {
	t.Helper()
	resp := env.do(t, http.MethodGet, "/api/v1/assets?missingAuthor=true&sourceOrigin=explicit&recentDays=7", "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET assets inbox filters = %d, want 200", resp.StatusCode)
	}
	var page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != wantID {
		t.Fatalf("收件箱组合筛选结果异常: %+v, want %s", page.Items, wantID)
	}
	bad := env.do(t, http.MethodGet, "/api/v1/assets?recentDays=999", "")
	closeBody(bad)
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("recentDays 越界 = %d, want 400", bad.StatusCode)
	}
}

func assertAuthorsFilterWithProfileHandle(t *testing.T, env *testEnv, ctx context.Context, now time.Time) {
	t.Helper()
	nowStr := store.FormatTimestamp(now)
	if err := env.q.UpsertAuthor(ctx, db.UpsertAuthorParams{
		ID: "alice", DisplayName: "爱丽丝", Type: "regular", CreatedAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.q.UpsertAuthor(ctx, db.UpsertAuthorParams{
		ID: "cos_bob", DisplayName: "BobCos", Type: "cos", CreatedAt: nowStr,
	}); err != nil {
		t.Fatal(err)
	}
	prof := creatorprofile.Empty("alice")
	prof.XProfile = &creatorprofile.XProfile{URL: "https://x.com/AliceDraws"}
	if err := creatorprofile.Persist(ctx, env.q, prof, now); err != nil {
		t.Fatal(err)
	}
	resp := env.do(t, http.MethodGet, "/api/v1/authors?type=regular&q=@alicedraws", "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET authors?type&q = %d, want 200", resp.StatusCode)
	}
	var authors []struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&authors); err != nil {
		t.Fatal(err)
	}
	if len(authors) != 1 || authors[0].ID != "alice" {
		t.Fatalf("作者 X handle 检索结果异常: %+v", authors)
	}
}

func assertHashBackfillProgressHTTP(t *testing.T, env *testEnv) {
	t.Helper()
	resp := env.do(t, http.MethodGet, "/api/v1/system/hash-backfill", "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /system/hash-backfill = %d, want 200", resp.StatusCode)
	}
	var out struct {
		TotalAssets   int64 `json:"totalAssets"`
		PendingAssets int64 `json:"pendingAssets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out.TotalAssets < 2 || out.PendingAssets < 2 {
		t.Fatalf("hash-backfill 统计异常: %+v", out)
	}
}
