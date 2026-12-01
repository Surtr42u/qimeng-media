package store

import (
	"context"
	"testing"
	"time"
)

func TestFileIntentsCRUDAndTxDelete(t *testing.T) {
	conn, _ := openTestDB(t)
	ctx := context.Background()
	now := FormatTimestamp(time.Now())

	n, err := CountFileIntents(ctx, conn)
	if err != nil || n != 0 {
		t.Fatalf("初始 file_intents 应为空: n=%d err=%v", n, err)
	}

	intent := FileIntent{
		IntentID:    "intent-1",
		Kind:        FileIntentMove,
		LibraryID:   "lib-1",
		AssetID:     "asset-1",
		SourcePath:  "dir/old.png",
		TargetPath:  "dir/new.png",
		StagingPath: "dir/.qm-tmp.tmp",
		PayloadJSON: `{"move":true}`,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := CreateFileIntent(ctx, conn, intent); err != nil {
		t.Fatalf("CreateFileIntent 失败: %v", err)
	}

	got, err := GetFileIntent(ctx, conn, "intent-1")
	if err != nil {
		t.Fatalf("GetFileIntent 失败: %v", err)
	}
	if got != intent {
		t.Fatalf("回读意图不符: got=%+v want=%+v", got, intent)
	}

	list, err := ListFileIntents(ctx, conn)
	if err != nil || len(list) != 1 || list[0].IntentID != "intent-1" {
		t.Fatalf("ListFileIntents 异常: list=%+v err=%v", list, err)
	}

	// 同事务删除：回滚保留，提交清除。
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteFileIntent(ctx, tx, "intent-1"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, err := CountFileIntents(ctx, conn); err != nil || n != 1 {
		t.Fatalf("事务回滚后意图应保留: n=%d err=%v", n, err)
	}

	tx2, err := conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := DeleteFileIntent(ctx, tx2, "intent-1"); err != nil {
		t.Fatal(err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatal(err)
	}
	if n, err := CountFileIntents(ctx, conn); err != nil || n != 0 {
		t.Fatalf("事务提交后意图应清空: n=%d err=%v", n, err)
	}
}
