package eventstats

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func openRecordTestDB(t *testing.T) (*sql.DB, *db.Queries, string) {
	t.Helper()
	dir := t.TempDir()
	conn, err := store.Open(filepath.Join(dir, "eventstats.db"))
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("Migrate 失败: %v", err)
	}
	q := db.New(conn)
	now := store.FormatTimestamp(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC))
	lib, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: "lib-1", Name: "常规库", RootPath: filepath.Join(dir, "media"),
		Kind: "normal", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	return conn, q, lib.ID
}

func seedRecordAsset(t *testing.T, q *db.Queries, libID, assetID, relPath, fileName string) {
	t.Helper()
	now := store.FormatTimestamp(time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC))
	if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{
		AssetID: assetID, LibraryID: libID, RelPath: relPath, FileName: fileName,
		MediaType: "image", SizeBytes: 128, Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertAsset(%s) 失败: %v", assetID, err)
	}
}

func queryDailyStatsRow(t *testing.T, conn *sql.DB, assetID, day string) (views, plays, seconds int64, found bool) {
	t.Helper()
	err := conn.QueryRowContext(context.Background(),
		`SELECT view_count, play_count, browse_seconds FROM asset_daily_stats WHERE asset_id = ? AND day = ?`,
		assetID, day,
	).Scan(&views, &plays, &seconds)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, 0, false
	}
	if err != nil {
		t.Fatalf("查询 asset_daily_stats 失败: %v", err)
	}
	return views, plays, seconds, true
}

func TestRecordViewEvent_DedupAndIdempotency(t *testing.T) {
	ctx := context.Background()
	conn, q, libID := openRecordTestDB(t)
	seedRecordAsset(t, q, libID, "asset-1", "a.jpg", "a.jpg")

	startedAt := time.Date(2026, 12, 11, 10, 0, 0, 0, time.Local)
	day := store.FormatDay(startedAt)

	// 1. open 首次记入 +1；当日同会话再次 open 去重不重复计数。
	res, err := RecordViewEvent(ctx, conn, q, ViewEventInput{
		AssetID: "asset-1", Kind: ViewKindOpen, SessionID: "sess-1", StartedAt: startedAt,
	})
	if err != nil || res.Outcome != OutcomeOk || res.LocalAssetID != "asset-1" {
		t.Fatalf("首次 open 失败: res=%+v err=%v", res, err)
	}
	res, err = RecordViewEvent(ctx, conn, q, ViewEventInput{
		AssetID: "asset-1", Kind: ViewKindOpen, SessionID: "sess-1", StartedAt: startedAt.Add(time.Minute),
	})
	if err != nil || res.Outcome != OutcomeOk {
		t.Fatalf("重复 open 失败: res=%+v err=%v", res, err)
	}

	// 2. dwell 不受会话去重影响，但受 clientEventID 幂等保护。
	sec12 := int64(12)
	sec8 := int64(8)
	for range 2 {
		res, err = RecordViewEvent(ctx, conn, q, ViewEventInput{
			AssetID: "asset-1", Kind: ViewKindDwell, SessionID: "sess-1",
			StartedAt: startedAt, Seconds: &sec12, ClientEventID: "evt-dwell-1",
		})
		if err != nil || res.Outcome != OutcomeOk {
			t.Fatalf("幂等 dwell 失败: res=%+v err=%v", res, err)
		}
	}
	res, err = RecordViewEvent(ctx, conn, q, ViewEventInput{
		AssetID: "asset-1", Kind: ViewKindDwell, SessionID: "sess-1",
		StartedAt: startedAt, Seconds: &sec8,
	})
	if err != nil || res.Outcome != OutcomeOk {
		t.Fatalf("无幂等键 dwell 失败: res=%+v err=%v", res, err)
	}

	// 3. play 正常累加 +1。
	res, err = RecordViewEvent(ctx, conn, q, ViewEventInput{
		AssetID: "asset-1", Kind: ViewKindPlay, SessionID: "sess-2", StartedAt: startedAt,
	})
	if err != nil || res.Outcome != OutcomeOk {
		t.Fatalf("play 失败: res=%+v err=%v", res, err)
	}

	views, plays, secs, found := queryDailyStatsRow(t, conn, "asset-1", day)
	if !found || views != 1 || plays != 1 || secs != 20 {
		t.Fatalf("日统计不符: found=%v views=%d plays=%d secs=%d", found, views, plays, secs)
	}
}

func TestRecordViewEvent_RemapAndOrphanUnmatched(t *testing.T) {
	ctx := context.Background()
	conn, q, libID := openRecordTestDB(t)
	seedRecordAsset(t, q, libID, "local-unique", "dir/unique.jpg", "unique.jpg")
	seedRecordAsset(t, q, libID, "local-dup-a", "dirA/dup.jpg", "dup.jpg")
	seedRecordAsset(t, q, libID, "local-dup-b", "dirB/dup.jpg", "dup.jpg")

	startedAt := time.Date(2026, 12, 11, 14, 0, 0, 0, time.Local)
	day := store.FormatDay(startedAt)

	// 1. 唯一文件名重映射 → OutcomeRemapped。
	res, err := RecordViewEvent(ctx, conn, q, ViewEventInput{
		AssetID: "remote-1", Kind: ViewKindOpen, SessionID: "sess-1",
		StartedAt: startedAt, FileName: "unique.jpg",
	})
	if err != nil || res.Outcome != OutcomeRemapped || res.LocalAssetID != "local-unique" {
		t.Fatalf("唯一重映射不符: res=%+v err=%v", res, err)
	}
	if views, _, _, found := queryDailyStatsRow(t, conn, "local-unique", day); !found || views != 1 {
		t.Fatalf("重映射资产日统计未累加: found=%v views=%d", found, views)
	}

	// 2. 同名多命中无 relPath → 歧义不猜 → 孤儿事件入库 + OutcomeUnmatched。
	res, err = RecordViewEvent(ctx, conn, q, ViewEventInput{
		AssetID: "remote-ambiguous", Kind: ViewKindOpen, SessionID: "sess-2",
		StartedAt: startedAt, FileName: "dup.jpg",
	})
	if err != nil || res.Outcome != OutcomeUnmatched || res.LocalAssetID != "remote-ambiguous" {
		t.Fatalf("歧义事件不符: res=%+v err=%v", res, err)
	}
	events, err := q.ListAssetViewEvents(ctx, "remote-ambiguous")
	if err != nil || len(events) != 1 {
		t.Fatalf("孤儿事件未写入事件流: len=%d err=%v", len(events), err)
	}
	if _, _, _, found := queryDailyStatsRow(t, conn, "remote-ambiguous", day); found {
		t.Fatalf("孤儿事件不应写入 asset_daily_stats")
	}

	// 3. 同名多命中 + 精确 relPath 消歧 → OutcomeRemapped。
	res, err = RecordViewEvent(ctx, conn, q, ViewEventInput{
		AssetID: "remote-disamb", Kind: ViewKindOpen, SessionID: "sess-3",
		StartedAt: startedAt, FileName: "dup.jpg", RelPath: "dirB/dup.jpg",
	})
	if err != nil || res.Outcome != OutcomeRemapped || res.LocalAssetID != "local-dup-b" {
		t.Fatalf("relPath 消歧重映射不符: res=%+v err=%v", res, err)
	}
	if views, _, _, found := queryDailyStatsRow(t, conn, "local-dup-b", day); !found || views != 1 {
		t.Fatalf("消歧目标资产日统计未累加: found=%v views=%d", found, views)
	}
}
