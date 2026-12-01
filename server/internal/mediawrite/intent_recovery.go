package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/google/uuid"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// IntentRecoveryReport 汇总服务启动时对残留 in-flight file_intents 的幂等恢复结果。
type IntentRecoveryReport struct {
	Total          int
	Resolved       int
	CleanedStaging int
	RolledBack     int
	Skipped        int
}

func (s *Service) newIntent(kind, libraryID, assetID, sourcePath, targetPath, stagingPath, payloadJSON string) store.FileIntent {
	now := store.FormatTimestamp(s.now())
	return store.FileIntent{
		IntentID:    uuid.NewString(),
		Kind:        kind,
		LibraryID:   libraryID,
		AssetID:     assetID,
		SourcePath:  sourcePath,
		TargetPath:  targetPath,
		StagingPath: stagingPath,
		PayloadJSON: payloadJSON,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func (s *Service) deleteIntentBestEffort(ctx context.Context, intentID string) {
	if intentID == "" || s.conn == nil {
		return
	}
	if err := store.DeleteFileIntent(ctx, s.conn, intentID); err != nil {
		s.logger.Warn("清理文件意图失败（重启恢复将幂等收敛）", "intentId", intentID, "err", err)
	}
}

// RecoverFileIntents 扫描并幂等恢复进程崩溃残留的 in-flight file_intents（Phase 4 D-10）。
// 仅依赖磁盘与数据库既有事实做安全收敛：
//   - 常态下 file_intents 为空表，立即返回零开销；
//   - 路径越界、符号链接或库根不可用时记告警并安全跳过，绝不误删原件；
//   - upload_publish/replace 残留暂存清隔离暂存，已落盘原件永不删除；
//   - move 半途崩溃（磁盘已移至目标、DB 仍在源路径）经 RenameInRoot 原子回滚回原位；
//   - ingest_local 半途崩溃（文件已落盘库内、DB 未建行）自动补齐索引并同事务清意图。
func (s *Service) RecoverFileIntents(ctx context.Context) (IntentRecoveryReport, error) {
	if s.conn == nil {
		return IntentRecoveryReport{}, nil
	}
	intents, err := store.ListFileIntents(ctx, s.conn)
	if err != nil {
		return IntentRecoveryReport{}, fmt.Errorf("mediawrite: 查询残留文件意图: %w", err)
	}
	report := IntentRecoveryReport{Total: len(intents)}
	for _, intent := range intents {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if err := filing.WithLibraryGate(intent.LibraryID, func() error {
			s.recoverOneIntent(ctx, intent, &report)
			return nil
		}); err != nil {
			return report, err
		}
	}
	return report, nil
}

func (s *Service) recoverOneIntent(ctx context.Context, intent store.FileIntent, report *IntentRecoveryReport) {
	lib, err := s.q.GetLibrary(ctx, intent.LibraryID)
	if err != nil {
		s.logger.Warn("文件意图恢复跳过：关联媒体库不可用（保留原件与意图）",
			"intentId", intent.IntentID, "kind", intent.Kind, "libraryId", intent.LibraryID, "err", err)
		report.Skipped++
		return
	}
	targetRel, err := filing.NormalizeRelPath(intent.TargetPath)
	if err != nil || !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(targetRel))) {
		s.logger.Warn("文件意图恢复拦截：目标路径越界或不合法（绝不删除文件）",
			"intentId", intent.IntentID, "kind", intent.Kind, "targetPath", intent.TargetPath)
		report.Skipped++
		return
	}
	var stagingRel string
	if intent.StagingPath != "" {
		stagingRel, err = filing.NormalizeRelPath(intent.StagingPath)
		if err != nil || !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(stagingRel))) {
			s.logger.Warn("文件意图恢复拦截：暂存路径越界或不合法（绝不删除文件）",
				"intentId", intent.IntentID, "kind", intent.Kind, "stagingPath", intent.StagingPath)
			report.Skipped++
			return
		}
	}
	root, err := os.OpenRoot(lib.RootPath)
	if err != nil {
		s.logger.Warn("文件意图恢复跳过：无法打开库根",
			"intentId", intent.IntentID, "libraryId", lib.ID, "err", err)
		report.Skipped++
		return
	}
	defer filing.CloseRoot(root)

	switch intent.Kind {
	case store.FileIntentUploadPublish, store.FileIntentReplace:
		s.recoverPublishIntent(ctx, root, lib, intent, targetRel, stagingRel, report)
	case store.FileIntentMove:
		s.recoverMoveIntent(ctx, root, lib, intent, targetRel, report)
	case store.FileIntentIngestLocal:
		s.recoverIngestLocalIntent(ctx, root, lib, intent, targetRel, stagingRel, report)
	default:
		s.logger.Warn("文件意图恢复跳过：未知意图类型", "intentId", intent.IntentID, "kind", intent.Kind)
		report.Skipped++
	}
}

