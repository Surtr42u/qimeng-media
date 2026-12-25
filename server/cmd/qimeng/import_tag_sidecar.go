// import_tag_sidecar.go：qimeng-server import-tag-sidecar 受控标注导入子命令（ADR-0060 / T-02）。
//
// 用法：
//
//	qimeng-server import-tag-sidecar (--db <qimeng.db> | --data-dir <dir>)
//	    [--image-db <image-sidecar.db>] [--video-db <video-sidecar.db>]
//	    [--dry-run=true | --apply] [--backup-out <snapshot.db> | --backup-verified] [--json]
//
// 安全门禁：
//   - 默认 dry-run（零写入），真实写入须显式 --apply（或 --dry-run=false）；
//   - 写入前强制校验目标主库存在且 PRAGMA integrity_check = ok；
//   - 写入前默认通过 store.VacuumInto 自动生成 0600 在线快照（含 .sha256 sidecar），
//     除非调用方显式指定 --backup-verified 确认已有外部热备；
//   - 外部 sidecar 库一律只读打开，全部写入在单事务内幂等提交。
package main

import (
	"context"
	"encoding/json"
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

	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/store"
)

const importTagSidecarCommand = "import-tag-sidecar"

type sidecarImportCLIOptions struct {
	DBPath         string
	ImageDBPath    string
	VideoDBPath    string
	Apply          bool
	BackupOut      string
	BackupVerified bool
	JSONOutput     bool
}

func runImportTagSidecarCommand(args []string, stdout io.Writer, logger *slog.Logger) error {
	opts, err := parseImportTagSidecarArgs(args)
	if err != nil {
		return err
	}
	summary, err := executeImportTagSidecar(context.Background(), opts, time.Now, logger)
	if err != nil {
		return err
	}
	return writeSidecarImportReport(stdout, summary, opts.JSONOutput)
}

