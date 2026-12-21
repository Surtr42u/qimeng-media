// restore.go：qimeng-server restore-snapshot 离线恢复子命令（Phase 1 D-03）。
//
// 用法：
//
//	qimeng-server restore-snapshot --snapshot <path/to/qimeng-*.db> --data-dir <dir> [--remap-root <old>=<new> ...] [--dry-run]
//
// 本命令只在服务端停服后的本机离线执行，不启动 HTTP 服务、不触发扫描：
//  1. 校验参数与目标数据目录无冲突（拒绝原地覆盖快照本身）；
//  2. 若存在同路径 .sha256 sidecar 则严格比对摘要，不匹配立即中止；
//  3. 只读打开快照执行全量 PRAGMA integrity_check，损坏立即中止；
//  4. 解析并校验 --remap-root 映射（非 dry-run 时校验新根路径存在且为目录）；
//  5. --dry-run 仅打印核验摘要与根路径映射预览，零写入；
//  6. 正式执行先将新库拷贝到目标目录暂存副本；若有 --remap-root，则在触碰原有
//     qimeng.db 前先对暂存副本单事务完成 libraries.root_path 更新与 WAL checkpoint
//     （重映射失败零触碰旧库）；再把已有 qimeng.db 保护性备份为
//     qimeng.db.pre-restore-<timestamp>、清理残留 -wal/-shm，最后原子转正新
//     qimeng.db 并输出恢复后核验摘要。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"qimeng-media/server/internal/store"
)

const (
	// restoreSnapshotCommand 是离线恢复子命令名（main 在 flag.Parse 前按首参数分发）。
	restoreSnapshotCommand = "restore-snapshot"
	// restoreDBFileName 是 DataDir 下的默认 SQLite 数据库文件名。
	restoreDBFileName = "qimeng.db"
	// restoreTimeLayout 是保护性备份后缀的本地时间戳格式（与 backup.Manager 同口径）。
	restoreTimeLayout = "20060102-150405"
	// restoreDataDirMode 是首次创建目标数据目录时的权限（与 main.go 创建 DataDir 一致）。
	restoreDataDirMode fs.FileMode = 0o755
	// restoreDBFileMode 是恢复落盘的主库文件与保护性旧库备份的权限（仅属主可读写，
	// 与 store 包主库/快照 0600 边界一致）。
	restoreDBFileMode fs.FileMode = 0o600
	// maxPreRestoreCollisionRetries 同秒多次恢复时的保护性备份序号重试上限。
	maxPreRestoreCollisionRetries = 100
)

// stringSliceFlag 支持重复传入同一 CLI 参数（如多次 --remap-root）。
type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(value string) error {
	*s = append(*s, value)
	return nil
}

// restoreOptions 是 restore-snapshot 解析后的全部输入参数。
type restoreOptions struct {
	SnapshotPath string
	DataDir      string
	RemapRules   []rootRemapRule
	DryRun       bool
}

// resolvedRestorePaths 是参数绝对化与冲突预检后的路径集合。
type resolvedRestorePaths struct {
	SnapshotAbs  string
	DataDirAbs   string
	TargetDBPath string
	ExistingDB   bool
}

// restoreResult 是 dry-run 预览或正式恢复后的结构化结果，供输出报表与单测断言。
type restoreResult struct {
	DryRun          bool
	SnapshotPath    string
	TargetDBPath    string
	PreRestorePath  string
	WillBackupOldDB bool
	SHA256Verified  bool
	SHA256Digest    string
	Remaps          []libraryRemapPreview
	Summary         store.SnapshotSummary
}

// runRestoreSnapshotCommand 执行 restore-snapshot 子命令并把核验摘要写到 stdout。
func runRestoreSnapshotCommand(args []string, stdout io.Writer, logger *slog.Logger) error {
	opts, err := parseRestoreArgs(args)
	if err != nil {
		return err
	}
	res, err := executeRestoreSnapshot(context.Background(), opts, time.Now, logger)
	if err != nil {
		return err
	}
	return writeRestoreReport(stdout, &res)
}

