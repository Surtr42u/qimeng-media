package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/aiauth"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/perceptualhash"
	"qimeng-media/server/internal/phashbackfill"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
	"qimeng-media/server/internal/sysmon"
)

func seedHTTPPerceptualHash(t *testing.T, env *testEnv, assetID string, dhash, phash uint64) {
	t.Helper()
	ctx := context.Background()
	row, err := env.q.GetAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("GetAsset(%s) 失败: %v", assetID, err)
	}
	rel := env.s.thumbs.StoredRelPath(row.AssetID, row.SizeBytes, row.Mtime)
	affected, err := store.UpsertAssetPerceptualHashIfMatch(ctx, env.conn, store.PerceptualHashUpsertParams{
		AssetID:      row.AssetID,
		LibraryID:    row.LibraryID,
		SizeBytes:    row.SizeBytes,
		Mtime:        row.Mtime,
		UpdatedAt:    row.UpdatedAt,
		ThumbRelPath: rel,
		DHash64:      perceptualhash.Uint64ToInt64(dhash),
		PHash64:      perceptualhash.Uint64ToInt64(phash),
		AlgoVersion:  perceptualhash.AlgoVersion,
		ComputedAt:   store.FormatTimestamp(time.Now()),
	})
	if err != nil || affected != 1 {
		t.Fatalf("写入测试感知哈希失败: affected=%d err=%v", affected, err)
	}
}

func TestHTTPSimilarDuplicatesCrossKindSubtitlesAndValidation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	jpgBig := makeJPG(t, t.TempDir(), 320, 240)
	jpgSmall := makeJPG(t, t.TempDir(), 160, 120)

	// 1) 常规库上传高分辨率图，COS 库上传低分辨率视觉相似图（不同 SHA-256）。
	r1 := env.uploadBytes(t, env.libID, "", "sim_main.jpg", jpgBig)
	defer func() { _ = r1.Body.Close() }()
	var a1 gen.AssetDetail
	if err := json.NewDecoder(r1.Body).Decode(&a1); err != nil {
		t.Fatal(err)
	}

	cosDir := filepath.Join(t.TempDir(), "cos")
	if err := os.MkdirAll(cosDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cosLibID := uuid.NewString()
	if _, err := env.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: cosLibID, Name: "cos", RootPath: cosDir, Kind: "cos",
		CreatedAt: store.FormatTimestamp(time.Now()),
	}); err != nil {
		t.Fatal(err)
	}
	r2 := env.uploadBytes(t, cosLibID, "CoserA/Work1", "sim_cos.jpg", jpgSmall)
	defer func() { _ = r2.Body.Close() }()
	var a2 gen.AssetDetail
	if err := json.NewDecoder(r2.Body).Decode(&a2); err != nil {
		t.Fatal(err)
	}
	if _, err := env.conn.ExecContext(ctx, `UPDATE assets SET width = 320, height = 240 WHERE asset_id = ?`, a1.Id.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := env.conn.ExecContext(ctx, `UPDATE assets SET width = 160, height = 120 WHERE asset_id = ?`, a2.Id.String()); err != nil {
		t.Fatal(err)
	}
	seedHTTPPerceptualHash(t, env, a1.Id.String(), 0x123456789abcdef0, 0x0fedcba987654321)
	seedHTTPPerceptualHash(t, env, a2.Id.String(), 0x123456789abcdef3, 0x0fedcba987654325) // d=2, p=1

	// 2) 视频相似对 + D-19 外挂字幕目录（<父>/5  字幕/<库名>/...）。
	now := store.FormatTimestamp(time.Now())
	v1ID := uuid.NewString()
	v2ID := uuid.NewString()
	for _, item := range []struct {
		id   string
		name string
		size int64
	}{
		{v1ID, "clip1.mp4", 9000},
		{v2ID, "clip2.mp4", 5000},
	} {
		if _, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID: item.id, LibraryID: env.libID, RelPath: item.name, FileName: item.name,
			MediaType: "video", SizeBytes: item.size, Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seedHTTPPerceptualHash(t, env, v1ID, 0xaaaa111122223333, 0xbbbb444455556666)
	seedHTTPPerceptualHash(t, env, v2ID, 0xaaaa111122223332, 0xbbbb444455556667) // d=1, p=1

	subDir, err := subtitle.Dir(env.media, filepath.Join(env.media, "clip1.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "clip1.zh.srt"), []byte("1\n00:00:00,000 --> 00:00:01,000\nhi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 3) GET /api/v1/duplicates/similar 校验响应结构、thumbUrl、跨 kind 标记、字幕摘要与 progress。
	req, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/duplicates/similar?limit=30&maxDhashDistance=8&maxPhashDistance=10", nil)
	req.Header.Set("Authorization", "Bearer "+env.token)
	resp := env.doRaw(t, req)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /duplicates/similar 状态码 = %d, want 200", resp.StatusCode)
	}
	var list gen.SimilarDuplicateGroupList
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatalf("解码 SimilarDuplicateGroupList 失败: %v", err)
	}
	if list.TotalGroups != 2 || len(list.Groups) != 2 || list.Truncated || list.Progress.AlgoVersion != perceptualhash.AlgoVersion {
		t.Fatalf("相似聚类响应汇总异常: %+v", list)
	}
	if list.Groups[0].RecommendedKeepAssetId != v1ID || list.Groups[0].Items[0].SubtitleCount != 1 {
		t.Fatalf("视频相似组推荐或字幕异常: %+v", list.Groups[0])
	}
	imgGroup := list.Groups[1]
	if !imgGroup.CrossKind || imgGroup.RecommendedKeepAssetId != a1.Id.String() || len(imgGroup.Items) != 2 {
		t.Fatalf("跨 kind 图片相似组异常: %+v", imgGroup)
	}
	if !strings.Contains(imgGroup.Items[0].ThumbUrl, "/media/thumb/") ||
		!strings.Contains(imgGroup.Items[0].ThumbUrl, "&v=") ||
		strings.Contains(imgGroup.Items[0].ThumbUrl, "size=") {
		t.Fatalf("thumbUrl 未复用 v5 单档签名构造: %q", imgGroup.Items[0].ThumbUrl)
	}
	if imgGroup.Items[0].DhashDistance != 0 || imgGroup.Items[1].DhashDistance != 2 || imgGroup.Items[1].PhashDistance != 1 {
		t.Fatalf("相似距离字段异常: %+v", imgGroup.Items)
	}

	// 4) 参数边界校验（400 INVALID_PARAM）。
	badQueries := []string{
		"limit=0",
		"limit=101",
		"offset=-1",
		"maxDhashDistance=-1",
		"maxDhashDistance=21",
		"maxPhashDistance=-1",
		"maxPhashDistance=21",
	}
	for _, qs := range badQueries {
		badReq, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/duplicates/similar?"+qs, nil)
		badReq.Header.Set("Authorization", "Bearer "+env.token)
		badResp := env.doRaw(t, badReq)
		_ = badResp.Body.Close()
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("非法查询 %q 期望 400，得到 %d", qs, badResp.StatusCode)
		}
	}

	// 5) GET /api/v1/system/phash-backfill 校验实时进度。
	pReq, _ := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/system/phash-backfill", nil)
	pReq.Header.Set("Authorization", "Bearer "+env.token)
	pResp := env.doRaw(t, pReq)
	defer func() { _ = pResp.Body.Close() }()
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /system/phash-backfill 状态码 = %d, want 200", pResp.StatusCode)
	}
	var prog gen.PerceptualHashProgress
	if err := json.NewDecoder(pResp.Body).Decode(&prog); err != nil {
		t.Fatal(err)
	}
	if prog.HashedAssets != 4 || prog.AlgoVersion != perceptualhash.AlgoVersion {
		t.Fatalf("phash-backfill 进度不符: %+v", prog)
	}
}