func (s *Service) recoverPublishIntent(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel, stagingRel string,
	report *IntentRecoveryReport,
) {
	targetExists, targetSafe, err := inspectRegularInRoot(root, filepath.FromSlash(targetRel))
	if err != nil || !targetSafe {
		s.logger.Warn("文件意图恢复拦截：目标为符号链接/非普通文件或读取失败",
			"intentId", intent.IntentID, "targetPath", targetRel, "err", err)
		report.Skipped++
		return
	}
	_, dbErr := s.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: lib.ID, RelPath: targetRel})
	if dbErr != nil && !errors.Is(dbErr, sql.ErrNoRows) {
		s.logger.Warn("文件意图恢复查询资产失败", "intentId", intent.IntentID, "err", dbErr)
		report.Skipped++
		return
	}
	dbExists := dbErr == nil

	// 暂存文件独立清理：仅清理确认位于库内、非符号链接且不同于目标路径的普通暂存文件。
	cleaned := false
	if stagingRel != "" && stagingRel != targetRel {
		ok, removed := s.cleanRegularStagingInRoot(root, intent.IntentID, filepath.FromSlash(stagingRel))
		if !ok {
			report.Skipped++
			return
		}
		cleaned = removed
	}

	if targetExists && !dbExists {
		// 文件已落盘但 DB 尚未提交：绝不删除已落盘原件，留待扫描补索引并收敛意图。
		s.logger.Warn("检测到已落盘但未入库的发布意图（保留原件待扫描补索引）",
			"intentId", intent.IntentID, "libraryId", lib.ID, "targetPath", targetRel)
	}
	if err := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); err != nil {
		s.logger.Warn("删除已恢复的发布意图失败", "intentId", intent.IntentID, "err", err)
		report.Skipped++
		return
	}
	if !targetExists && cleaned {
		report.CleanedStaging++
	} else {
		report.Resolved++
	}
}

func (s *Service) recoverMoveIntent(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel string,
	report *IntentRecoveryReport,
) {
	sourceRel, err := filing.NormalizeRelPath(intent.SourcePath)
	if err != nil || !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(sourceRel))) {
		s.logger.Warn("移动意图恢复拦截：源路径越界或不合法",
			"intentId", intent.IntentID, "sourcePath", intent.SourcePath)
		report.Skipped++
		return
	}
	srcOS, dstOS := filepath.FromSlash(sourceRel), filepath.FromSlash(targetRel)
	srcExists, srcSafe, srcErr := inspectRegularInRoot(root, srcOS)
	dstExists, dstSafe, dstErr := inspectRegularInRoot(root, dstOS)
	if srcErr != nil || dstErr != nil || !srcSafe || !dstSafe {
		s.logger.Warn("移动意图恢复拦截：源/目标为符号链接或检查失败",
			"intentId", intent.IntentID, "srcErr", srcErr, "dstErr", dstErr)
		report.Skipped++
		return
	}

	asset, err := s.q.GetAsset(ctx, intent.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		if !srcExists && !dstExists {
			if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
				report.Resolved++
				return
			}
		}
		s.logger.Warn("移动意图恢复跳过：关联资产已不存在且磁盘仍有文件（保留原件）", "intentId", intent.IntentID)
		report.Skipped++
		return
	}
	if err != nil {
		s.logger.Warn("移动意图恢复查询资产失败", "intentId", intent.IntentID, "err", err)
		report.Skipped++
		return
	}

	// 1) DB 已指向目标路径且目标在盘 → 事务已提交，幂等删意图。
	if asset.RelPath == targetRel && dstExists {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
			report.Resolved++
		} else {
			report.Skipped++
		}
		return
	}
	// 2) DB 仍在源路径：若文件未动则删意图；若文件已移至目标且源已消失则安全回滚回原位。
	if asset.RelPath == sourceRel {
		if srcExists && !dstExists {
			if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
				report.Resolved++
			} else {
				report.Skipped++
			}
			return
		}
		if !srcExists && dstExists {
			if err := s.renameFile(root, dstOS, srcOS); err != nil {
				s.logger.Error("移动意图启动回滚失败（保留原件与意图）",
					"intentId", intent.IntentID, "from", targetRel, "to", sourceRel, "err", err)
				report.Skipped++
				return
			}
			if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
				report.RolledBack++
			} else {
				report.Skipped++
			}
			return
		}
	}
	s.logger.Warn("移动意图磁盘与库态不匹配，保守跳过（不删除任何原件）",
		"intentId", intent.IntentID, "dbRel", asset.RelPath, "srcExists", srcExists, "dstExists", dstExists)
	report.Skipped++
}