// parseRestoreArgs 解析 restore-snapshot 命令行参数（支持 -flag 与 --flag）。
func parseRestoreArgs(args []string) (restoreOptions, error) {
	flagSet := flag.NewFlagSet(restoreSnapshotCommand, flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	snapshotPath := flagSet.String("snapshot", "", "待恢复的 SQLite 快照文件路径（必填）")
	dataDir := flagSet.String("data-dir", "", "目标数据目录路径（必填，将恢复到其下 qimeng.db）")
	dryRun := flagSet.Bool("dry-run", false, "仅校验快照并预览恢复摘要与路径映射，不写入任何文件")
	var rawRemaps stringSliceFlag
	flagSet.Var(&rawRemaps, "remap-root", "库根路径重映射 <old>=<new>（可重复传入多个）")

	if err := flagSet.Parse(args); err != nil {
		return restoreOptions{}, fmt.Errorf("参数解析失败（用法: qimeng-server %s --snapshot <db> --data-dir <dir> [--remap-root <old>=<new> ...] [--dry-run]）: %w", restoreSnapshotCommand, err)
	}
	if flagSet.NArg() != 0 {
		return restoreOptions{}, errors.New("restore-snapshot 不接受位置参数")
	}
	snap := strings.TrimSpace(*snapshotPath)
	dir := strings.TrimSpace(*dataDir)
	if snap == "" {
		return restoreOptions{}, errors.New("缺少必填参数 --snapshot")
	}
	if dir == "" {
		return restoreOptions{}, errors.New("缺少必填参数 --data-dir")
	}
	rules, err := parseRootRemapRules(rawRemaps)
	if err != nil {
		return restoreOptions{}, err
	}
	return restoreOptions{
		SnapshotPath: snap,
		DataDir:      dir,
		RemapRules:   rules,
		DryRun:       *dryRun,
	}, nil
}

// executeRestoreSnapshot 编排快照核验、路径重映射规划、暂存副本重映射、保护性备份、
// 原子替换与恢复后校验；任何前置校验或重映射失败均在触碰已有 qimeng.db 前中止。
func executeRestoreSnapshot(ctx context.Context, opts restoreOptions, nowFn func() time.Time, logger *slog.Logger) (restoreResult, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if nowFn == nil {
		nowFn = time.Now
	}

	paths, err := validateRestorePaths(opts.SnapshotPath, opts.DataDir)
	if err != nil {
		return restoreResult{}, err
	}
	shaVerified, shaDigest, err := store.VerifySnapshotSHA256(paths.SnapshotAbs)
	if err != nil {
		return restoreResult{}, fmt.Errorf("快照 SHA-256 校验失败: %w", err)
	}
	if err := store.VerifySnapshotIntegrity(paths.SnapshotAbs); err != nil {
		return restoreResult{}, fmt.Errorf("快照完整性校验失败: %w", err)
	}
	preSummary, err := store.InspectSnapshotSummary(ctx, paths.SnapshotAbs)
	if err != nil {
		return restoreResult{}, fmt.Errorf("读取快照业务摘要失败: %w", err)
	}

	remaps, updates, err := planLibraryRootRemaps(preSummary.Libraries, opts.RemapRules)
	if err != nil {
		return restoreResult{}, err
	}
	if !opts.DryRun {
		if err := validateRemappedTargetDirs(remaps); err != nil {
			return restoreResult{}, err
		}
	}

	res := restoreResult{
		DryRun:          opts.DryRun,
		SnapshotPath:    paths.SnapshotAbs,
		TargetDBPath:    paths.TargetDBPath,
		WillBackupOldDB: paths.ExistingDB,
		SHA256Verified:  shaVerified,
		SHA256Digest:    shaDigest,
		Remaps:          remaps,
		Summary:         preSummary,
	}
	if opts.DryRun {
		return res, nil
	}

	preRestorePath, postSummary, err := applyStagedSnapshot(ctx, paths, updates, nowFn(), logger)
	if err != nil {
		return restoreResult{}, err
	}
	res.PreRestorePath = preRestorePath
	res.Summary = postSummary
	return res, nil
}

// validateRestorePaths 校验快照存在且为普通文件、目标目录无类型冲突且目标库不与
// 快照为同一文件。本函数严格只读。
func validateRestorePaths(snapshotPath, dataDir string) (resolvedRestorePaths, error) {
	snapshotAbs, err := filepath.Abs(snapshotPath)
	if err != nil {
		return resolvedRestorePaths{}, fmt.Errorf("解析快照绝对路径失败: %w", err)
	}
	dataDirAbs, err := filepath.Abs(dataDir)
	if err != nil {
		return resolvedRestorePaths{}, fmt.Errorf("解析数据目录绝对路径失败: %w", err)
	}

	snapInfo, err := os.Stat(snapshotAbs)
	if err != nil {
		return resolvedRestorePaths{}, fmt.Errorf("快照文件不可访问 %s: %w", snapshotAbs, err)
	}
	if !snapInfo.Mode().IsRegular() {
		return resolvedRestorePaths{}, fmt.Errorf("快照路径不是普通文件: %s", snapshotAbs)
	}

	dirInfo, dirErr := os.Stat(dataDirAbs)
	if dirErr == nil && !dirInfo.IsDir() {
		return resolvedRestorePaths{}, fmt.Errorf("--data-dir 已存在但不是目录: %s", dataDirAbs)
	}
	if dirErr != nil && !errors.Is(dirErr, fs.ErrNotExist) {
		return resolvedRestorePaths{}, fmt.Errorf("检查数据目录 %s 失败: %w", dataDirAbs, dirErr)
	}

	targetDBPath := filepath.Join(dataDirAbs, restoreDBFileName)
	if filepath.Clean(snapshotAbs) == filepath.Clean(targetDBPath) {
		return resolvedRestorePaths{}, fmt.Errorf("快照路径与目标数据库路径相同，拒绝原地覆盖: %s", targetDBPath)
	}

	targetInfo, targetErr := os.Stat(targetDBPath)
	if targetErr != nil && !errors.Is(targetErr, fs.ErrNotExist) {
		return resolvedRestorePaths{}, fmt.Errorf("检查目标数据库 %s 失败: %w", targetDBPath, targetErr)
	}
	existingDB := targetErr == nil
	if existingDB {
		if targetInfo.IsDir() {
			return resolvedRestorePaths{}, fmt.Errorf("目标数据库路径是目录而非文件: %s", targetDBPath)
		}
		if os.SameFile(snapInfo, targetInfo) {
			return resolvedRestorePaths{}, fmt.Errorf("快照文件与目标数据库指向同一物理文件，拒绝原地覆盖: %s", targetDBPath)
		}
	}

	return resolvedRestorePaths{
		SnapshotAbs:  snapshotAbs,
		DataDirAbs:   dataDirAbs,
		TargetDBPath: targetDBPath,
		ExistingDB:   existingDB,
	}, nil
}

// applyStagedSnapshot 在触碰已有 qimeng.db 之前先暂存并完成重映射，确认终态
// 完备后再保护性备份旧库、清理旧 -wal/-shm 并原子 Rename 切换；避免重映射失败
// 留下半恢复的未重映射 qimeng.db。
func applyStagedSnapshot(
	ctx context.Context,
	paths resolvedRestorePaths,
	updates map[string]string,
	now time.Time,
	logger *slog.Logger,
) (string, store.SnapshotSummary, error) {
	if err := os.MkdirAll(paths.DataDirAbs, restoreDataDirMode); err != nil {
		return "", store.SnapshotSummary{}, fmt.Errorf("创建目标数据目录 %s 失败: %w", paths.DataDirAbs, err)
	}
	stagedPath, err := stageSnapshotCopy(paths.SnapshotAbs, paths.DataDirAbs)
	if err != nil {
		return "", store.SnapshotSummary{}, err
	}

	var postSummary store.SnapshotSummary
	if len(updates) > 0 {
		postSummary, err = store.RemapLibraryRoots(ctx, stagedPath, updates)
		if err != nil {
			return "", store.SnapshotSummary{}, cleanupStagedOnFailure(fmt.Errorf("暂存副本根路径重映射失败（原库未受影响）: %w", err), stagedPath)
		}
		if err := removeSQLiteSidecars(stagedPath); err != nil {
			return "", store.SnapshotSummary{}, cleanupStagedOnFailure(err, stagedPath)
		}
	}

	preRestorePath, err := swapIntoTargetDB(stagedPath, paths, now, logger)
	if err != nil {
		return "", store.SnapshotSummary{}, err
	}

	if len(updates) == 0 {
		postSummary, err = store.InspectSnapshotSummary(ctx, paths.TargetDBPath)
		if err != nil {
			if preRestorePath != "" {
				return "", store.SnapshotSummary{}, fmt.Errorf("恢复后只读核验失败（旧库保护性备份位于 %s）: %w", preRestorePath, err)
			}
			return "", store.SnapshotSummary{}, fmt.Errorf("恢复后只读核验失败: %w", err)
		}
	}
	return preRestorePath, postSummary, nil
}

// swapIntoTargetDB 执行「旧库保护性改名备份 → 清理旧 -wal/-shm → 原子 Rename 转正」；
// 任一步失败尽力回滚旧库并清理暂存副本。
func swapIntoTargetDB(stagedPath string, paths resolvedRestorePaths, now time.Time, logger *slog.Logger) (string, error) {
	var preRestorePath string
	if paths.ExistingDB {
		var err error
		preRestorePath, err = nextPreRestorePath(paths.TargetDBPath, now)
		if err != nil {
			return "", cleanupStagedOnFailure(err, stagedPath)
		}
		if err := os.Rename(paths.TargetDBPath, preRestorePath); err != nil {
			return "", cleanupStagedOnFailure(fmt.Errorf("保护性备份已有数据库到 %s 失败: %w", preRestorePath, err), stagedPath)
		}
		tightenRestoreFilePermission(preRestorePath, logger)
	}

	if err := removeSQLiteSidecars(paths.TargetDBPath); err != nil {
		rbErr := rollbackPreRestore(preRestorePath, paths.TargetDBPath, logger)
		return "", errors.Join(cleanupStagedOnFailure(err, stagedPath), rbErr)
	}
	// 转正前显式将已关闭句柄的暂存库收紧为 0600，确保落地后的 qimeng.db 全链路一致。
	tightenRestoreFilePermission(stagedPath, logger)
	if err := os.Rename(stagedPath, paths.TargetDBPath); err != nil {
		rbErr := rollbackPreRestore(preRestorePath, paths.TargetDBPath, logger)
		return "", errors.Join(cleanupStagedOnFailure(fmt.Errorf("原子落盘新数据库 %s 失败: %w", paths.TargetDBPath, err), stagedPath), rbErr)
	}
	return preRestorePath, nil
}

// tightenRestoreFilePermission 尽力将恢复落盘或保护性备份的数据库文件收紧为 0600；
// 文件系统不支持时仅记 Warn 降级，不阻断离线恢复流程。
func tightenRestoreFilePermission(path string, logger *slog.Logger) {
	if err := os.Chmod(path, restoreDBFileMode); err != nil && !errors.Is(err, fs.ErrNotExist) {
		if logger != nil {
			logger.Warn("收紧恢复数据库文件权限失败（已降级继续）", "path", path, "mode", restoreDBFileMode, "error", err)
		}
	}
}

// stageSnapshotCopy 把源快照流式复制到目标数据目录内的独占临时文件并 Sync 落盘，
// 确保后续 os.Rename 处于同一目录/文件系统实现原子替换，且复制失败不碰旧库。
func stageSnapshotCopy(snapshotAbs, dataDirAbs string) (stagedPath string, err error) {
	src, openErr := os.Open(snapshotAbs)
	if openErr != nil {
		return "", fmt.Errorf("打开源快照 %s 失败: %w", snapshotAbs, openErr)
	}
	defer func() {
		if closeErr := src.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("关闭源快照 %s 失败: %w", snapshotAbs, closeErr)
		}
	}()

	tmpFile, tmpErr := os.CreateTemp(dataDirAbs, restoreDBFileName+".restore-*.tmp")
	if tmpErr != nil {
		return "", fmt.Errorf("创建恢复临时文件失败: %w", tmpErr)
	}
	stagedPath = tmpFile.Name()

	copyErr := copyAndSyncFile(src, tmpFile)
	closeErr := tmpFile.Close()
	if copyErr != nil || closeErr != nil {
		cause := errors.Join(copyErr, closeErr)
		return "", cleanupStagedOnFailure(fmt.Errorf("暂存快照副本失败: %w", cause), stagedPath)
	}
	return stagedPath, nil
}

