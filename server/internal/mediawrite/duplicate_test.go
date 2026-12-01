package mediawrite

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qimeng-media/server/internal/store"
)

func assertNoUploadStaging(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取目录失败 %s: %v", dir, err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), UploadTmpPrefix) {
			t.Fatalf("目录残留上传暂存文件: %s", e.Name())
		}
	}
}

func TestDirectUploadDuplicatePolicies(t *testing.T) {
	svc, library, root, body := uploadFixture(t)
	ctx := context.Background()

	first, err := svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: library, Filename: "first.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatalf("首次直传失败: %v", err)
	}
	if first.DuplicateSkipped || len(first.DuplicateMatches) != 0 {
		t.Fatalf("首次直传不应命中重复: %+v", first)
	}

	// 1) skip：不落盘、不新建资产、清理暂存，返回 duplicateSkipped=true 与已有摘要。
	skipped, err := svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: library, Filename: "dup_skip.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
		DuplicatePolicy: DuplicatePolicySkip,
	})
	if err != nil {
		t.Fatalf("直传 skip 失败: %v", err)
	}
	if !skipped.DuplicateSkipped || skipped.Asset.AssetID != first.Asset.AssetID || len(skipped.DuplicateMatches) != 1 {
		t.Fatalf("直传 skip 结果不符: %+v", skipped)
	}
	if _, err := os.Stat(filepath.Join(root, "dup_skip.png")); !os.IsNotExist(err) {
		t.Fatalf("直传 skip 不应落盘文件: err=%v", err)
	}
	assertNoUploadStaging(t, root)

	// 2) reject：不落盘、不入库、清理暂存，返回 DuplicateAssetError。
	_, err = svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: library, Filename: "dup_reject.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
		DuplicatePolicy: DuplicatePolicyReject,
	})
	var dupErr *DuplicateAssetError
	if !errors.As(err, &dupErr) || len(dupErr.Duplicates) != 1 || dupErr.Duplicates[0].AssetID != first.Asset.AssetID {
		t.Fatalf("直传 reject 应返回 DuplicateAssetError, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "dup_reject.png")); !os.IsNotExist(err) {
		t.Fatalf("直传 reject 不应落盘文件: err=%v", err)
	}
	assertNoUploadStaging(t, root)

	// 3) allow（默认）：照常落盘入库，并在 duplicateMatches 中返回已有同指纹摘要。
	allowed, err := svc.DirectWithResult(ctx, DirectUpload{
		LibraryID: library, Filename: "dup_allow.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
		DuplicatePolicy: DuplicatePolicyAllow,
	})
	if err != nil {
		t.Fatalf("直传 allow 失败: %v", err)
	}
	if allowed.DuplicateSkipped || allowed.Asset.AssetID == first.Asset.AssetID {
		t.Fatalf("直传 allow 应新建资产: %+v", allowed)
	}
	if len(allowed.DuplicateMatches) != 1 || allowed.DuplicateMatches[0].AssetID != first.Asset.AssetID {
		t.Fatalf("直传 allow 应提示已有同指纹摘要: %+v", allowed.DuplicateMatches)
	}
	if _, err := os.Stat(filepath.Join(root, "dup_allow.png")); err != nil {
		t.Fatalf("直传 allow 未落盘文件: %v", err)
	}
}

