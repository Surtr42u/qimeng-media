package mediawrite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

// recoverReplaceIntent 专门恢复原件无损替换（kind=replace）崩溃残留（P4-3 审查 P1 修复）：
//   - 若 DB 已提交（路径与新版本/新哈希匹配）：清残留 staging 并删意图；
//   - 窗口 A（旧原件已进回收站、新暂存未转正）或窗口 B（新文件已转正、DB 尚未提交）：
//     先确认旧原件确实在回收站（previousTrashId），再安全移除未提交的新落盘文件、
//     经双 os.Root 将旧原件还原回原路径、清 meta 与 staging 并删意图，保证活资产身份零丢失。
func (s *Service) recoverReplaceIntent(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel, stagingRel string,
	report *IntentRecoveryReport,
) {
	sourceRel, err := filing.NormalizeRelPath(intent.SourcePath)
	if err != nil || !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(sourceRel))) {
		s.logger.Warn("替换意图恢复拦截：源路径越界或不合法（绝不删除文件）", "intentId", intent.IntentID, "sourcePath", intent.SourcePath)
		report.Skipped++
		return
	}
	var payload replaceIntentPayload
	if intent.PayloadJSON != "" {
		if uerr := json.Unmarshal([]byte(intent.PayloadJSON), &payload); uerr != nil {
			s.logger.Warn("替换意图载荷解析失败，保守跳过", "intentId", intent.IntentID, "err", uerr)
			report.Skipped++
			return
		}
	}
	asset, err := s.q.GetAsset(ctx, intent.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		s.logger.Warn("替换意图恢复跳过：关联资产已不存在（保留磁盘与回收站文件）", "intentId", intent.IntentID)
		report.Skipped++
		return
	}
	if err != nil {
		s.logger.Warn("替换意图恢复查询资产失败", "intentId", intent.IntentID, "err", err)
		report.Skipped++
		return
	}

	srcOS, dstOS := filepath.FromSlash(sourceRel), filepath.FromSlash(targetRel)
	srcExists, srcSafe, srcErr := inspectRegularInRoot(root, srcOS)
	dstExists, dstSafe, dstErr := inspectRegularInRoot(root, dstOS)
	if srcErr != nil || dstErr != nil || !srcSafe || !dstSafe {
		report.Skipped++
		return
	}

	// P4-3 审查 P1 修复：当 payload 记录了 expectedVersion (>0) 时，严禁用 NewSHA256 短路
	// （同指纹替换在窗口 A/B 崩溃时旧资产本来就等于 NewSHA256），必须严格以 content_version 递增为准；
	// 仅在缺失 expectedVersion (==0) 的兜底场景下才核对 NewSHA256 且要求目标文件确实落盘。
	committed := false
	if payload.ExpectedVersion > 0 {
		committed = asset.RelPath == targetRel && asset.ContentVersion > payload.ExpectedVersion
	} else {
		committed = asset.RelPath == targetRel && dstExists &&
			payload.NewSHA256 != "" && asset.ContentSha256.Valid && asset.ContentSha256.String == payload.NewSHA256
	}
	if committed {
		if stagingRel != "" && stagingRel != targetRel {
			if ok, _ := s.cleanRegularStagingInRoot(root, intent.IntentID, filepath.FromSlash(stagingRel)); !ok {
				report.Skipped++
				return
			}
		}
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr != nil {
			report.Skipped++
			return
		}
		report.Resolved++
		return
	}

	entry, inTrash := s.findTrashEntry(payload.PreviousTrashID)
	if !inTrash {
		s.resolveReplaceBeforeTrash(ctx, root, intent, sourceRel, targetRel, stagingRel, srcExists, report)
		return
	}

	// 旧原件确认安全位于回收站：窗口 B 若新文件已转正，先安全移开未提交的新文件再还原旧原件。
	if dstExists {
		if err := root.Remove(dstOS); err != nil && !os.IsNotExist(err) {
			s.logger.Error("替换意图回滚移除未提交新文件失败（旧原件保留于回收站）", "intentId", intent.IntentID, "err", err)
			report.Skipped++
			return
		}
	}
	if err := s.restoreOneTrashFileInRecovery(root, entry, srcOS); err != nil {
		s.logger.Error("替换意图从回收站还原旧原件失败（旧原件保留于回收站与意图）", "intentId", intent.IntentID, "err", err)
		report.Skipped++
		return
	}
	if stagingRel != "" && stagingRel != sourceRel {
		_, _ = s.cleanRegularStagingInRoot(root, intent.IntentID, filepath.FromSlash(stagingRel))
	}
	if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr != nil {
		report.Skipped++
		return
	}
	report.RolledBack++
}