// copyAndSyncFile 流式复制文件内容并 Sync 落盘（os.CreateTemp 在 POSIX 下已默认
// 使用 0600 权限，且避免在 Windows 打开句柄上调用 Chmod）。
func copyAndSyncFile(src io.Reader, dst *os.File) error {
	if _, err := io.Copy(dst, src); err != nil {
		return err
	}
	return dst.Sync()
}

// nextPreRestorePath 生成不覆盖已有文件的 qimeng.db.pre-restore-<timestamp> 路径。
func nextPreRestorePath(targetDBPath string, now time.Time) (string, error) {
	base := targetDBPath + ".pre-restore-" + now.Local().Format(restoreTimeLayout)
	_, err := os.Stat(base)
	if errors.Is(err, fs.ErrNotExist) {
		return base, nil
	}
	if err != nil {
		return "", fmt.Errorf("检查保护性备份路径 %s 失败: %w", base, err)
	}
	for i := 1; i <= maxPreRestoreCollisionRetries; i++ {
		candidate := fmt.Sprintf("%s-%d", base, i)
		_, statErr := os.Stat(candidate)
		if errors.Is(statErr, fs.ErrNotExist) {
			return candidate, nil
		}
		if statErr != nil {
			return "", fmt.Errorf("检查保护性备份路径 %s 失败: %w", candidate, statErr)
		}
	}
	return "", fmt.Errorf("无法生成不冲突的保护性备份文件名: %s", base)
}

