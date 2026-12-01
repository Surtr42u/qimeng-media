package thumbnail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultOrphanMinAge 是孤儿对账默认宽限窗（5 分钟）：任何修改时间晚于
	// snapshotAt - DefaultOrphanMinAge 的文件或临时件一律视为新鲜写入而跳过，
	// 从根上避免与新入库资产及原子落盘竞态误删。
	DefaultOrphanMinAge = 5 * time.Minute
	// reconcileDirBatchSize 限制单次 ReadDir 条目数，防止历史大目录一次读爆内存。
	reconcileDirBatchSize = 256
	// reconcileMaxDepth 是 thumbs/ 下允许递归下钻的最大目录深度（单位：层数）：
	// 受管缩略图布局仅有 0 层（历史扁平）与 1 层（<2hex>/<file>、<64hex>/<file>），
	// 上限 2 为历史兼容留 1 层余量；超过此深度的异常嵌套子树不继续下钻并视作保留项，
	// 保证遍历严格有界且绝不误删非预期深层目录内的文件。
	reconcileMaxDepth = 2
)

// ReconcileOptions 控制全量孤儿缩略图缓存对账行为。
type ReconcileOptions struct {
	// DryRun 为 true 时仅只读估算，不删除任何文件或空目录。
	DryRun bool
	// SnapshotAt 是调用方开始枚举有效资产快照的时刻；零值回落 time.Now()。
	SnapshotAt time.Time
	// MinAge 是快照时刻之前的额外宽限窗；0 使用 DefaultOrphanMinAge（5 分钟），
	// 负值表示零额外宽限窗（仅避让晚于 SnapshotAt 的写入，供精确测试使用）。
	MinAge time.Duration
}

// ReconcileReport 是单次全量孤儿缓存对账的结构化统计结果。
// DryRun=true 时 DeletedFiles/DeletedBytes/EmptyDirsRemoved 恒为 0，
// OrphanFiles/OrphanBytes/LegacyFlatFiles 反映本次估算出的可回收孤儿规模。
type ReconcileReport struct {
	ScannedFiles       int64
	OrphanFiles        int64
	OrphanBytes        int64
	DeletedFiles       int64
	DeletedBytes       int64
	SkippedActiveFiles int64
	SkippedFreshFiles  int64
	LegacyFlatFiles    int64
	EmptyDirsRemoved   int64
}

type reconcileState struct {
	thumbsRoot string
	validFiles map[string]struct{}
	validDirs  map[string]struct{}
	cutoff     time.Time
	dryRun     bool
	report     ReconcileReport
}

