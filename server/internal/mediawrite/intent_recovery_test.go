package mediawrite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

// TestMoveFailureAndDBRollbackClearIntentWithoutDeadlock 覆盖 P1-1 回归：
// 改名失败与 DB 事务失败回滚路径均不得与 SQLite IMMEDIATE 写锁自死锁，且 file_intents 归零。
func TestMoveFailureAndDBRollbackClearIntentWithoutDeadlock(t *testing.T) {
	svc, libID, media, body := uploadFixture(t)
	ctx := context.Background()

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "orig.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1) renameFile 失败：立即清理意图，不触发 5s SQLITE_BUSY。
	origRename := svc.renameFile
	svc.renameFile = func(*os.Root, string, string) error { return errors.New("simulated rename failure") }
	newName := "renamed.png"
	start := time.Now()
	if err := svc.MoveAsset(ctx, asset.AssetID, MoveRequest{NewName: &newName}); err == nil {
		t.Fatal("预期 rename 失败")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("改名失败发生疑似 SQLite 自死锁: elapsed=%v", elapsed)
	}
	assertZeroFileIntents(t, svc, "MoveAsset(rename-fail)")
	svc.renameFile = origRename

	// 2) DB 更新失败触发文件回滚：先 Rollback 释放写锁再清理意图，文件回到原位且不卡死。
	if _, err := svc.conn.Exec(`CREATE TRIGGER synthetic_move_fail BEFORE UPDATE ON assets BEGIN SELECT RAISE(ABORT, 'synthetic move db fail'); END`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = svc.conn.Exec(`DROP TRIGGER IF EXISTS synthetic_move_fail`) })

	start = time.Now()
	if err := svc.MoveAsset(ctx, asset.AssetID, MoveRequest{NewName: &newName}); err == nil {
		t.Fatal("预期 DB 更新失败")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("DB 回滚清理意图发生疑似 SQLite 自死锁: elapsed=%v", elapsed)
	}
	assertZeroFileIntents(t, svc, "MoveAsset(db-rollback)")
	if _, err := os.Stat(filepath.Join(media, "orig.png")); err != nil {
		t.Fatalf("DB 失败回滚后原件应回到 orig.png: %v", err)
	}
}

// TestRecoverIngestLocalRejectsTruncatedAndEnrichesComplete 覆盖 P1-2 回归：
// ① 跨盘复制残留暂存清理后可重试；② 目标大小不符 expectedSize 拒绝入库；
// ③ 完整落盘恢复时补齐资产并触发富化回调。
func TestRecoverIngestLocalRejectsTruncatedAndEnrichesComplete(t *testing.T) {
	svc, libID, media, sources := ingestLocalFixture(t, nil)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())
	body := makeLargePNG(t)

	var enriched []string
	svc.enrich = func(_ context.Context, _ string, assetID string) error {
		enriched = append(enriched, assetID)
		return nil
	}

	// ① 复制半途崩溃仅留暂存文件 → 清理暂存后，再次 IngestLocal 不应 409。
	stagingRel := ".qm-upload-ingest-half.tmp"
	if err := os.WriteFile(filepath.Join(media, stagingRel), body[:100], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "ingest-staging-only", Kind: store.FileIntentIngestLocal, LibraryID: libID,
		TargetPath: "retryable.png", StagingPath: stagingRel, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// ② 目标文件大小小于 expectedSize → 拒绝把残缺文件入库，保留现场待人工核查。
	if err := os.WriteFile(filepath.Join(media, "truncated.png"), body[:64], 0o600); err != nil {
		t.Fatal(err)
	}
	truncPayload, _ := json.Marshal(ingestLocalIntentPayload{Move: false, ExpectedSize: int64(len(body))})
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "ingest-truncated", Kind: store.FileIntentIngestLocal, LibraryID: libID,
		TargetPath: "truncated.png", PayloadJSON: string(truncPayload), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// ③ 完整文件匹配 expectedSize → 补齐索引、触发富化并删意图。
	if err := os.WriteFile(filepath.Join(media, "complete.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	okPayload, _ := json.Marshal(ingestLocalIntentPayload{Move: true, ExpectedSize: int64(len(body))})
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "ingest-complete", Kind: store.FileIntentIngestLocal, LibraryID: libID,
		TargetPath: "complete.png", PayloadJSON: string(okPayload), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	report, err := svc.RecoverFileIntents(ctx)
	if err != nil {
		t.Fatalf("RecoverFileIntents 失败: %v", err)
	}
	if report.Total != 3 || report.CleanedStaging != 1 || report.Skipped != 1 || report.Resolved != 1 {
		t.Fatalf("恢复统计不符: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(media, stagingRel)); !os.IsNotExist(err) {
		t.Fatalf("残留暂存应已清理: %v", err)
	}
	if _, err := svc.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: libID, RelPath: "truncated.png"}); err == nil {
		t.Fatal("残缺文件绝不应被盲目入库")
	}
	completeAsset, err := svc.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: libID, RelPath: "complete.png"})
	if err != nil {
		t.Fatalf("完整文件应补齐入库: %v", err)
	}
	if len(enriched) != 1 || enriched[0] != completeAsset.AssetID {
		t.Fatalf("恢复补齐的资产应触发富化: enriched=%v want=%s", enriched, completeAsset.AssetID)
	}

	// 清理暂存后再次 IngestLocal 到 retryable.png 应顺畅成功（无 409）。
	src := filepath.Join(sources, "retryable.png")
	writePNG(t, src, 2)
	if _, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: libID, SourcePath: src, FileName: "retryable.png", Move: false,
	}); err != nil {
		t.Fatalf("清理暂存后重试 IngestLocal 应成功: %v", err)
	}
}