// removeSQLiteSidecars 清理指定库路径残留的 -wal 与 -shm，防止跨版本 WAL 混用。
func removeSQLiteSidecars(dbPath string) error {
	for _, suffix := range []string{"-wal", "-shm"} {
		p := dbPath + suffix
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("清理残留 SQLite 伴生文件 %s 失败: %w", p, err)
		}
	}
	return nil
}

// rollbackPreRestore 在保护性备份后发生故障时尝试把旧库改回原名。
func rollbackPreRestore(preRestorePath, targetDBPath string, logger *slog.Logger) error {
	if preRestorePath == "" {
		return nil
	}
	if err := os.Rename(preRestorePath, targetDBPath); err != nil {
		logger.Error("回滚旧库失败，请手动从保护性备份恢复", "backup", preRestorePath, "target", targetDBPath, "error", err)
		return fmt.Errorf("回滚旧库 %s → %s 失败: %w", preRestorePath, targetDBPath, err)
	}
	return nil
}

// cleanupStagedOnFailure 清理暂存库文件及其可能残留的 -wal/-shm，把删除失败并入错误链。
func cleanupStagedOnFailure(cause error, stagedPath string) error {
	errs := []error{cause}
	for _, p := range []string{stagedPath, stagedPath + "-wal", stagedPath + "-shm"} {
		if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("清理临时文件 %s 失败: %w", p, rmErr))
		}
	}
	return errors.Join(errs...)
}