// ReconcileOrphans 限定在 dataDir/thumbs/ 根内（Go os.Root）对账并安全清理孤儿缓存：
//   - 永不按数量上限驱逐 validRelPaths 内的有效缓存，绝不跟随符号链接或触碰媒体原件；
//   - 仅清理确认失效的历史扁平文件、旧版本/过期缓存、超时孤儿临时件及变空的孤儿目录；
//   - 删除前同时避让 Generator 当前在途租约（budget + generating）与快照宽限窗内的新鲜文件。
func (g *Generator) ReconcileOrphans(ctx context.Context, validRelPaths map[string]struct{}, opts ReconcileOptions) (report ReconcileReport, retErr error) {
	if err := ctx.Err(); err != nil {
		return ReconcileReport{}, err
	}
	g.initLifecycle()
	thumbsDir := filepath.Clean(filepath.Join(g.dataDir, thumbsDirName))
	fi, err := os.Lstat(thumbsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return ReconcileReport{}, nil
	}
	if err != nil {
		return ReconcileReport{}, fmt.Errorf("检查缩略图根目录: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return ReconcileReport{}, errors.New("thumbnail: thumbs 目录不可为符号链接或非目录")
	}

	root, err := os.OpenRoot(thumbsDir)
	if err != nil {
		return ReconcileReport{}, fmt.Errorf("打开缩略图安全根: %w", err)
	}
	defer func() {
		retErr = errors.Join(retErr, root.Close())
	}()

	state := newReconcileState(thumbsDir, validRelPaths, opts)
	if _, _, err := g.reconcileDir(ctx, root, "", 0, state); err != nil {
		return state.report, err
	}
	return state.report, nil
}

func newReconcileState(thumbsRoot string, validRelPaths map[string]struct{}, opts ReconcileOptions) *reconcileState {
	snapshotAt := opts.SnapshotAt
	if snapshotAt.IsZero() {
		snapshotAt = time.Now()
	}
	minAge := opts.MinAge
	switch {
	case minAge == 0:
		minAge = DefaultOrphanMinAge
	case minAge < 0:
		minAge = 0
	}
	validFiles := make(map[string]struct{}, len(validRelPaths))
	validDirs := make(map[string]struct{}, len(validRelPaths))
	for raw := range validRelPaths {
		rel := path.Clean(strings.TrimPrefix(filepath.ToSlash(raw), "/"))
		if rel == "." || rel == "" || strings.HasPrefix(rel, "..") {
			continue
		}
		validFiles[rel] = struct{}{}
		for d := path.Dir(rel); d != "." && d != "/"; d = path.Dir(d) {
			validDirs[d] = struct{}{}
		}
	}
	return &reconcileState{
		thumbsRoot: thumbsRoot,
		validFiles: validFiles,
		validDirs:  validDirs,
		cutoff:     snapshotAt.Add(-minAge),
		dryRun:     opts.DryRun,
	}
}

func (g *Generator) reconcileDir(ctx context.Context, root *os.Root, relDir string, depth int, state *reconcileState) (keptEntries int, removedFiles int, err error) {
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	names, err := readRootDirNames(root, relDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return keptEntries, removedFiles, err
		}
		relSlash := name
		if relDir != "" {
			relSlash = relDir + "/" + name
		}
		kept, removed, err := g.reconcileEntry(ctx, root, relDir, name, relSlash, depth, state)
		if err != nil {
			return keptEntries, removedFiles, err
		}
		keptEntries += kept
		removedFiles += removed
	}
	return keptEntries, removedFiles, nil
}

func (g *Generator) reconcileEntry(ctx context.Context, root *os.Root, relDir, name, relSlash string, depth int, state *reconcileState) (kept int, removed int, err error) {
	info, err := root.Lstat(relSlash)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		g.log().Warn("读取缩略图目录项失败，已跳过", "err", err)
		return 1, 0, nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		g.log().Warn("跳过缩略图目录内的符号链接（禁止跟随）")
		return 1, 0, nil
	}
	if info.IsDir() {
		return g.reconcileSubdir(ctx, root, relSlash, depth, info, state)
	}
	if !info.Mode().IsRegular() {
		return 1, 0, nil
	}
	return g.reconcileFile(root, relDir, name, relSlash, info, state)
}

func (g *Generator) reconcileSubdir(ctx context.Context, root *os.Root, relSlash string, depth int, info fs.FileInfo, state *reconcileState) (int, int, error) {
	if depth >= reconcileMaxDepth {
		g.log().Warn("跳过超出深度上限的缩略图子目录（有界遍历保护）", "maxDepth", reconcileMaxDepth)
		return 1, 0, nil
	}
	subKept, subRemoved, err := g.reconcileDir(ctx, root, relSlash, depth+1, state)
	if err != nil {
		return 1, 0, err
	}
	if subKept > 0 {
		return 1, 0, nil
	}
	if _, validDir := state.validDirs[relSlash]; validDir {
		return 1, 0, nil
	}
	if g.isDirActive(state.thumbsRoot, relSlash) {
		return 1, 0, nil
	}
	// 原本即为空目录且晚于宽限窗：可能是并发创建尚未写文件的目录，暂保留。
	if subRemoved == 0 && !info.ModTime().Before(state.cutoff) {
		return 1, 0, nil
	}
	if state.dryRun {
		return 1, 0, nil
	}
	if g.isDirActive(state.thumbsRoot, relSlash) {
		return 1, 0, nil
	}
	if err := root.Remove(relSlash); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, 1, nil
		}
		return 1, 0, nil
	}
	state.report.EmptyDirsRemoved++
	return 0, 1, nil
}

