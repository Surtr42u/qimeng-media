// vacuum_test.go：快照原子落盘、integrity_check 与 .sha256 sidecar 单测
// （真 SQLite 文件驱动，不走替身——integrity_check 的判定行为只能对真库锁定）。
package store

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// newTestConn 开一个真实 SQLite 库（迁移不必上——VACUUM INTO 只关心库文件
// 本身，与表结构无关）。
func newTestConn(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := Open(filepath.Join(t.TempDir(), "src.db"))
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// TestVacuumIntoAtomicAndSidecar 全链：VACUUM INTO 经 .tmp → integrity_check →
// .sha256 → 原子转正，落盘后无残留 .tmp，且独立完整性/摘要复检均通过。
func TestVacuumIntoAtomicAndSidecar(t *testing.T) {
	conn := newTestConn(t)
	dir := t.TempDir()
	dest := filepath.Join(dir, "snap.db")

	if err := VacuumInto(conn, dest); err != nil {
		t.Fatalf("VacuumInto 失败: %v", err)
	}
	st, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("快照未落盘: %v", err)
	}
	if st.Size() == 0 {
		t.Fatal("快照文件不应为空")
	}
	if _, err := os.Stat(dest + snapshotTempSuffix); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不应残留 .tmp 文件, stat err = %v", err)
	}
	if _, err := os.Stat(dest + SnapshotSHA256Suffix + snapshotTempSuffix); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不应残留 .sha256.tmp 文件, stat err = %v", err)
	}

	rawSidecar, err := os.ReadFile(dest + SnapshotSHA256Suffix)
	if err != nil {
		t.Fatalf("未生成 .sha256 sidecar: %v", err)
	}
	if !strings.Contains(string(rawSidecar), "  snap.db\n") {
		t.Fatalf("sidecar 格式异常: %q", string(rawSidecar))
	}

	if err := VerifySnapshotIntegrity(dest); err != nil {
		t.Fatalf("完好快照 integrity_check 不应报错: %v", err)
	}
	verified, digest, err := VerifySnapshotSHA256(dest)
	if err != nil || !verified || len(digest) != sha256HexLength {
		t.Fatalf("VerifySnapshotSHA256 = (%v, %q, %v), 期望 (true, 64hex, nil)", verified, digest, err)
	}
}

// TestVacuumIntoRefusesOverwriteExisting 绝不覆盖已有健康快照及其 .sha256：
// 目标已存在时返回 ErrSnapshotExists，原快照与原 sidecar 均纹丝不动、无残留临时文件。
func TestVacuumIntoRefusesOverwriteExisting(t *testing.T) {
	conn := newTestConn(t)
	dir := t.TempDir()
	dest := filepath.Join(dir, "healthy.db")
	sentinel := []byte("healthy-existing-snapshot")
	shaPath := dest + SnapshotSHA256Suffix
	shaSentinel := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  healthy.db\n")
	if err := os.WriteFile(dest, sentinel, 0o600); err != nil {
		t.Fatalf("写前置健康快照失败: %v", err)
	}
	if err := os.WriteFile(shaPath, shaSentinel, 0o600); err != nil {
		t.Fatalf("写前置健康 sidecar 失败: %v", err)
	}

	err := VacuumInto(conn, dest)
	if !errors.Is(err, ErrSnapshotExists) {
		t.Fatalf("覆盖已有快照 err = %v, 期望 ErrSnapshotExists", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || string(got) != string(sentinel) {
		t.Fatalf("已有健康快照被改动: got=%q err=%v", string(got), err)
	}
	gotSHA, err := os.ReadFile(shaPath)
	if err != nil || string(gotSHA) != string(shaSentinel) {
		t.Fatalf("已有健康 sidecar 不应被改动或误删: got=%q err=%v", string(gotSHA), err)
	}
	for _, tmp := range []string{dest + snapshotTempSuffix, shaPath + snapshotTempSuffix} {
		if _, err := os.Stat(tmp); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("失败后不应留下临时文件 %s: %v", tmp, err)
		}
	}
}

// TestVacuumIntoRenameFailureCleansArtifacts 模拟原子转正失败：必须清理 .tmp
// 与提前写好的 .sha256，绝不暴露半成品或孤儿 sidecar。
func TestVacuumIntoRenameFailureCleansArtifacts(t *testing.T) {
	conn := newTestConn(t)
	dest := filepath.Join(t.TempDir(), "snap.db")
	injected := errors.New("injected rename failure")

	err := vacuumInto(conn, dest, func(string, string) error { return injected })
	if !errors.Is(err, injected) {
		t.Fatalf("转正失败应传播根因, got %v", err)
	}
	for _, p := range []string{dest, dest + snapshotTempSuffix, dest + SnapshotSHA256Suffix} {
		if _, statErr := os.Stat(p); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("转正失败后不应残留 %s, stat err = %v", p, statErr)
		}
	}
}