// TestRecoverCaseOnlyMoveIntentResolvesAndRollsBack 覆盖 P1-3 回归：
// 仅大小写改名（abc.png -> ABC.png）在磁盘已改名但 DB 未提交、及改名前崩溃两种现场均可安全收敛。
func TestRecoverCaseOnlyMoveIntentResolvesAndRollsBack(t *testing.T) {
	svc, libID, media, body := uploadFixture(t)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	// 1) 磁盘已改名为 ABC.png，但 DB 仍停在 abc.png → 重启恢复回滚真实目录项回 abc.png。
	if err := os.WriteFile(filepath.Join(media, "ABC.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "case-rb-1", LibraryID: libID, RelPath: "abc.png", FileName: "abc.png",
		MediaType: "image", SizeBytes: int64(len(body)), Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "case-move-rb", Kind: store.FileIntentMove, LibraryID: libID,
		AssetID: "case-rb-1", SourcePath: "abc.png", TargetPath: "ABC.png",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// 2) 磁盘仍为 keep.png 且 DB 也停在 keep.png（崩溃在改名前）→ 直接删意图。
	if err := os.WriteFile(filepath.Join(media, "keep.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "case-pre-1", LibraryID: libID, RelPath: "keep.png", FileName: "keep.png",
		MediaType: "image", SizeBytes: int64(len(body)), Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "case-move-pre", Kind: store.FileIntentMove, LibraryID: libID,
		AssetID: "case-pre-1", SourcePath: "keep.png", TargetPath: "KEEP.png",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	report, err := svc.RecoverFileIntents(ctx)
	if err != nil {
		t.Fatalf("RecoverFileIntents 失败: %v", err)
	}
	if report.Total != 2 || report.RolledBack != 1 || report.Resolved != 1 || report.Skipped != 0 {
		t.Fatalf("大小写改名恢复统计不符: %+v", report)
	}
	entries, err := os.ReadDir(media)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		seen[e.Name()] = true
	}
	if !seen["abc.png"] || seen["ABC.png"] {
		t.Fatalf("回滚后磁盘真名应精确为 abc.png, got entries=%v", seen)
	}
	if !seen["keep.png"] {
		t.Fatalf("未改名场景原文件应保留 keep.png, got entries=%v", seen)
	}
	assertZeroFileIntents(t, svc, "RecoverFileIntents(case-only-move)")
}

// TestRecoverCrossLibraryMoveIntent 覆盖跨库 batch-organize 崩溃恢复（P5-fix-r1）：
// ① 跨库搬迁后、DB 提交前崩溃 → 双 os.Root 安全回滚回源库，绝不在目标库同根改名；
// ② 跨库搬迁且 DB 已提交 → 幂等删意图保留目标文件；
// ③ 缺失 sourceLibraryId 且 asset.LibraryID != intent.LibraryID 的遗留/异常意图 → 保守跳过不误移。
func TestRecoverCrossLibraryMoveIntent(t *testing.T) {
	svc, lib1ID, media1, body := uploadFixture(t)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	media2 := t.TempDir()
	lib2ID := "lib-cross-target"
	if _, err := svc.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: lib2ID, Name: "目标库", RootPath: media2, Kind: "normal", CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	payloadBytes, err := json.Marshal(moveIntentPayload{SourceLibraryID: lib1ID})
	if err != nil {
		t.Fatal(err)
	}

	// ① 磁盘已移至目标库 dst/pic.png，但 DB 仍在源库 src/pic.png → 必须回滚回源库 media1/src/pic.png。
	if err := os.MkdirAll(filepath.Join(media2, "dst"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(media2, "dst", "pic.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "xlib-rb-1", LibraryID: lib1ID, RelPath: "src/pic.png", FileName: "pic.png",
		MediaType: "image", SizeBytes: int64(len(body)), Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "xlib-intent-rb", Kind: store.FileIntentMove, LibraryID: lib2ID,
		AssetID: "xlib-rb-1", SourcePath: "src/pic.png", TargetPath: "dst/pic.png",
		PayloadJSON: string(payloadBytes), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// ② 跨库事务已提交（DB 已指向目标库 committed.png 且文件在盘）→ 幂等收敛删意图。
	if err := os.WriteFile(filepath.Join(media2, "committed.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "xlib-ok-1", LibraryID: lib2ID, RelPath: "committed.png", FileName: "committed.png",
		MediaType: "image", SizeBytes: int64(len(body)), Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "xlib-intent-ok", Kind: store.FileIntentMove, LibraryID: lib2ID,
		AssetID: "xlib-ok-1", SourcePath: "old.png", TargetPath: "committed.png",
		PayloadJSON: string(payloadBytes), CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// ③ 无 payload 的异常跨库意图（asset 仍在 lib1，但 intent.LibraryID=lib2）→ 保守跳过，绝不在 lib2 同根改名。
	if err := os.WriteFile(filepath.Join(media2, "orphan_dst.png"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: "xlib-legacy-1", LibraryID: lib1ID, RelPath: "orphan_src.png", FileName: "orphan_src.png",
		MediaType: "image", SizeBytes: int64(len(body)), Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateFileIntent(ctx, svc.conn, store.FileIntent{
		IntentID: "xlib-intent-legacy", Kind: store.FileIntentMove, LibraryID: lib2ID,
		AssetID: "xlib-legacy-1", SourcePath: "orphan_src.png", TargetPath: "orphan_dst.png",
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	report, err := svc.RecoverFileIntents(ctx)
	if err != nil {
		t.Fatalf("RecoverFileIntents 失败: %v", err)
	}
	if report.Total != 3 || report.RolledBack != 1 || report.Resolved != 1 || report.Skipped != 1 {
		t.Fatalf("跨库恢复统计不符: %+v", report)
	}
	gotSrc, err := os.ReadFile(filepath.Join(media1, "src", "pic.png"))
	if err != nil || !bytes.Equal(gotSrc, body) {
		t.Fatalf("跨库回滚后源库文件未恢复: len=%d err=%v", len(gotSrc), err)
	}
	if _, err := os.Stat(filepath.Join(media2, "dst", "pic.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("跨库回滚后目标库文件应已移走: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(media2, "src", "pic.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("绝不能在目标库错位写入 src/pic.png: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(media2, "committed.png")); err != nil {
		t.Fatalf("已提交跨库文件应保留在目标库: %v", err)
	}
	if _, err := os.Stat(filepath.Join(media2, "orphan_dst.png")); err != nil {
		t.Fatalf("异常意图应保守保留 orphan_dst.png: %v", err)
	}
	if _, err := os.Stat(filepath.Join(media2, "orphan_src.png")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("异常意图绝不能在目标库同根改名为 orphan_src.png: err=%v", err)
	}
	if n, err := store.CountFileIntents(ctx, svc.conn); err != nil || n != 1 {
		t.Fatalf("剩余意图应仅剩异常跳过项 1 条, got %d err=%v", n, err)
	}
}
