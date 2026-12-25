package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func TestParseImportTagSidecarArgs(t *testing.T) {
	// 默认 dry-run=true。
	opts, err := parseImportTagSidecarArgs([]string{"--data-dir", "/tmp/d", "--image-db", "/tmp/img.db"})
	if err != nil {
		t.Fatalf("默认参数解析失败: %v", err)
	}
	if opts.Apply {
		t.Fatal("默认模式必须为 dry-run（Apply=false）")
	}

	// --apply 与 --dry-run=true 显式冲突应报错。
	if _, err := parseImportTagSidecarArgs([]string{"--data-dir", "/tmp/d", "--image-db", "/tmp/img.db", "--apply", "--dry-run=true"}); err == nil {
		t.Fatal("--apply 与 --dry-run=true 同时显式传入应报错")
	}

	// --dry-run=false 等价于 Apply=true。
	opts, err = parseImportTagSidecarArgs([]string{"--db", "/tmp/q.db", "--video-db", "/tmp/vid.db", "--dry-run=false"})
	if err != nil || !opts.Apply {
		t.Fatalf("--dry-run=false 应启用 Apply: opts=%+v err=%v", opts, err)
	}

	// 缺少数据源应报错。
	if _, err := parseImportTagSidecarArgs([]string{"--data-dir", "/tmp/d"}); err == nil {
		t.Fatal("缺少 --image-db/--video-db 应报错")
	}
}

func TestRunImportTagSidecarCommand_DryRunAndApplyWithAutoBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "qimeng.db")
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	stamp := store.FormatTimestamp(now)

	conn, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if err := store.Migrate(conn); err != nil {
		_ = conn.Close()
		t.Fatalf("Migrate 失败: %v", err)
	}
	q := db.New(conn)
	if _, err := q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: "lib-cli", Name: "合成库", RootPath: filepath.Join(dir, "media"),
		Kind: scanner.LibraryKindNormal, CreatedAt: stamp,
	}); err != nil {
		_ = conn.Close()
		t.Fatalf("CreateLibrary 失败: %v", err)
	}
	if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{
		AssetID: "img-cli-1", LibraryID: "lib-cli", RelPath: "cli.jpg", FileName: "cli.jpg",
		MediaType: scanner.MediaTypeImage, SizeBytes: 100, Mtime: stamp, CreatedAt: stamp, UpdatedAt: stamp,
	}); err != nil {
		_ = conn.Close()
		t.Fatalf("UpsertAsset 失败: %v", err)
	}
	_ = conn.Close()

	sidecarPath := filepath.Join(dir, "image-sidecar.db")
	scConn, err := sql.Open("sqlite", sidecarPath)
	if err != nil {
		t.Fatalf("创建合成 sidecar 失败: %v", err)
	}
	for _, stmt := range []string{
		`CREATE TABLE tag_hierarchy (parent TEXT NOT NULL, child TEXT NOT NULL)`,
		`CREATE TABLE annotation_tags (asset_id TEXT NOT NULL, tag TEXT NOT NULL)`,
		`INSERT INTO tag_hierarchy (parent, child) VALUES ('丝袜', '黑丝')`,
		`INSERT INTO annotation_tags (asset_id, tag) VALUES ('img-cli-1', '黑丝')`,
	} {
		if _, err := scConn.Exec(stmt); err != nil {
			_ = scConn.Close()
			t.Fatalf("初始化 sidecar 失败: %v", err)
		}
	}
	_ = scConn.Close()

	// 1. 默认 dry-run 输出 JSON 摘要，零写入且不生成备份文件。
	var dryBuf bytes.Buffer
	if err := runImportTagSidecarCommand([]string{"--db", dbPath, "--image-db", sidecarPath, "--json"}, &dryBuf, nil); err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	var drySummary mediawrite.SidecarImportSummary
	if err := json.Unmarshal(dryBuf.Bytes(), &drySummary); err != nil {
		t.Fatalf("解析 dry-run JSON 失败: %v", err)
	}
	if !drySummary.DryRun || drySummary.BackupPath != "" || len(drySummary.Scopes) != 1 || drySummary.Scopes[0].TagsCreated != 2 {
		t.Fatalf("dry-run 摘要异常: %+v", drySummary)
	}

	// 2. --apply 自动生成保护性快照（含 .sha256）并提交导入。
	backupPath := filepath.Join(dir, "pre-import.db")
	var applyBuf bytes.Buffer
	if err := runImportTagSidecarCommand([]string{"--db", dbPath, "--image-db", sidecarPath, "--apply", "--backup-out", backupPath, "--json"}, &applyBuf, nil); err != nil {
		t.Fatalf("apply 失败: %v", err)
	}
	var applySummary mediawrite.SidecarImportSummary
	if err := json.Unmarshal(applyBuf.Bytes(), &applySummary); err != nil {
		t.Fatalf("解析 apply JSON 失败: %v", err)
	}
	if applySummary.DryRun || applySummary.BackupPath != backupPath {
		t.Fatalf("apply 摘要异常: %+v", applySummary)
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("写入前保护性快照未生成: %v", err)
	}
	if _, err := os.Stat(backupPath + store.SnapshotSHA256Suffix); err != nil {
		t.Fatalf("快照 .sha256 sidecar 未生成: %v", err)
	}
}
