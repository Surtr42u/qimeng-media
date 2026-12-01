package mediawrite

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func assertZeroFileIntents(t *testing.T, svc *Service, label string) {
	t.Helper()
	n, err := store.CountFileIntents(context.Background(), svc.conn)
	if err != nil {
		t.Fatalf("%s: CountFileIntents 失败: %v", label, err)
	}
	if n != 0 {
		t.Fatalf("%s: 成功操作后 file_intents 必须为空表, got %d", label, n)
	}
}

// TestNormalOperationsLeaveFileIntentsEmpty 覆盖 D-10 常态空表不变式：
// 直传、分片完成、改名移动、本机入库与回收站进出成功后 file_intents 均为 0 条。
func TestNormalOperationsLeaveFileIntentsEmpty(t *testing.T) {
	svc, libID, media, sources := ingestLocalFixture(t, nil)
	ctx := context.Background()
	body := makeLargePNG(t)

	// 1) 直传
	a1, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "direct.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatalf("Direct 失败: %v", err)
	}
	assertZeroFileIntents(t, svc, "Direct")

	// 2) 分片完成
	snap, err := svc.CreateUploadSession(ctx, SessionUpload{
		LibraryID: libID, Filename: "chunked.png", Size: int64(len(body)),
	})
	if err != nil {
		t.Fatalf("CreateUploadSession 失败: %v", err)
	}
	if _, err := svc.uploads.Append(snap.ID, 0, bytes.NewReader(body)); err != nil {
		t.Fatalf("Append 失败: %v", err)
	}
	if _, err := svc.CompleteUploadSession(ctx, snap.ID); err != nil {
		t.Fatalf("CompleteUploadSession 失败: %v", err)
	}
	assertZeroFileIntents(t, svc, "CompleteUploadSession")

	// 3) 移动/改名（含仅大小写改名）
	upper := "DIRECT.png"
	if err := svc.MoveAsset(ctx, a1.AssetID, MoveRequest{NewName: &upper}); err != nil {
		t.Fatalf("仅大小写 MoveAsset 失败: %v", err)
	}
	assertZeroFileIntents(t, svc, "MoveAsset(case-only)")
	entries, err := os.ReadDir(media)
	if err != nil {
		t.Fatal(err)
	}
	foundUpper := false
	for _, e := range entries {
		if e.Name() == "DIRECT.png" {
			foundUpper = true
		}
	}
	if !foundUpper {
		t.Fatalf("仅大小写 MoveAsset 后磁盘目录项应精确存在 DIRECT.png")
	}
	movedAsset, err := svc.q.GetAsset(ctx, a1.AssetID)
	if err != nil || movedAsset.RelPath != "DIRECT.png" || movedAsset.FileName != "DIRECT.png" {
		t.Fatalf("DB 路径未同步更新为 DIRECT.png: %+v err=%v", movedAsset, err)
	}

	// 4) 本机直接入库
	src := filepath.Join(sources, "local.png")
	writePNG(t, src, 2)
	if _, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: src, FileName: "local.png", Move: true,
	}); err != nil {
		t.Fatalf("IngestLocal 失败: %v", err)
	}
	assertZeroFileIntents(t, svc, "IngestLocal")

	// 5) 移入回收站 + 恢复（不写 file_intents，零双状态源）
	if err := svc.MoveToTrash(ctx, a1.AssetID); err != nil {
		t.Fatalf("MoveToTrash 失败: %v", err)
	}
	assertZeroFileIntents(t, svc, "MoveToTrash")
	trashEntries, err := svc.ListTrash()
	if err != nil || len(trashEntries) != 1 {
		t.Fatalf("回收站应有 1 条记录: len=%d err=%v", len(trashEntries), err)
	}
	if err := svc.RestoreTrash(ctx, trashEntries[0].ID); err != nil {
		t.Fatalf("RestoreTrash 失败: %v", err)
	}
	assertZeroFileIntents(t, svc, "RestoreTrash")
}