func TestChunkedUploadDuplicatePolicies(t *testing.T) {
	svc, library, root, _ := uploadFixture(t)
	ctx := context.Background()
	body := makeLargePNG(t)

	first, err := svc.Direct(ctx, DirectUpload{
		LibraryID: library, Filename: "seed.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatalf("预置种子资产失败: %v", err)
	}

	// 1) 创建会话时声明 reject：complete 返回 DuplicateAssetError 且不落盘。
	snapReject, err := svc.CreateUploadSession(ctx, SessionUpload{
		LibraryID: library, Filename: "chunk_reject.png", Size: int64(len(body)),
		DuplicatePolicy: DuplicatePolicyReject,
	})
	if err != nil {
		t.Fatalf("CreateUploadSession(reject) 失败: %v", err)
	}
	if _, err := svc.uploads.Append(snapReject.ID, 0, bytes.NewReader(body)); err != nil {
		t.Fatalf("Append(reject) 失败: %v", err)
	}
	_, err = svc.CompleteUploadSessionWithResult(ctx, snapReject.ID, "")
	var dupErr *DuplicateAssetError
	if !errors.As(err, &dupErr) || len(dupErr.Duplicates) != 1 || dupErr.Duplicates[0].AssetID != first.AssetID {
		t.Fatalf("分片 reject 应返回 DuplicateAssetError, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "chunk_reject.png")); !os.IsNotExist(err) {
		t.Fatalf("分片 reject 不应落盘: err=%v", err)
	}

	// 同一会话在 complete 时显式覆盖为 skip：跳过落盘并释放会话。
	skipRes, err := svc.CompleteUploadSessionWithResult(ctx, snapReject.ID, DuplicatePolicySkip)
	if err != nil {
		t.Fatalf("分片 skip 失败: %v", err)
	}
	if !skipRes.DuplicateSkipped || skipRes.Asset.AssetID != first.AssetID || len(skipRes.DuplicateMatches) != 1 {
		t.Fatalf("分片 skip 结果不符: %+v", skipRes)
	}
	if _, err := os.Stat(filepath.Join(root, "chunk_reject.png")); !os.IsNotExist(err) {
		t.Fatalf("分片 skip 不应落盘: err=%v", err)
	}
	if _, err := svc.uploads.Snapshot(snapReject.ID); err == nil {
		t.Fatalf("分片 skip 后应已释放会话")
	}

	// 2) allow：照常落盘入库，并返回已有匹配摘要。
	snapAllow, err := svc.CreateUploadSession(ctx, SessionUpload{
		LibraryID: library, Filename: "chunk_allow.png", Size: int64(len(body)),
		DuplicatePolicy: DuplicatePolicyAllow,
	})
	if err != nil {
		t.Fatalf("CreateUploadSession(allow) 失败: %v", err)
	}
	if _, err := svc.uploads.Append(snapAllow.ID, 0, bytes.NewReader(body)); err != nil {
		t.Fatalf("Append(allow) 失败: %v", err)
	}
	allowRes, err := svc.CompleteUploadSessionWithResult(ctx, snapAllow.ID, "")
	if err != nil {
		t.Fatalf("分片 allow 失败: %v", err)
	}
	if allowRes.DuplicateSkipped || allowRes.Asset.AssetID == first.AssetID || len(allowRes.DuplicateMatches) != 1 {
		t.Fatalf("分片 allow 结果不符: %+v", allowRes)
	}
	if _, err := os.Stat(filepath.Join(root, "chunk_allow.png")); err != nil {
		t.Fatalf("分片 allow 应落盘: %v", err)
	}
}

func TestIngestLocalDuplicatePoliciesAndFastPath(t *testing.T) {
	svc, library, mediaRoot, sourcesRoot := ingestLocalFixture(t, nil)
	ctx := context.Background()

	// 1) D-09 快路径：无撞 size_bytes 时 move=true 直接 rename，不读全文件算 SHA-256。
	fastSrc := filepath.Join(sourcesRoot, "fast.png")
	body := writePNG(t, fastSrc, 12)
	fastRes, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: library, SourcePath: fastSrc, FileName: "fast.png", Move: true,
	})
	if err != nil {
		t.Fatalf("ingest-local 快路径失败: %v", err)
	}
	if fastRes.Status != IngestLocalStatusIngested || fastRes.SHA256 != "" || fastRes.SourceKept {
		t.Fatalf("未撞大小应走 D-09 零哈希快路径: %+v", fastRes)
	}
	// 补写首条资产内容哈希，模拟存量已完成指纹建档。
	if err := store.SetAssetContentSHA256(ctx, svc.conn, fastRes.AssetID, sha256Hex(body)); err != nil {
		t.Fatalf("写入种子哈希失败: %v", err)
	}

	// 2) reject：不落盘、不入库、不删源，返回 DuplicateAssetError。
	rejectSrc := filepath.Join(sourcesRoot, "dup_reject.png")
	if err := os.WriteFile(rejectSrc, body, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: library, SourcePath: rejectSrc, FileName: "dup_reject.png", Move: true,
		DuplicatePolicy: DuplicatePolicyReject,
	})
	var dupErr *DuplicateAssetError
	if !errors.As(err, &dupErr) || len(dupErr.Duplicates) != 1 || dupErr.Duplicates[0].AssetID != fastRes.AssetID {
		t.Fatalf("ingest-local reject 应返回 DuplicateAssetError, got %v", err)
	}
	if _, err := os.Stat(rejectSrc); err != nil {
		t.Fatalf("ingest-local reject 不应删源: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mediaRoot, "dup_reject.png")); !os.IsNotExist(err) {
		t.Fatalf("ingest-local reject 不应落盘: err=%v", err)
	}

	// 3) skip（Move=false 与 Move=true 均不删源、不落盘，返回 duplicate_skipped + duplicateSkipped=true）。
	skipCopySrc := filepath.Join(sourcesRoot, "dup_skip_copy.png")
	if err := os.WriteFile(skipCopySrc, body, 0o600); err != nil {
		t.Fatal(err)
	}
	skipRes, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: library, SourcePath: skipCopySrc, FileName: "dup_skip_copy.png", Move: false,
		DuplicatePolicy: DuplicatePolicySkip,
	})
	if err != nil {
		t.Fatalf("ingest-local skip(copy) 失败: %v", err)
	}
	if skipRes.Status != IngestLocalStatusDuplicateSkipped || !skipRes.DuplicateSkipped || !skipRes.SourceKept || len(skipRes.DuplicateMatches) != 1 {
		t.Fatalf("ingest-local skip 结果不符: %+v", skipRes)
	}
	if _, err := os.Stat(skipCopySrc); err != nil {
		t.Fatalf("ingest-local skip(Move=false) 不应删源: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mediaRoot, "dup_skip_copy.png")); !os.IsNotExist(err) {
		t.Fatalf("ingest-local skip 不应落盘: err=%v", err)
	}

	// 4) allow（默认）：撞大小算完哈希，照常落盘入库并在 duplicateMatches 中返回已有摘要。
	allowSrc := filepath.Join(sourcesRoot, "dup_allow.png")
	if err := os.WriteFile(allowSrc, body, 0o600); err != nil {
		t.Fatal(err)
	}
	allowRes, err := svc.IngestLocal(ctx, IngestLocalRequest{
		LibraryID: library, SourcePath: allowSrc, FileName: "dup_allow.png", Move: true,
		DuplicatePolicy: DuplicatePolicyAllow,
	})
	if err != nil {
		t.Fatalf("ingest-local allow 失败: %v", err)
	}
	if allowRes.Status != IngestLocalStatusIngested || allowRes.DuplicateSkipped || allowRes.AssetID == fastRes.AssetID {
		t.Fatalf("ingest-local allow 应入库新资产: %+v", allowRes)
	}
	if allowRes.SHA256 != sha256Hex(body) || len(allowRes.DuplicateMatches) != 1 || allowRes.DuplicateMatches[0].AssetID != fastRes.AssetID {
		t.Fatalf("ingest-local allow 应返回哈希与重复摘要: %+v", allowRes)
	}
	if count, err := store.CountFileIntents(ctx, svc.conn); err != nil || count != 0 {
		t.Fatalf("ingest-local 完成后 file_intents 应为空表: count=%d err=%v", count, err)
	}
}