func (g *Generator) reconcileFile(root *os.Root, relDir, name, relSlash string, info fs.FileInfo, state *reconcileState) (int, int, error) {
	state.report.ScannedFiles++
	if _, valid := state.validFiles[relSlash]; valid {
		return 1, 0, nil
	}
	if !isManagedThumbFile(name) {
		return 1, 0, nil
	}
	if g.isTargetOrDirActive(state.thumbsRoot, relSlash, relDir) {
		state.report.SkippedActiveFiles++
		return 1, 0, nil
	}
	if !info.ModTime().Before(state.cutoff) {
		state.report.SkippedFreshFiles++
		return 1, 0, nil
	}
	size := info.Size()
	state.report.OrphanFiles++
	state.report.OrphanBytes += size
	if relDir == "" {
		state.report.LegacyFlatFiles++
	}
	if state.dryRun {
		return 1, 0, nil
	}
	if g.isTargetOrDirActive(state.thumbsRoot, relSlash, relDir) {
		state.report.OrphanFiles--
		state.report.OrphanBytes -= size
		if relDir == "" {
			state.report.LegacyFlatFiles--
		}
		state.report.SkippedActiveFiles++
		return 1, 0, nil
	}
	if err := root.Remove(relSlash); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, 1, nil
		}
		g.log().Warn("删除孤儿缩略图失败，留待下轮重试", "err", err)
		return 1, 0, nil
	}
	state.report.DeletedFiles++
	state.report.DeletedBytes += size
	return 0, 1, nil
}

func readRootDirNames(root *os.Root, relDir string) ([]string, error) {
	openPath := "."
	if relDir != "" {
		openPath = relDir
	}
	f, err := root.Open(openPath)
	if err != nil {
		return nil, err
	}
	var names []string
	for {
		batch, readErr := f.ReadDir(reconcileDirBatchSize)
		for _, entry := range batch {
			names = append(names, entry.Name())
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, errors.Join(readErr, f.Close())
		}
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return names, nil
}

func isManagedThumbFile(name string) bool {
	if strings.HasPrefix(name, ".qimeng-") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".webp", ".jpg", ".jpeg", ".png", ".tmp":
		return true
	default:
		return false
	}
}

func (g *Generator) isTargetOrDirActive(thumbsRoot, relFile, relDir string) bool {
	return g.activeMatch(thumbsRoot, func(activeRel string) bool {
		if activeRel == relFile {
			return true
		}
		return relDir != "" && strings.HasPrefix(activeRel, relDir+"/")
	})
}

func (g *Generator) isDirActive(thumbsRoot, relDir string) bool {
	prefix := relDir + "/"
	return g.activeMatch(thumbsRoot, func(activeRel string) bool {
		return strings.HasPrefix(activeRel, prefix)
	})
}

func (g *Generator) activeMatch(thumbsRoot string, match func(activeRel string) bool) bool {
	checkKeys := func(keys []string) bool {
		for _, abs := range keys {
			rel, err := filepath.Rel(thumbsRoot, filepath.Clean(abs))
			if err != nil {
				continue
			}
			relSlash := filepath.ToSlash(rel)
			if relSlash == "." || strings.HasPrefix(relSlash, "..") {
				continue
			}
			if match(relSlash) {
				return true
			}
		}
		return false
	}
	if g.budget != nil && checkKeys(g.budget.snapshotKeys()) {
		return true
	}
	if g.generating != nil && checkKeys(g.generating.snapshotKeys()) {
		return true
	}
	return false
}

func (g *Generator) log() *slog.Logger {
	if g.logger != nil {
		return g.logger
	}
	return slog.Default()
}