func (s *Service) recoverIngestLocalIntent(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel, stagingRel string,
	report *IntentRecoveryReport,
) {
	targetExists, targetSafe, err := inspectRegularInRoot(root, filepath.FromSlash(targetRel))
	if err != nil || !targetSafe {
		s.logger.Warn("ingest_local 意图恢复拦截：目标非普通文件或读取失败",
			"intentId", intent.IntentID, "targetPath", targetRel, "err", err)
		report.Skipped++
		return
	}
	cleaned := false
	if stagingRel != "" && stagingRel != targetRel {
		ok, removed := s.cleanRegularStagingInRoot(root, intent.IntentID, filepath.FromSlash(stagingRel))
		if !ok {
			report.Skipped++
			return
		}
		cleaned = removed
	}

	_, dbErr := s.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: lib.ID, RelPath: targetRel})
	if dbErr != nil && !errors.Is(dbErr, sql.ErrNoRows) {
		report.Skipped++
		return
	}
	// 目标已落盘且 DB 已有行，或目标未落盘：直接清理意图。
	if dbErr == nil || !targetExists {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr != nil {
			report.Skipped++
			return
		}
		if !targetExists && cleaned {
			report.CleanedStaging++
		} else {
			report.Resolved++
		}
		return
	}

	// 目标已落盘但 DB 未入库：按落盘普通文件补齐 DB 索引并同事务删除意图，绝不丢原件。
	fileName := path.Base(targetRel)
	mediaType, ok := scanner.ClassifyMedia(fileName)
	if !ok {
		s.logger.Warn("ingest_local 意图目标非受支持媒体扩展名，保留原件跳过",
			"intentId", intent.IntentID, "targetPath", targetRel)
		report.Skipped++
		return
	}
	fi, err := root.Stat(filepath.FromSlash(targetRel))
	if err != nil || !fi.Mode().IsRegular() {
		report.Skipped++
		return
	}
	now := store.FormatTimestamp(s.now())
	params := db.UpsertAssetParams{
		AssetID:   newUploadAssetID(),
		LibraryID: lib.ID,
		RelPath:   targetRel,
		FileName:  fileName,
		MediaType: mediaType,
		SizeBytes: fi.Size(),
		Mtime:     store.FormatTimestamp(fi.ModTime()),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if _, err := s.persistUploadedAsset(ctx, params, nil, "", intent.IntentID, ""); err != nil {
		s.logger.Warn("ingest_local 意图补齐资产记录失败（保留原件与意图）",
			"intentId", intent.IntentID, "targetPath", targetRel, "err", err)
		report.Skipped++
		return
	}
	report.Resolved++
}

func (s *Service) cleanRegularStagingInRoot(root *os.Root, intentID, stagingOS string) (ok bool, removed bool) {
	exists, safe, err := inspectRegularInRoot(root, stagingOS)
	if err != nil || !safe {
		s.logger.Warn("文件意图恢复拦截：暂存路径为符号链接/非普通文件，拒绝删除",
			"intentId", intentID, "stagingPath", stagingOS, "err", err)
		return false, false
	}
	if !exists {
		return true, false
	}
	if err := root.Remove(stagingOS); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.logger.Warn("清理残留暂存文件失败", "intentId", intentID, "stagingPath", stagingOS, "err", err)
		return false, false
	}
	return true, true
}

// inspectRegularInRoot 检查根内相对路径：不存在返回 (false, true, nil)；
// 存在且为非符号链接普通文件返回 (true, true, nil)；符号链接/目录等返回 (true, false, nil)。
func inspectRegularInRoot(root *os.Root, relOS string) (exists bool, safeRegular bool, err error) {
	info, err := root.Lstat(relOS)
	if errors.Is(err, fs.ErrNotExist) {
		return false, true, nil
	}
	if err != nil {
		return false, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return true, false, nil
	}
	return true, true, nil
}
