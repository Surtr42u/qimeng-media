package main

// qimeng-server restore-snapshot 离线恢复子命令单测：使用真实临时 SQLite、
// 完整迁移与 store.VacuumInto 快照，覆盖 dry-run 零写入、正常恢复 + 旧库保护性
// 备份 + WAL/SHM 清理、多条 --remap-root（含跨平台路径与互换路径）、.sha256
// 篡改拦截、损坏快照拦截、非法参数/目标目录冲突拦截。绝不访问 8420 真库。

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/store"
)

func testRestoreLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// createSeededSnapshot 建一个经过完整迁移且含 2 个库、2 条资产、1 位作者、2 条事件的
// 真实 SQLite 库，并通过 store.VacuumInto 生成带 .sha256 sidecar 的正式快照。
func createSeededSnapshot(t *testing.T, lib1Root, lib2Root string) string {
	t.Helper()
	srcDir := t.TempDir()
	srcDBPath := filepath.Join(srcDir, "source.db")
	conn, err := store.Open(srcDBPath)
	if err != nil {
		t.Fatalf("打开源测试库失败: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if err := store.Migrate(conn); err != nil {
		t.Fatalf("迁移源测试库失败: %v", err)
	}

	ctx := context.Background()
	ts := store.FormatTimestamp(time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC))
	stmts := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO libraries(id, name, root_path, kind, created_at) VALUES('lib-1', '主图库', ?, 'normal', ?)`, []any{lib1Root, ts}},
		{`INSERT INTO libraries(id, name, root_path, kind, created_at) VALUES('lib-2', 'COS库', ?, 'cos', ?)`, []any{lib2Root, ts}},
		{`INSERT INTO assets(asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, created_at, updated_at) VALUES('asset-1', 'lib-1', 'a.jpg', 'a.jpg', 'image', 100, ?, ?, ?)`, []any{ts, ts, ts}},
		{`INSERT INTO assets(asset_id, library_id, rel_path, file_name, media_type, size_bytes, mtime, created_at, updated_at) VALUES('asset-2', 'lib-2', 'b.jpg', 'b.jpg', 'image', 200, ?, ?, ?)`, []any{ts, ts, ts}},
		{`INSERT INTO authors(id, display_name, type, created_at) VALUES('author-1', '测试作者', 'regular', ?)`, []any{ts}},
		{`INSERT INTO view_events(asset_id, kind, session_id, started_at, client_event_id) VALUES('asset-1', 'open', 'sess-1', ?, 'evt-1')`, []any{ts}},
		{`INSERT INTO view_events(asset_id, kind, session_id, started_at, client_event_id) VALUES('asset-2', 'open', 'sess-1', ?, 'evt-2')`, []any{ts}},
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt.sql, stmt.args...); err != nil {
			t.Fatalf("初始化源库数据失败 (%s): %v", stmt.sql, err)
		}
	}

	snapPath := filepath.Join(t.TempDir(), "qimeng-20261130-100000.db")
	if err := store.VacuumInto(conn, snapPath); err != nil {
		t.Fatalf("生成测试快照失败: %v", err)
	}
	return snapPath
}

// TestRestoreSnapshotDryRunZeroWrites 锁定 --dry-run 行为：严格校验 .sha256 与
// integrity_check，输出摘要与路径映射预览，但对目标目录零写入（甚至不建目录，
// 且不要求重映射新根路径在 dry-run 阶段物理存在）。
func TestRestoreSnapshotDryRunZeroWrites(t *testing.T) {
	snapPath := createSeededSnapshot(t, `D:\Media\Main`, `D:\Media\Cos`)
	targetDataDir := filepath.Join(t.TempDir(), "fresh-data-dir")

	var out bytes.Buffer
	err := runRestoreSnapshotCommand([]string{
		"--snapshot", snapPath,
		"--data-dir", targetDataDir,
		"--remap-root", `D:\Media\Main=/nas/media/main`,
		"--remap-root", `D:\Media\Cos=/nas/media/cos`,
		"--dry-run",
	}, &out, testRestoreLogger())
	if err != nil {
		t.Fatalf("dry-run 失败: %v", err)
	}
	if _, statErr := os.Stat(targetDataDir); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("dry-run 不应创建目标数据目录, stat err = %v", statErr)
	}

	report := out.String()
	for _, want := range []string{
		"DRY-RUN",
		"SHA-256 校验: 通过",
		"PRAGMA integrity_check = ok",
		"媒体库=2, 资产=2, 作者=1, 浏览事件=2",
		`D:\Media\Main -> `,
		`D:\Media\Cos -> `,
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("dry-run 输出缺少 %q:\n%s", want, report)
		}
	}
}

// TestRestoreSnapshotWithPreBackupWALCleanupAndRemap 验证正式恢复全链路：
//   - 已有 qimeng.db 保护性备份为 qimeng.db.pre-restore-<timestamp>；
//   - 残留 -wal/-shm 被清理；
//   - 多条 --remap-root 单事务更新 libraries.root_path；
//   - 恢复后数据库可读，库根/资产/作者/事件计数完整守恒。
func TestRestoreSnapshotWithPreBackupWALCleanupAndRemap(t *testing.T) {
	snapPath := createSeededSnapshot(t, `D:\Media\Main`, `D:\Media\Cos`)
	dataDir := t.TempDir()
	newMainDir := filepath.Join(t.TempDir(), "nas-main")
	newCosDir := filepath.Join(t.TempDir(), "nas-cos")
	for _, d := range []string{newMainDir, newCosDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("创建新根目录 %s 失败: %v", d, err)
		}
	}

	// 准备旧库与残留 -wal/-shm。
	oldDBPath := filepath.Join(dataDir, restoreDBFileName)
	oldContent := []byte("legacy-old-db-bytes")
	if err := os.WriteFile(oldDBPath, oldContent, 0o600); err != nil {
		t.Fatalf("写旧库失败: %v", err)
	}
	walPath := oldDBPath + "-wal"
	shmPath := oldDBPath + "-shm"
	if err := os.WriteFile(walPath, []byte("stale-wal"), 0o600); err != nil {
		t.Fatalf("写残留 wal 失败: %v", err)
	}
	if err := os.WriteFile(shmPath, []byte("stale-shm"), 0o600); err != nil {
		t.Fatalf("写残留 shm 失败: %v", err)
	}

	var out bytes.Buffer
	err := runRestoreSnapshotCommand([]string{
		"--snapshot", snapPath,
		"--data-dir", dataDir,
		"--remap-root", `D:\Media\Main=` + newMainDir,
		"--remap-root", `D:\Media\Cos=` + newCosDir,
	}, &out, testRestoreLogger())
	if err != nil {
		t.Fatalf("正式恢复失败: %v", err)
	}

	// 校验保护性备份文件存在且字节与旧库完全一致。
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("读取数据目录失败: %v", err)
	}
	var preBackupName string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "qimeng.db.pre-restore-") {
			preBackupName = entry.Name()
		}
		if strings.HasSuffix(entry.Name(), ".tmp") {
			t.Fatalf("恢复完成后不应残留临时文件: %s", entry.Name())
		}
	}
	if preBackupName == "" {
		t.Fatalf("未生成旧库保护性备份文件, 目录项: %v", entries)
	}
	gotOld, err := os.ReadFile(filepath.Join(dataDir, preBackupName))
	if err != nil || string(gotOld) != string(oldContent) {
		t.Fatalf("旧库保护性备份内容不一致: got=%q err=%v", string(gotOld), err)
	}

	// 残留旧 -wal/-shm 应已清理。
	for _, sidecar := range []string{walPath, shmPath} {
		if _, statErr := os.Stat(sidecar); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("残留伴生文件 %s 应已清理, stat err = %v", sidecar, statErr)
		}
	}

	// 打开恢复后的 qimeng.db 核对根路径与全部计数。
	restoredConn, err := store.Open(oldDBPath)
	if err != nil {
		t.Fatalf("打开已恢复数据库失败: %v", err)
	}
	defer func() { _ = restoredConn.Close() }()
	roots := make(map[string]string)
	rows, err := restoredConn.Query(`SELECT id, root_path FROM libraries`)
	if err != nil {
		t.Fatalf("查询已恢复库列表失败: %v", err)
	}
	for rows.Next() {
		var id, root string
		if err := rows.Scan(&id, &root); err != nil {
			t.Fatalf("扫描库行失败: %v", err)
		}
		roots[id] = root
	}
	_ = rows.Close()
	if roots["lib-1"] != filepath.Clean(newMainDir) || roots["lib-2"] != filepath.Clean(newCosDir) {
		t.Fatalf("重映射后的库根异常: got=%+v", roots)
	}

	report := out.String()
	if !strings.Contains(report, "已完成正式恢复") || !strings.Contains(report, "媒体库=2, 资产=2, 作者=1, 浏览事件=2") {
		t.Fatalf("恢复报告缺少预期核验信息:\n%s", report)
	}
}

// TestRestoreSnapshotSwapRootsSingleTx 验证两库互换根路径（A→B, B→A）时两阶段
// 事务不触发 libraries.root_path UNIQUE 冲突。
func TestRestoreSnapshotSwapRootsSingleTx(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "root-a")
	dirB := filepath.Join(t.TempDir(), "root-b")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
	}
	snapPath := createSeededSnapshot(t, dirA, dirB)
	dataDir := t.TempDir()

	err := runRestoreSnapshotCommand([]string{
		"--snapshot", snapPath,
		"--data-dir", dataDir,
		"--remap-root", dirA + "=" + dirB,
		"--remap-root", dirB + "=" + dirA,
	}, io.Discard, testRestoreLogger())
	if err != nil {
		t.Fatalf("互换根路径恢复失败: %v", err)
	}
	summary, err := store.RemapLibraryRoots(context.Background(), filepath.Join(dataDir, restoreDBFileName), nil)
	if err != nil {
		t.Fatalf("读取互换后库摘要失败: %v", err)
	}
	byID := make(map[string]string, len(summary.Libraries))
	for _, lib := range summary.Libraries {
		byID[lib.ID] = lib.RootPath
	}
	if byID["lib-1"] != filepath.Clean(dirB) || byID["lib-2"] != filepath.Clean(dirA) {
		t.Fatalf("互换结果错误: %+v", byID)
	}
}

// TestRestoreSnapshotPrefixRemapAcrossPlatforms 验证单条父目录前缀 --remap-root
// 可把 Windows 快照下的多个子库统一映射到新挂载根（PC → NAS 典型迁移路径）。
func TestRestoreSnapshotPrefixRemapAcrossPlatforms(t *testing.T) {
	snapPath := createSeededSnapshot(t, `D:\Media\Main`, `D:\Media\Cos`)
	nasRoot := filepath.Join(t.TempDir(), "nas-media")
	wantMain := filepath.Join(nasRoot, "Main")
	wantCos := filepath.Join(nasRoot, "Cos")
	for _, d := range []string{wantMain, wantCos} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("创建目标目录失败: %v", err)
		}
	}
	dataDir := t.TempDir()

	if err := runRestoreSnapshotCommand([]string{
		"--snapshot", snapPath,
		"--data-dir", dataDir,
		"--remap-root", `D:\Media=` + nasRoot,
	}, io.Discard, testRestoreLogger()); err != nil {
		t.Fatalf("前缀重映射恢复失败: %v", err)
	}
	summary, err := store.RemapLibraryRoots(context.Background(), filepath.Join(dataDir, restoreDBFileName), nil)
	if err != nil {
		t.Fatalf("读取前缀重映射结果失败: %v", err)
	}
	byID := make(map[string]string, len(summary.Libraries))
	for _, lib := range summary.Libraries {
		byID[lib.ID] = lib.RootPath
	}
	if byID["lib-1"] != filepath.Clean(wantMain) || byID["lib-2"] != filepath.Clean(wantCos) {
		t.Fatalf("前缀重映射结果错误: got=%+v, want=(%q, %q)", byID, wantMain, wantCos)
	}
}

// TestRestoreSnapshotRemapFailureLeavesOldDBUntouched 锁定「先对暂存副本重映射、
// 失败零触碰原库」契约：向已准备好的暂存阶段传入已取消的 ctx 令重映射失败，
// 原有 qimeng.db 与 -wal/-shm 纹丝不动，且不留任何暂存或保护性备份文件。
func TestRestoreSnapshotRemapFailureLeavesOldDBUntouched(t *testing.T) {
	snapPath := createSeededSnapshot(t, `D:\Media\Main`, `D:\Media\Cos`)
	dataDir := t.TempDir()
	newMainDir := filepath.Join(t.TempDir(), "nas-main")
	if err := os.MkdirAll(newMainDir, 0o755); err != nil {
		t.Fatalf("创建新根目录失败: %v", err)
	}

	oldDBPath := filepath.Join(dataDir, restoreDBFileName)
	oldContent := []byte("untouched-existing-db")
	if err := os.WriteFile(oldDBPath, oldContent, 0o600); err != nil {
		t.Fatalf("写原库失败: %v", err)
	}
	walPath := oldDBPath + "-wal"
	if err := os.WriteFile(walPath, []byte("untouched-wal"), 0o600); err != nil {
		t.Fatalf("写原 wal 失败: %v", err)
	}

	paths, err := validateRestorePaths(snapPath, dataDir)
	if err != nil {
		t.Fatalf("前置路径校验失败: %v", err)
	}
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _, err = applyStagedSnapshot(canceledCtx, paths, map[string]string{"lib-1": newMainDir}, time.Now(), testRestoreLogger())
	if err == nil {
		t.Fatal("已取消上下文执行重映射必须失败")
	}
	gotDB, err := os.ReadFile(oldDBPath)
	if err != nil || string(gotDB) != string(oldContent) {
		t.Fatalf("重映射失败后原库不应被改动: got=%q err=%v", string(gotDB), err)
	}
	if _, statErr := os.Stat(walPath); statErr != nil {
		t.Fatalf("重映射失败后原 -wal 不应被清理: %v", statErr)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatalf("读取数据目录失败: %v", err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".tmp") || strings.HasPrefix(entry.Name(), "qimeng.db.pre-restore-") {
			t.Fatalf("重映射失败后不应残留临时或保护备份文件: %s", entry.Name())
		}
	}
}

// TestRestoreSnapshotRejectsCorruptAndSHA256Mismatch 锁定损坏快照与 .sha256
// 篡改拦截：中止恢复、绝不写入或破坏目标数据目录。
func TestRestoreSnapshotRejectsCorruptAndSHA256Mismatch(t *testing.T) {
	t.Run("sha256_mismatch", func(t *testing.T) {
		snapPath := createSeededSnapshot(t, "/old/a", "/old/b")
		if err := os.WriteFile(snapPath+store.SnapshotSHA256Suffix, []byte(strings.Repeat("f", 64)+"  snap.db\n"), 0o600); err != nil {
			t.Fatalf("篡改 sidecar 失败: %v", err)
		}
		dataDir := filepath.Join(t.TempDir(), "target")
		err := runRestoreSnapshotCommand([]string{"--snapshot", snapPath, "--data-dir", dataDir}, io.Discard, testRestoreLogger())
		if !errors.Is(err, store.ErrSHA256Mismatch) {
			t.Fatalf("篡改 sidecar 期望 ErrSHA256Mismatch, 得到 %v", err)
		}
		if _, statErr := os.Stat(dataDir); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("校验失败后不应创建目标目录: %v", statErr)
		}
	})

	t.Run("corrupt_sqlite", func(t *testing.T) {
		snapPath := createSeededSnapshot(t, "/old/a", "/old/b")
		// 移除 sidecar 后截断快照，确保 integrity_check 独立兜底拦截。
		if err := os.Remove(snapPath + store.SnapshotSHA256Suffix); err != nil {
			t.Fatalf("删除 sidecar 失败: %v", err)
		}
		if err := os.Truncate(snapPath, 16); err != nil {
			t.Fatalf("截断快照失败: %v", err)
		}
		dataDir := filepath.Join(t.TempDir(), "target")
		err := runRestoreSnapshotCommand([]string{"--snapshot", snapPath, "--data-dir", dataDir}, io.Discard, testRestoreLogger())
		if err == nil {
			t.Fatal("损坏快照必须报错中止")
		}
		if _, statErr := os.Stat(dataDir); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("损坏拦截后不应创建目标目录: %v", statErr)
		}
	})
}

// TestRestoreSnapshotValidationErrors 锁定参数校验、原地覆盖防线、未命中映射与
// 非 dry-run 新根目录不存在校验。
func TestRestoreSnapshotValidationErrors(t *testing.T) {
	snapPath := createSeededSnapshot(t, "/old/a", "/old/b")
	dataDir := t.TempDir()

	// 把快照放到 dataDir/qimeng.db 测试原地覆盖拦截。
	sameDir := t.TempDir()
	sameDB := filepath.Join(sameDir, restoreDBFileName)
	rawSnap, err := os.ReadFile(snapPath)
	if err != nil {
		t.Fatalf("读取测试快照失败: %v", err)
	}
	if err := os.WriteFile(sameDB, rawSnap, 0o600); err != nil {
		t.Fatalf("写同名目标库失败: %v", err)
	}

	missingRoot := filepath.Join(t.TempDir(), "does-not-exist")
	notADirFile := filepath.Join(t.TempDir(), "plain-file")
	if err := os.WriteFile(notADirFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("写测试文件失败: %v", err)
	}

	cases := []struct {
		name string
		args []string
	}{
		{"missing_snapshot", []string{"--data-dir", dataDir}},
		{"missing_data_dir", []string{"--snapshot", snapPath}},
		{"positional_arg", []string{"--snapshot", snapPath, "--data-dir", dataDir, "extra"}},
		{"bad_remap_format", []string{"--snapshot", snapPath, "--data-dir", dataDir, "--remap-root", "no-equals"}},
		{"duplicate_remap_old", []string{"--snapshot", snapPath, "--data-dir", dataDir, "--remap-root", "/old/a=/x", "--remap-root", "/old/a=/y"}},
		{"same_file_overwrite", []string{"--snapshot", sameDB, "--data-dir", sameDir}},
		{"unmatched_remap_rule", []string{"--snapshot", snapPath, "--data-dir", dataDir, "--remap-root", "/nonexistent=/x", "--dry-run"}},
		{"missing_target_root_dir", []string{"--snapshot", snapPath, "--data-dir", dataDir, "--remap-root", "/old/a=" + missingRoot}},
		{"target_root_is_file", []string{"--snapshot", snapPath, "--data-dir", dataDir, "--remap-root", "/old/a=" + notADirFile}},
		{"data_dir_is_file", []string{"--snapshot", snapPath, "--data-dir", notADirFile}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := runRestoreSnapshotCommand(tc.args, io.Discard, testRestoreLogger()); err == nil {
				t.Fatalf("用例 %s 期望报错，实际成功", tc.name)
			}
		})
	}
}

// TestRestoreSnapshotSetsStrictDBPermissions 验证离线恢复落盘的 qimeng.db 及保护性旧库备份
// 在 POSIX 平台下均为 0600 权限，同时保持跨平台正常恢复行为。
func TestRestoreSnapshotSetsStrictDBPermissions(t *testing.T) {
	lib1 := t.TempDir()
	lib2 := t.TempDir()
	snapPath := createSeededSnapshot(t, lib1, lib2)

	dataDir := t.TempDir()
	oldDB := filepath.Join(dataDir, restoreDBFileName)
	if err := os.WriteFile(oldDB, []byte("legacy-old-db"), 0o644); err != nil {
		t.Fatalf("写入前置旧库失败: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(oldDB, 0o644); err != nil {
			t.Fatalf("设置旧库 0644 失败: %v", err)
		}
	}

	res, err := executeRestoreSnapshot(context.Background(), restoreOptions{
		SnapshotPath: snapPath,
		DataDir:      dataDir,
	}, func() time.Time {
		return time.Date(2026, 12, 21, 15, 0, 0, 0, time.Local)
	}, testRestoreLogger())
	if err != nil {
		t.Fatalf("executeRestoreSnapshot 失败: %v", err)
	}
	if res.PreRestorePath == "" {
		t.Fatal("已有旧库时应生成保护性备份路径")
	}

	if runtime.GOOS == "windows" {
		t.Skip("Windows 不使用 POSIX 文件权限位，已验证离线恢复与旧库备份行为")
	}
	for _, p := range []string{res.TargetDBPath, res.PreRestorePath} {
		info, statErr := os.Stat(p)
		if statErr != nil {
			t.Fatalf("Stat(%s) 失败: %v", p, statErr)
		}
		if got := info.Mode().Perm(); got != restoreDBFileMode {
			t.Fatalf("恢复产物 %s 权限 = %#o, want %#o", p, got, restoreDBFileMode)
		}
	}
}
