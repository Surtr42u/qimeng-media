package subtitle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateSidecarsSuccessAndConflictWarning(t *testing.T) {
	parent := t.TempDir()
	libRoot := filepath.Join(parent, "视频库")
	if err := os.MkdirAll(filepath.Join(libRoot, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldAsset := filepath.Join(libRoot, "sub", "clip_v1.mp4")
	newAsset := filepath.Join(libRoot, "sub", "clip_v2.mkv")
	subDir, err := Dir(libRoot, oldAsset)
	if err != nil {
		t.Fatalf("Dir 失败: %v", err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "clip_v1.zh.ass"), []byte("zh-sub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "clip_v1.en.srt"), []byte("en-old"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 制造一条冲突目标字幕：绝不得被覆盖。
	if err := os.WriteFile(filepath.Join(subDir, "clip_v2.en.srt"), []byte("en-existing"), 0o644); err != nil {
		t.Fatal(err)
	}

	moved, warnings := MigrateSidecars(libRoot, oldAsset, newAsset)
	if len(moved) != 1 || moved[0] != "clip_v2.zh.ass" {
		t.Fatalf("期望迁移 clip_v2.zh.ass，实际 moved=%v warnings=%v", moved, warnings)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "clip_v2.en.srt") {
		t.Fatalf("期望冲突告警包含 clip_v2.en.srt，实际 warnings=%v", warnings)
	}
	if _, err := os.Stat(filepath.Join(subDir, "clip_v2.zh.ass")); err != nil {
		t.Fatalf("目标中文字幕未落位: %v", err)
	}
	if _, err := os.Stat(filepath.Join(subDir, "clip_v1.zh.ass")); !os.IsNotExist(err) {
		t.Fatalf("旧中文字幕应已移走: err=%v", err)
	}
	// 冲突目标未被覆盖且原字幕保留。
	gotExisting, err := os.ReadFile(filepath.Join(subDir, "clip_v2.en.srt"))
	if err != nil || string(gotExisting) != "en-existing" {
		t.Fatalf("冲突目标字幕被意外覆盖: got=%q err=%v", string(gotExisting), err)
	}
	if _, err := os.Stat(filepath.Join(subDir, "clip_v1.en.srt")); err != nil {
		t.Fatalf("冲突原字幕不应被删除: %v", err)
	}
}

func TestMigrateSidecarsSameStemExtensionChangeIsNoOp(t *testing.T) {
	parent := t.TempDir()
	libRoot := filepath.Join(parent, "lib")
	oldAsset := filepath.Join(libRoot, "movie.mp4")
	newAsset := filepath.Join(libRoot, "movie.mkv")
	subDir, err := Dir(libRoot, oldAsset)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "movie.zh.ass"), []byte("same-stem"), 0o644); err != nil {
		t.Fatal(err)
	}
	moved, warnings := MigrateSidecars(libRoot, oldAsset, newAsset)
	if len(moved) != 0 || len(warnings) != 0 {
		t.Fatalf("同 stem 换扩展名应为 no-op: moved=%v warnings=%v", moved, warnings)
	}
	if _, err := os.Stat(filepath.Join(subDir, "movie.zh.ass")); err != nil {
		t.Fatalf("同 stem 字幕应原地保留: %v", err)
	}
}

func TestRollbackMigratedPairsRestoresSidecars(t *testing.T) {
	parent := t.TempDir()
	libA := filepath.Join(parent, "libA")
	libB := filepath.Join(parent, "libB")
	oldAsset := filepath.Join(libA, "dir1", "a.mp4")
	newAsset := filepath.Join(libB, "dir2", "b.mp4")
	oldSubDir, err := Dir(libA, oldAsset)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(oldSubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldSub := filepath.Join(oldSubDir, "a.zh.ass")
	if err := os.WriteFile(oldSub, []byte("sub-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	moved, pairs, warnings := MigrateSidecarsWithPairs(libA, oldAsset, libB, newAsset)
	if len(moved) != 1 || len(pairs) != 1 || len(warnings) != 0 {
		t.Fatalf("跨库迁移字幕异常: moved=%v pairs=%v warnings=%v", moved, pairs, warnings)
	}
	if errs := RollbackMigratedPairs(pairs); len(errs) != 0 {
		t.Fatalf("回滚已迁移字幕失败: %v", errs)
	}
	got, err := os.ReadFile(oldSub)
	if err != nil || string(got) != "sub-payload" {
		t.Fatalf("字幕未回滚到原路径: got=%q err=%v", string(got), err)
	}
	if _, err := os.Stat(pairs[0].NewPath); !os.IsNotExist(err) {
		t.Fatalf("回滚后目标字幕应已移除: err=%v", err)
	}
}