func (s *Service) resolveReplaceBeforeTrash(ctx context.Context, root *os.Root, intent store.FileIntent, sourceRel, targetRel, stagingRel string, srcExists bool, report *IntentRecoveryReport) {
	if !srcExists {
		s.logger.Warn("替换意图未提交但回收站找不到旧原件，保守跳过（绝不删除任何文件）", "intentId", intent.IntentID)
		report.Skipped++
		return
	}
	cleaned := false
	if stagingRel != "" && stagingRel != sourceRel && stagingRel != targetRel {
		ok, removed := s.cleanRegularStagingInRoot(root, intent.IntentID, filepath.FromSlash(stagingRel))
		if !ok {
			report.Skipped++
			return
		}
		cleaned = removed
	}
	if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr != nil {
		report.Skipped++
		return
	}
	if cleaned {
		report.CleanedStaging++
	} else {
		report.Resolved++
	}
}

// recoverDedupMergeIntent 恢复同指纹重复合并（kind=dedup_merge）崩溃残留：
//   - 若被合并副本 DB 行已删除（事务已提交）→ 幂等删意图；
//   - 若 DB 行仍在且磁盘原件已移入回收站（事务未提交崩溃）→ 从回收站还原回原位并删 meta/意图。
func (s *Service) recoverDedupMergeIntent(ctx context.Context, root *os.Root, lib db.Library, intent store.FileIntent, report *IntentRecoveryReport) {
	sourceRel, err := filing.NormalizeRelPath(intent.SourcePath)
	if err != nil || !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(sourceRel))) {
		report.Skipped++
		return
	}
	_, err = s.q.GetAsset(ctx, intent.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
			report.Resolved++
		} else {
			report.Skipped++
		}
		return
	}
	if err != nil {
		report.Skipped++
		return
	}
	srcOS := filepath.FromSlash(sourceRel)
	srcExists, srcSafe, srcErr := inspectRegularInRoot(root, srcOS)
	if srcErr != nil || !srcSafe {
		report.Skipped++
		return
	}
	if srcExists {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
			report.Resolved++
		} else {
			report.Skipped++
		}
		return
	}
	var payload dedupMergeIntentPayload
	if intent.PayloadJSON == "" || json.Unmarshal([]byte(intent.PayloadJSON), &payload) != nil || payload.PreviousTrashID == "" {
		report.Skipped++
		return
	}
	entry, found := s.findTrashEntry(payload.PreviousTrashID)
	if !found {
		report.Skipped++
		return
	}
	if err := s.restoreOneTrashFileInRecovery(root, entry, srcOS); err != nil {
		s.logger.Error("合并意图从回收站还原副本失败（副本保留于回收站）", "intentId", intent.IntentID, "err", err)
		report.Skipped++
		return
	}
	if len(payload.MigratedSubtitles) > 0 {
		for _, subErr := range subtitle.RollbackMigratedPairs(payload.MigratedSubtitles) {
			s.logger.Warn("合并意图恢复回迁外挂字幕失败（原字幕保留于目标目录）", "intentId", intent.IntentID, "err", subErr)
		}
	}
	if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr != nil {
		report.Skipped++
		return
	}
	report.RolledBack++
}

func (s *Service) restoreOneTrashFileInRecovery(libRoot *os.Root, entry TrashEntry, dstRelOS string) error {
	trashRootPath := filepath.Join(s.cfg.DataDir, filing.TrashRootName)
	trashRoot, err := os.OpenRoot(trashRootPath)
	if err != nil {
		return err
	}
	defer filing.CloseRoot(trashRoot)
	trashRel, err := filepath.Rel(trashRootPath, entry.File)
	if err != nil {
		return err
	}
	if err := s.moveBetweenRoots(trashRoot, trashRel, libRoot, dstRelOS); err != nil {
		return err
	}
	_ = os.Remove(entry.MetaFile)
	return nil
}