func TestHTTPSystemStatusIncludesPhashBackfillAndAIReadScope(t *testing.T) {
	// 1) /api/v1/system/status 应附带可选 phashBackfill 字段。
	ts, token := newSystemEnv(t, func(context.Context) (sysmon.SystemStatus, error) {
		return fakeSystemStatus(), nil
	}, nil)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/status", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /system/status 状态码 = %d, want 200", resp.StatusCode)
	}
	var statusBody struct {
		PhashBackfill *gen.PerceptualHashProgress `json:"phashBackfill"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&statusBody); err != nil {
		t.Fatal(err)
	}
	if statusBody.PhashBackfill == nil || statusBody.PhashBackfill.AlgoVersion != perceptualhash.AlgoVersion {
		t.Fatalf("SystemStatus.phashBackfill 缺失或版本不符: %+v", statusBody.PhashBackfill)
	}

	// 2) AI 客户端仅持 read scope：允许 GET /duplicates/similar 与 GET /system/phash-backfill，
	// 拒绝 GET /system/status 与 POST /duplicates/merge。
	aiEnv := newAIHTTPEnv(t)
	_, readToken := aiEnv.createClient(t, "ai-reader", []aiauth.Scope{aiauth.ScopeRead}, nil)

	if code, body := aiEnv.request(t, http.MethodGet, "/api/v1/duplicates/similar", readToken, nil, "", nil); code != http.StatusOK {
		t.Fatalf("AI read 读 /duplicates/similar 期望 200，得到 %d: %s", code, body)
	}
	if code, body := aiEnv.request(t, http.MethodGet, "/api/v1/system/phash-backfill", readToken, nil, "", nil); code != http.StatusOK {
		t.Fatalf("AI read 读 /system/phash-backfill 期望 200，得到 %d: %s", code, body)
	}
	if code, body := aiEnv.request(t, http.MethodGet, "/api/v1/system/status", readToken, nil, "", nil); code != http.StatusForbidden {
		t.Fatalf("AI read 读 /system/status 期望 403，得到 %d: %s", code, body)
	}
	if code, body := aiEnv.request(t, http.MethodPost, "/api/v1/duplicates/merge", readToken,
		strings.NewReader(`{"keepAssetId":"a","mergeAssetIds":["b"]}`), "application/json", nil); code != http.StatusForbidden {
		t.Fatalf("AI read 调 POST /duplicates/merge 期望 403，得到 %d: %s", code, body)
	}
}

func fetchPhashProgress(t *testing.T, env *testEnv) gen.PerceptualHashProgress {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, env.ts.URL+"/api/v1/system/phash-backfill", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+env.token)
	resp := env.doRaw(t, req)
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /system/phash-backfill 状态码 = %d, want 200", resp.StatusCode)
	}
	var prog gen.PerceptualHashProgress
	if err := json.NewDecoder(resp.Body).Decode(&prog); err != nil {
		t.Fatalf("解码 PerceptualHashProgress 失败: %v", err)
	}
	return prog
}

func TestMediaThumbNotifyOnlyOnLazyGeneration(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// 确认测试图首次请求前磁盘尚无缓存缩略图（newTestEnv 不会启动后台预热）。
	targetID := testFiles[0].id
	row, err := env.q.GetAsset(ctx, targetID)
	if err != nil {
		t.Fatalf("GetAsset(%s) 失败: %v", targetID, err)
	}
	version := env.s.thumbs.RepresentationVersion(row.SizeBytes, row.Mtime)
	thumbPath := env.s.thumbs.VersionedPath(row.AssetID, env.s.thumbs.CanonicalSize(), version)
	if _, statErr := os.Stat(thumbPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("首次请求前缩略图不应已落盘: path=%s err=%v", thumbPath, statErr)
	}

	env.s.phashBackfill = phashbackfill.New(phashbackfill.Options{
		Conn:             env.conn,
		DataDir:          env.dataDir,
		Thumbs:           env.s.thumbs,
		ProgressCacheTTL: time.Minute,
		Now:              env.clock.Now,
	})

	// 1) 预热 1 分钟进度缓存（初始 3 条资产，均无缓存缩略图）。
	if p0 := fetchPhashProgress(t, env); p0.TotalAssets != 3 || p0.MissingThumbAssets != 3 {
		t.Fatalf("基线进度异常: %+v", p0)
	}

	// 2) 直接插入第 4 条资产：TTL 内应命中旧进度缓存（仍返回 3）。
	now := store.FormatTimestamp(env.clock.Now())
	if _, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: uuid.NewString(), LibraryID: env.libID, RelPath: "extra_before_miss.jpg", FileName: "extra_before_miss.jpg",
		MediaType: "image", SizeBytes: 1024, Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if pCached := fetchPhashProgress(t, env); pCached.TotalAssets != 3 {
		t.Fatalf("TTL 内进度缓存应保持 3，实际 %d", pCached.TotalAssets)
	}

	// 3) 首次请求缩略图（未命中磁盘缓存 → 懒生成）：须调用 Notify() 失效进度缓存并立刻观测到 4 条资产。
	detail := env.detail(t, targetID)
	if detail.ThumbUrl == nil || *detail.ThumbUrl == "" {
		t.Fatalf("资产详情缺少 thumbUrl: %+v", detail)
	}
	resp1, err := http.Get(env.ts.URL + *detail.ThumbUrl)
	if err != nil {
		t.Fatalf("首次请求缩略图失败: %v", err)
	}
	_ = readAll(t, resp1)
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("首次请求缩略图期望 200，得到 %d", resp1.StatusCode)
	}
	if _, statErr := os.Stat(thumbPath); statErr != nil {
		t.Fatalf("懒生成后缩略图应已落盘: %v", statErr)
	}
	if pAfterMiss := fetchPhashProgress(t, env); pAfterMiss.TotalAssets != 4 || pAfterMiss.MissingThumbAssets != 3 {
		t.Fatalf("首次懒生成后应触发 Notify 失效进度缓存并观测到 total=4, missingThumb=3，实际 %+v", pAfterMiss)
	}

	// 4) 再插入第 5 条资产并二次请求同一已缓存缩略图：不应调用 Notify()，进度缓存保持 4 不被击穿。
	if _, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: uuid.NewString(), LibraryID: env.libID, RelPath: "extra_before_hit.jpg", FileName: "extra_before_hit.jpg",
		MediaType: "image", SizeBytes: 2048, Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	resp2, err := http.Get(env.ts.URL + *detail.ThumbUrl)
	if err != nil {
		t.Fatalf("二次请求已缓存缩略图失败: %v", err)
	}
	_ = readAll(t, resp2)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("二次请求已缓存缩略图期望 200，得到 %d", resp2.StatusCode)
	}
	if pAfterHit := fetchPhashProgress(t, env); pAfterHit.TotalAssets != 4 {
		t.Fatalf("已缓存缩略图命中不应触发 Notify 击穿进度缓存，期望 4，实际 %d", pAfterHit.TotalAssets)
	}

	// 5) 拨动时钟越过 ProgressCacheTTL 后重新查库，验证第 5 条资产确实已落库。
	env.clock.advance(2 * time.Minute)
	if pExpired := fetchPhashProgress(t, env); pExpired.TotalAssets != 5 {
		t.Fatalf("进度缓存过期后应观测到 5 条资产，实际 %d", pExpired.TotalAssets)
	}
}
