package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// queryAssetID 按文件名查首个资产 id（测试造数后的取 id 辅助）。
func queryAssetID(t *testing.T, e *testEnv, fileName string) string {
	t.Helper()
	var id string
	if err := e.conn.QueryRow(`SELECT asset_id FROM assets WHERE file_name=? ORDER BY created_at LIMIT 1`, fileName).Scan(&id); err != nil {
		t.Fatalf("查资产 %s 失败: %v", fileName, err)
	}
	return id
}

// countEvents 统计事件表（kind 空串 = 全部）。
func countEvents(t *testing.T, e *testEnv, kind string) int {
	t.Helper()
	q := "SELECT COUNT(*) FROM view_events"
	args := []any{}
	if kind != "" {
		q += " WHERE kind = ?"
		args = append(args, kind)
	}
	var n int
	if err := e.conn.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("统计事件失败: %v", err)
	}
	return n
}

func TestRestoreRebuildsOnlyRetainedAssetDailyStats(t *testing.T) {
	e := newTestEnv(t)
	id := queryAssetID(t, e, "a.jpg")
	postViewEvent(t, e, id, gen.Open, "restore-history", e.clock.Now())
	resp := e.do(t, http.MethodDelete, "/api/v1/assets/"+id, "")
	closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	items := e.trashList(t)
	resp = e.do(t, http.MethodPost, "/api/v1/trash/"+*items[0].Id+"/restore", "")
	closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.StatusCode)
	}
	rows, err := e.q.SumDailyStatsBetween(t.Context(), db.SumDailyStatsBetweenParams{FromDay: "", ToDay: "9999-12-31"})
	if err != nil || len(rows) != 1 || rows[0].ViewCount != 1 {
		t.Fatalf("restore totals=%v err=%v", rows, err)
	}
	if countEvents(t, e, "open") != 1 {
		t.Fatal("restore changed history")
	}
}

func TestRestoreStatsFailureKeepsRetryIntent(t *testing.T) {
	e := newTestEnv(t)
	id := queryAssetID(t, e, "a.jpg")
	postViewEvent(t, e, id, gen.Open, "restore-retry", e.clock.Now())
	r := e.do(t, http.MethodDelete, "/api/v1/assets/"+id, "")
	closeBody(r)
	items := e.trashList(t)
	if _, err := e.conn.Exec(`CREATE TRIGGER fail_restore_stats BEFORE INSERT ON asset_daily_stats BEGIN SELECT RAISE(ABORT,'synthetic statistics failure'); END`); err != nil {
		t.Fatal(err)
	}
	r = e.do(t, http.MethodPost, "/api/v1/trash/"+*items[0].Id+"/restore", "")
	closeBody(r)
	if r.StatusCode != http.StatusInternalServerError {
		t.Fatal(r.StatusCode)
	}
	if _, err := e.q.GetAsset(t.Context(), id); err != sql.ErrNoRows {
		t.Fatalf("asset row should roll back: %v", err)
	}
	if len(e.trashList(t)) != 1 {
		t.Fatal("retry intent lost")
	}
	if _, err := e.conn.Exec(`DROP TRIGGER fail_restore_stats`); err != nil {
		t.Fatal(err)
	}
	r = e.do(t, http.MethodPost, "/api/v1/trash/"+*items[0].Id+"/restore", "")
	closeBody(r)
	if r.StatusCode != http.StatusOK {
		t.Fatal(r.StatusCode)
	}
	var views int
	if err := e.conn.QueryRow(`SELECT SUM(view_count) FROM asset_daily_stats WHERE asset_id=?`, id).Scan(&views); err != nil || views != 1 {
		t.Fatalf("retry views=%d err=%v", views, err)
	}
}

func TestRebuildDoesNotEraseConcurrentCommittedDelta(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	id := queryAssetID(t, e, "a.jpg")
	postViewEvent(t, e, id, gen.Open, "before", e.clock.Now())
	tx, err := e.conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	q := e.q.WithTx(tx)
	if err = q.InsertViewEvent(ctx, db.InsertViewEventParams{AssetID: id, Kind: "open", SessionID: "concurrent", StartedAt: store.FormatTimestamp(e.clock.Now())}); err != nil {
		t.Fatal(err)
	}
	if err = q.UpsertAssetDailyStats(ctx, db.UpsertAssetDailyStatsParams{AssetID: id, Day: store.FormatDay(e.clock.Now()), ViewCount: 1}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.s.RebuildAssetDailyStatsFromEvents(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for e.conn.Stats().InUse < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if e.conn.Stats().InUse < 2 {
		t.Fatal("rebuild did not obtain connection")
	}
	time.Sleep(100 * time.Millisecond)
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	var views int64
	if err = e.conn.QueryRow(`SELECT SUM(view_count) FROM asset_daily_stats WHERE asset_id=?`, id).Scan(&views); err != nil {
		t.Fatal(err)
	}
	if views != 2 {
		t.Fatalf("events=2 daily=%d", views)
	}
}

func TestThumbnailVersionsInvalidateOldRepresentations(t *testing.T) {
	e := newTestEnv(t)
	id := queryAssetID(t, e, "a.jpg")
	first := e.detail(t, id)
	fetch := func(url, tag string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, e.ts.URL+url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("If-None-Match", tag)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := fetch(*first.ThumbUrlMd, "")
	tag := r.Header.Get("ETag")
	closeBody(r)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	// 同版本缓存重生为不同字节，ETag 必须变化（探针无需 ffmpeg 改策略）。
	row, err := e.q.GetAsset(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	version := e.s.thumbs.RepresentationVersion(row.SizeBytes, row.Mtime)
	dst := e.s.thumbs.VersionedPath(id, e.s.thumbSize(gen.Md), version)
	if err = os.WriteFile(dst, []byte("synthetic-regenerated-thumbnail"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = fetch(*first.ThumbUrlMd, tag)
	nextTag := r.Header.Get("ETag")
	closeBody(r)
	if r.StatusCode != 200 || nextTag == tag {
		t.Fatal("regeneration returned stale validator")
	}
	// 修改原件且走正式扫描同款 upsert 后，新 URL/磁盘身份改变，旧 URL 不发新内容。
	at := parseStoreTime(row.Mtime).Add(time.Second)
	if err = os.Chtimes(filepath.Join(e.media, "a.jpg"), at, at); err != nil {
		t.Fatal(err)
	}
	if _, err = e.q.UpsertAsset(t.Context(), db.UpsertAssetParams{AssetID: id, LibraryID: e.libID, RelPath: row.RelPath, FileName: row.FileName, MediaType: row.MediaType, SizeBytes: row.SizeBytes, Mtime: store.FormatTimestamp(at), CreatedAt: row.CreatedAt, UpdatedAt: store.FormatTimestamp(at)}); err != nil {
		t.Fatal(err)
	}
	fresh := e.detail(t, id)
	if *fresh.ThumbUrlMd == *first.ThumbUrlMd {
		t.Fatal("replacement URL unchanged")
	}
	r = fetch(*first.ThumbUrlMd, nextTag)
	closeBody(r)
	if r.StatusCode != 410 || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("old version served new content")
	}
	r = fetch(*fresh.ThumbUrlMd, nextTag)
	closeBody(r)
	if r.StatusCode != 200 {
		t.Fatal(r.StatusCode)
	}
	legacyURL := strings.Split(*fresh.ThumbUrlMd, "&v=")[0]
	r = fetch(legacyURL, "")
	closeBody(r)
	if strings.Contains(r.Header.Get("Cache-Control"), "immutable") {
		t.Fatal("unversioned URL immutable")
	}
}
