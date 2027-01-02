package recommendfeed

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func openShownTestDB(t *testing.T) (*sql.DB, *db.Queries) {
	t.Helper()
	dir := t.TempDir()
	conn, err := store.Open(filepath.Join(dir, "shown.db"))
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
		ID: "lib-rec", Name: "常规库", RootPath: filepath.Join(dir, "media"),
		Kind: "normal", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	for _, id := range []string{"asset-1", "asset-2"} {
		if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{
			AssetID: id, LibraryID: lib.ID, RelPath: id + ".jpg", FileName: id + ".jpg",
			MediaType: "image", SizeBytes: 64, Mtime: now, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("UpsertAsset(%s) 失败: %v", id, err)
		}
	}
	return conn, q
}

func queryDailyShownCount(t *testing.T, conn *sql.DB, assetID, day string) int64 {
	t.Helper()
	var count int64
	err := conn.QueryRowContext(context.Background(),
		`SELECT count FROM daily_shown WHERE asset_id = ? AND day = ?`,
		assetID, day,
	).Scan(&count)
	if errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	if err != nil {
		t.Fatalf("查询 daily_shown 失败: %v", err)
	}
	return count
}

func TestRecordDailyShown_BatchAndAtomicRollback(t *testing.T) {
	ctx := context.Background()
	conn, q := openShownTestDB(t)
	discardLogger := slog.New(slog.NewTextHandler(io.Discard, nil))
	day := "2026-12-11"

	// 1. 空列表直接跳过，不触碰数据库。
	RecordDailyShown(ctx, nil, nil, discardLogger, nil, day)

	// 2. 正常批量累加：首次均为 1，重复调用再次 +1。
	RecordDailyShown(ctx, conn, q, discardLogger, []string{"asset-1", "asset-2"}, day)
	RecordDailyShown(ctx, conn, q, discardLogger, []string{"asset-1"}, day)
	if got := queryDailyShownCount(t, conn, "asset-1", day); got != 2 {
		t.Fatalf("asset-1 展示计数不符: got=%d want=2", got)
	}
	if got := queryDailyShownCount(t, conn, "asset-2", day); got != 1 {
		t.Fatalf("asset-2 展示计数不符: got=%d want=1", got)
	}

	// 3. 事务中途外键失败（不存在资产）应整批回滚，已写入的前序资产计数不增加。
	RecordDailyShown(ctx, conn, q, discardLogger, []string{"asset-2", "non-existent-asset"}, day)
	if got := queryDailyShownCount(t, conn, "asset-2", day); got != 1 {
		t.Fatalf("失败批次未整体回滚: asset-2 got=%d want=1", got)
	}
}

func TestDailyShownWriter_CoalesceFlushAndClose(t *testing.T) {
	conn, _ := openShownTestDB(t)
	discardLogger := slog.New(slog.NewTextHandler(io.Discard, nil))
	day := "2026-12-12"

	w := NewDailyShownWriter(conn, discardLogger)
	// 连续合并入队（含并发已删资产 ID）：有效资产必须正常累加，不被过期 ID 拖累。
	w.Enqueue([]string{"asset-1", "asset-2"}, day)
	w.Enqueue([]string{"asset-1", "non-existent-asset"}, day)
	w.Flush()

	if got := queryDailyShownCount(t, conn, "asset-1", day); got != 2 {
		t.Fatalf("asset-1 合并计数不符: got=%d want=2", got)
	}
	if got := queryDailyShownCount(t, conn, "asset-2", day); got != 1 {
		t.Fatalf("asset-2 合并计数不符: got=%d want=1", got)
	}

	// Close 必须排空剩余缓冲且幂等，关闭后新入队被安全忽略。
	w.Enqueue([]string{"asset-2"}, day)
	w.Close()
	w.Close()
	w.Enqueue([]string{"asset-1"}, day)

	if got := queryDailyShownCount(t, conn, "asset-1", day); got != 2 {
		t.Fatalf("Close 后不应继续写入: asset-1 got=%d want=2", got)
	}
	if got := queryDailyShownCount(t, conn, "asset-2", day); got != 2 {
		t.Fatalf("Close 未排空待写计数: asset-2 got=%d want=2", got)
	}
}