func parseImportTagSidecarArgs(args []string) (sidecarImportCLIOptions, error) {
	flagSet := flag.NewFlagSet(importTagSidecarCommand, flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	dbPath := flagSet.String("db", "", "主库 qimeng.db 路径（与 --data-dir 二选一）")
	dataDir := flagSet.String("data-dir", "", "数据目录路径（默认读取其下 qimeng.db）")
	imageDB := flagSet.String("image-db", "", "只读图集 sidecar SQLite 路径")
	videoDB := flagSet.String("video-db", "", "只读视频 sidecar SQLite 路径")
	dryRun := flagSet.Bool("dry-run", true, "仅预览导入统计摘要，不写入主库（默认 true）")
	apply := flagSet.Bool("apply", false, "正式执行单事务写入（写入前校验完整性并生成热备快照）")
	backupOut := flagSet.String("backup-out", "", "写入前自动生成的 0600 快照路径（缺省为 <db>.pre-sidecar-<timestamp>.db）")
	backupVerified := flagSet.Bool("backup-verified", false, "确认外部已完成并核验热备快照（可跳过自动快照生成）")
	jsonOut := flagSet.Bool("json", false, "以 JSON 格式输出摘要")

	if err := flagSet.Parse(args); err != nil {
		return sidecarImportCLIOptions{}, fmt.Errorf("参数解析失败（用法: qimeng-server %s --data-dir <dir> [--image-db <db>] [--video-db <db>] [--apply]）: %w", importTagSidecarCommand, err)
	}
	if flagSet.NArg() != 0 {
		return sidecarImportCLIOptions{}, errors.New("import-tag-sidecar 不接受位置参数")
	}

	dryRunExplicit := false
	flagSet.Visit(func(f *flag.Flag) {
		if f.Name == "dry-run" {
			dryRunExplicit = true
		}
	})
	if *apply && dryRunExplicit && *dryRun {
		return sidecarImportCLIOptions{}, errors.New("--apply 与 --dry-run=true 互斥，请仅指定其一")
	}
	shouldApply := *apply || (dryRunExplicit && !*dryRun)

	targetDB := strings.TrimSpace(*dbPath)
	if targetDB == "" {
		dir := strings.TrimSpace(*dataDir)
		if dir == "" {
			return sidecarImportCLIOptions{}, errors.New("必须指定 --db 或 --data-dir")
		}
		targetDB = filepath.Join(dir, restoreDBFileName)
	}
	img := strings.TrimSpace(*imageDB)
	vid := strings.TrimSpace(*videoDB)
	if img == "" && vid == "" {
		return sidecarImportCLIOptions{}, errors.New("至少需要指定 --image-db 或 --video-db 之一")
	}
	return sidecarImportCLIOptions{
		DBPath:         targetDB,
		ImageDBPath:    img,
		VideoDBPath:    vid,
		Apply:          shouldApply,
		BackupOut:      strings.TrimSpace(*backupOut),
		BackupVerified: *backupVerified,
		JSONOutput:     *jsonOut,
	}, nil
}

func executeImportTagSidecar(
	ctx context.Context,
	opts sidecarImportCLIOptions,
	nowFn func() time.Time,
	logger *slog.Logger,
) (mediawrite.SidecarImportSummary, error) {
	if nowFn == nil {
		nowFn = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}

	dbAbs, err := filepath.Abs(opts.DBPath)
	if err != nil {
		return mediawrite.SidecarImportSummary{}, fmt.Errorf("解析主库路径失败: %w", err)
	}
	st, err := os.Stat(dbAbs)
	if err != nil {
		return mediawrite.SidecarImportSummary{}, fmt.Errorf("主库文件不可访问 %s: %w", dbAbs, err)
	}
	if !st.Mode().IsRegular() {
		return mediawrite.SidecarImportSummary{}, fmt.Errorf("主库路径不是普通文件: %s", dbAbs)
	}

	// 写入前强制执行只读全量 integrity_check（dry-run 也核验，确保库文件健康）。
	if err := store.VerifySnapshotIntegrity(dbAbs); err != nil {
		return mediawrite.SidecarImportSummary{}, fmt.Errorf("主库完整性校验未通过: %w", err)
	}

	conn, err := store.Open(dbAbs)
	if err != nil {
		return mediawrite.SidecarImportSummary{}, fmt.Errorf("打开主库失败: %w", err)
	}
	defer func() {
		if cerr := conn.Close(); cerr != nil {
			logger.Warn("关闭主库连接失败", "error", cerr)
		}
	}()

	var backupPath string
	if opts.Apply && (opts.BackupOut != "" || !opts.BackupVerified) {
		backupPath, err = resolveSidecarBackupPath(dbAbs, opts.BackupOut, nowFn())
		if err != nil {
			return mediawrite.SidecarImportSummary{}, err
		}
		if err := store.VacuumInto(conn, backupPath); err != nil {
			return mediawrite.SidecarImportSummary{}, fmt.Errorf("写入前生成保护性热备快照失败: %w", err)
		}
	}

	summary, err := mediawrite.ImportTagSidecars(ctx, conn, mediawrite.SidecarImportOptions{
		ImageDBPath: opts.ImageDBPath,
		VideoDBPath: opts.VideoDBPath,
		Apply:       opts.Apply,
		Now:         nowFn,
	})
	if err != nil {
		return mediawrite.SidecarImportSummary{}, err
	}
	summary.BackupPath = backupPath
	return summary, nil
}

func resolveSidecarBackupPath(dbAbs, explicit string, now time.Time) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", fmt.Errorf("解析备份输出路径失败: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(abs), restoreDataDirMode); err != nil {
			return "", fmt.Errorf("创建备份输出目录失败: %w", err)
		}
		return abs, nil
	}
	base := dbAbs + ".pre-sidecar-" + now.Local().Format(restoreTimeLayout)
	candidate := base + ".db"
	if _, err := os.Stat(candidate); errors.Is(err, fs.ErrNotExist) {
		return candidate, nil
	}
	for i := 1; i <= maxPreRestoreCollisionRetries; i++ {
		c := fmt.Sprintf("%s-%d.db", base, i)
		if _, err := os.Stat(c); errors.Is(err, fs.ErrNotExist) {
			return c, nil
		}
	}
	return "", fmt.Errorf("无法生成不冲突的写入前备份路径: %s", base)
}

func writeSidecarImportReport(w io.Writer, summary mediawrite.SidecarImportSummary, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(summary)
	}
	mode := "正式写入（单事务已提交）"
	if summary.DryRun {
		mode = "DRY-RUN（仅预览，未修改主库）"
	}
	lines := []string{
		"导入模式: " + mode,
	}
	if summary.BackupPath != "" {
		lines = append(lines, "写入前热备快照: "+summary.BackupPath)
	}
	for _, sc := range summary.Scopes {
		lines = append(lines, fmt.Sprintf(
			"作用域 [%s]: 新增标签=%d, 复用标签=%d, 层级边=%d, 新增直接绑定=%d, 补齐祖先绑定=%d, 归一标签名=%d, 跳过缺失资产=%d, 跳过跨类资产=%d, 受影响资产=%d",
			sc.Scope, sc.TagsCreated, sc.TagsExisting, sc.HierarchyEdgesSet,
			sc.BindingsAdded, sc.AncestorBindingsAdded, sc.RenamedTags,
			sc.SkippedMissingAsset, sc.SkippedWrongScope, sc.AffectedAssets,
		))
	}
	_, err := io.WriteString(w, strings.Join(lines, "\n")+"\n")
	return err
}