// TestRecoverFileIntentsUploadPublish 覆盖发布意图崩溃恢复：
// ① 残留暂存清理；② 已落盘且已入库幂等删意图；③ 已落盘未入库绝不删原件。
func TestRecoverFileIntentsUploadPublish(t *testing.T) {
	svc, libID, media, body := uploadFixture(t)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	// ① 目标未落盘 + 暂存残留 → 清理暂存并删意图。
	stagingRel := ".qm-upload-orphan.tmp"
	if err := os.WriteFile(filepath.Join(media, stagingRel), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "pub-staging", Kind: store.FileIntentUploadPublish, LibraryID: libID,
		TargetPath: "uncommitted.png", StagingPath: stagingRel, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// ② 目标已落盘且 DB 已有记录 → 幂等删意图，保留原件。
	committed, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "done.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "pub-committed", Kind: store.FileIntentUploadPublish, LibraryID: libID,
		TargetPath: committed.RelPath, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// ③ 目标已落盘但 DB 尚未提交 → 绝不删已落盘原件，清理独立暂存并收敛意图。
	if err := os.WriteFile(filepath.Join(media, "placed-no-db.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "pub-placed-nodb", Kind: store.FileIntentUploadPublish, LibraryID: libID,
		TargetPath: "placed-no-db.png", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	report, err := svc.RecoverFileIntents(ctx)
	if err != nil {
		t.Fatalf("RecoverFileIntents 失败: %v", err)
	}
	if report.Total != 3 || report.CleanedStaging != 1 || report.Resolved != 2 || report.Skipped != 0 {
		t.Fatalf("恢复统计不符: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(media, stagingRel)); !os.IsNotExist(err) {
		t.Fatalf("残留暂存文件应被清理: %v", err)
	}
	if _, err := os.Stat(filepath.Join(media, committed.RelPath)); err != nil {
		t.Fatalf("已提交原件不应被删: %v", err)
	}
	if _, err := os.Stat(filepath.Join(media, "placed-no-db.png")); err != nil {
		t.Fatalf("已落盘未入库原件绝不能被删: %v", err)
	}
	assertZeroFileIntents(t, svc, "RecoverFileIntents(upload_publish)")
}

// TestRecoverFileIntentsMoveAndIngestLocal 覆盖半途崩溃恢复：
// - move 已搬盘但 DB 仍在旧路径 → 回滚回原位；
// - ingest_local 已搬盘但 DB 无行 → 自动补齐索引并删意图，不丢原件。
func TestRecoverFileIntentsMoveAndIngestLocal(t *testing.T) {
	svc, libID, media, _ := ingestLocalFixture(t, nil)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())
	body := makeLargePNG(t)

	// 1) 构造 move 半途崩溃态：DB 记在 old.png，磁盘上文件已被移到 new.png。
	if err := os.WriteFile(filepath.Join(media, "new.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "move-crash-1", LibraryID: libID, RelPath: "old.png", FileName: "old.png",
		MediaType: "image", SizeBytes: int64(len(body)), Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "move-intent-1", Kind: store.FileIntentMove, LibraryID: libID,
		AssetID: "move-crash-1", SourcePath: "old.png", TargetPath: "new.png",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// 2) 构造 ingest_local 半途崩溃态：文件已落盘到库内 landed.png，DB 无资产行。
	if err := os.WriteFile(filepath.Join(media, "landed.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "ingest-intent-1", Kind: store.FileIntentIngestLocal, LibraryID: libID,
		TargetPath: "landed.png", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	report, err := svc.RecoverFileIntents(ctx)
	if err != nil {
		t.Fatalf("RecoverFileIntents 失败: %v", err)
	}
	if report.Total != 2 || report.RolledBack != 1 || report.Resolved != 1 || report.Skipped != 0 {
		t.Fatalf("恢复统计不符: %+v", report)
	}
	// 验证 move 已安全回滚到 old.png 且内容完好。
	if got, err := os.ReadFile(filepath.Join(media, "old.png")); err != nil || !bytes.Equal(got, body) {
		t.Fatalf("move 恢复后原件应回到 old.png: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(media, "new.png")); !os.IsNotExist(err) {
		t.Fatalf("move 回滚后 new.png 应已移回: %v", err)
	}
	// 验证 ingest_local 已补齐 DB 资产行且磁盘原件完好。
	landed, err := svc.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: libID, RelPath: "landed.png"})
	if err != nil || landed.SizeBytes != int64(len(body)) {
		t.Fatalf("ingest_local 恢复后应补齐资产行: %+v err=%v", landed, err)
	}
	assertZeroFileIntents(t, svc, "RecoverFileIntents(move+ingest_local)")
}

// TestRecoverFileIntentsGuardsEscapeAndSymlink 覆盖越界与符号链接拦截：
// 绝不删库外文件或符号链接指向的原件。
func TestRecoverFileIntentsGuardsEscapeAndSymlink(t *testing.T) {
	svc, libID, media, body := uploadFixture(t)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	outside := filepath.Join(t.TempDir(), "keep.png")
	if err := os.WriteFile(outside, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "escape-1", Kind: store.FileIntentUploadPublish, LibraryID: libID,
		TargetPath: "../escape.png", StagingPath: "../keep.png", CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	wantSkipped := 1
	realFile := filepath.Join(media, "victim.png")
	if err := os.WriteFile(realFile, body, 0o600); err != nil {
		t.Fatal(err)
	}
	linkStaging := filepath.Join(media, ".qm-upload-link.tmp")
	if err := os.Symlink(realFile, linkStaging); err == nil {
		wantSkipped = 2
		if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
			IntentID: "symlink-1", Kind: store.FileIntentUploadPublish, LibraryID: libID,
			TargetPath: "never.png", StagingPath: ".qm-upload-link.tmp", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	} else if runtime.GOOS != "windows" {
		t.Fatalf("创建符号链接失败: %v", err)
	}

	report, err := svc.RecoverFileIntents(ctx)
	if err != nil {
		t.Fatalf("RecoverFileIntents 失败: %v", err)
	}
	if report.Skipped != wantSkipped {
		t.Fatalf("非法/符号链接意图应安全跳过: report=%+v wantSkipped=%d", report, wantSkipped)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("库外文件绝不能被删: %v", err)
	}
	if _, err := os.Stat(realFile); err != nil {
		t.Fatalf("符号链接指向的原件绝不能被删: %v", err)
	}
}