// TestVerifySnapshotRejectsCorruptReadOnly 损坏快照（截断到 16 字节 < SQLite
// 100 字节头）必须报错；且只读校验绝不删除原文件（保护离线恢复现场）。
func TestVerifySnapshotRejectsCorruptReadOnly(t *testing.T) {
	conn := newTestConn(t)
	dest := filepath.Join(t.TempDir(), "snap.db")
	if err := VacuumInto(conn, dest); err != nil {
		t.Fatalf("前置 VacuumInto 失败: %v", err)
	}
	if err := os.Truncate(dest, 16); err != nil {
		t.Fatalf("截断快照失败: %v", err)
	}
	if err := VerifySnapshotIntegrity(dest); err == nil {
		t.Fatal("损坏快照 integrity_check 必须报错")
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("只读校验不应删除损坏快照本身: %v", err)
	}
}

// TestVerifySnapshotMissingFile 快照文件缺失必须报错：只读打开（mode=ro）
// 下缺失文件不会被建空库（空库 integrity_check 恰好是 "ok"）。
func TestVerifySnapshotMissingFile(t *testing.T) {
	if err := VerifySnapshotIntegrity(filepath.Join(t.TempDir(), "gone.db")); err == nil {
		t.Fatal("缺失快照校验必须报错（防空库误判）")
	}
}

// TestVerifySnapshotSHA256MismatchAndOptional 校验 sidecar 缺失跳过、摘要篡改
// 严格报错（ErrSHA256Mismatch）与格式非法报错。
func TestVerifySnapshotSHA256MismatchAndOptional(t *testing.T) {
	conn := newTestConn(t)
	dest := filepath.Join(t.TempDir(), "snap.db")
	if err := VacuumInto(conn, dest); err != nil {
		t.Fatalf("前置 VacuumInto 失败: %v", err)
	}
	shaPath := dest + SnapshotSHA256Suffix

	// 篡改 sidecar 摘要 → 严格报 ErrSHA256Mismatch。
	if err := os.WriteFile(shaPath, []byte(strings.Repeat("0", sha256HexLength)+"  snap.db\n"), 0o600); err != nil {
		t.Fatalf("改写 sidecar 失败: %v", err)
	}
	if _, _, err := VerifySnapshotSHA256(dest); !errors.Is(err, ErrSHA256Mismatch) {
		t.Fatalf("摘要不匹配 err = %v, 期望 ErrSHA256Mismatch", err)
	}

	// 格式非法 sidecar → 报错。
	if err := os.WriteFile(shaPath, []byte("not-a-sha256\n"), 0o600); err != nil {
		t.Fatalf("改写非法 sidecar 失败: %v", err)
	}
	if _, _, err := VerifySnapshotSHA256(dest); err == nil {
		t.Fatal("格式非法 sidecar 必须报错")
	}

	// 移除 sidecar → 返回 verified=false, err=nil（兼容旧快照）。
	if err := os.Remove(shaPath); err != nil {
		t.Fatalf("删除 sidecar 失败: %v", err)
	}
	verified, digest, err := VerifySnapshotSHA256(dest)
	if err != nil || verified || digest != "" {
		t.Fatalf("无 sidecar 时 VerifySnapshotSHA256 = (%v, %q, %v), 期望 (false, \"\", nil)", verified, digest, err)
	}
}

// TestVacuumIntoSetsStrictPermissions 验证快照本体与 .sha256 sidecar 在 POSIX 平台下
// 均落盘为 0600 权限，且在 Windows 平台正常完成快照与校验。
func TestVacuumIntoSetsStrictPermissions(t *testing.T) {
	conn := newTestConn(t)
	dest := filepath.Join(t.TempDir(), "snap-perm.db")

	if err := VacuumInto(conn, dest); err != nil {
		t.Fatalf("VacuumInto 失败: %v", err)
	}
	if err := VerifySnapshotIntegrity(dest); err != nil {
		t.Fatalf("快照完整性校验失败: %v", err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不使用 POSIX 文件权限位，已验证快照生成与完整性校验")
	}

	for _, p := range []string{dest, dest + SnapshotSHA256Suffix} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("Stat(%s) 失败: %v", p, err)
		}
		if got := info.Mode().Perm(); got != dbFileMode {
			t.Fatalf("快照产物 %s 权限 = %#o, want %#o", p, got, dbFileMode)
		}
	}
}