// writeRestoreReport 输出人读恢复预览或恢复后核验摘要。
func writeRestoreReport(w io.Writer, res *restoreResult) error {
	modeLine := "恢复模式: 已完成正式恢复"
	if res.DryRun {
		modeLine = "恢复模式: DRY-RUN（仅校验与预览，未修改任何文件）"
	}
	shaLine := "SHA-256 校验: 未发现 .sha256 文件，已跳过"
	if res.SHA256Verified {
		shaLine = fmt.Sprintf("SHA-256 校验: 通过 (%s)", res.SHA256Digest)
	}
	var oldDBLine string
	switch {
	case res.DryRun && res.WillBackupOldDB:
		oldDBLine = "旧库处理: 正式执行时将保护性备份为 qimeng.db.pre-restore-<timestamp> 并清理残留 -wal/-shm"
	case res.DryRun:
		oldDBLine = "旧库处理: 目标目录尚无 qimeng.db"
	case res.PreRestorePath != "":
		oldDBLine = fmt.Sprintf("旧库保护性备份: %s", res.PreRestorePath)
	default:
		oldDBLine = "旧库保护性备份: 无（目标目录原先不存在 qimeng.db）"
	}

	lines := []string{
		modeLine,
		fmt.Sprintf("快照文件: %s", res.SnapshotPath),
		shaLine,
		"SQLite 完整性校验: PRAGMA integrity_check = ok",
		fmt.Sprintf("目标数据库: %s", res.TargetDBPath),
		oldDBLine,
		fmt.Sprintf("核验摘要: 媒体库=%d, 资产=%d, 作者=%d, 浏览事件=%d",
			len(res.Summary.Libraries), res.Summary.AssetCount, res.Summary.AuthorCount, res.Summary.ViewEventCount),
		"媒体库列表:",
	}
	lines = append(lines, formatLibraryReportLines(res)...)
	_, err := io.WriteString(w, strings.Join(lines, "\n")+"\n")
	return err
}

// formatLibraryReportLines 格式化恢复预览或恢复后的媒体库与根路径映射明细。
func formatLibraryReportLines(res *restoreResult) []string {
	if len(res.Summary.Libraries) == 0 {
		return []string{"  （无媒体库记录）"}
	}
	remapByID := make(map[string]libraryRemapPreview, len(res.Remaps))
	for _, item := range res.Remaps {
		remapByID[item.Library.ID] = item
	}
	lines := make([]string, 0, len(res.Summary.Libraries))
	for _, lib := range res.Summary.Libraries {
		preview, ok := remapByID[lib.ID]
		if ok && preview.Changed {
			lines = append(lines, fmt.Sprintf("  - [%s] %s: %s -> %s", lib.ID, lib.Name, preview.Library.RootPath, preview.NewRoot))
			continue
		}
		lines = append(lines, fmt.Sprintf("  - [%s] %s: %s", lib.ID, lib.Name, lib.RootPath))
	}
	return lines
}
