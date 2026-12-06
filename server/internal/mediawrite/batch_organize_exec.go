// batch_organize_exec.go：批量整理的库锁排序、文件与字幕搬迁、单事务落库及回滚（Phase 5 D-18 / D-19）。
package mediawrite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"sort"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

func (s *Service) executeBatchOrganize(
	ctx context.Context,
	plans []plannedOrganizeMove,
	results []BatchOrganizeItemResult,
) error {
	gateIDs := collectSortedGateIDs(plans)
	var executed []executedOrganizeMove
	err := withSortedLibraryGates(gateIDs, func() error {
		for _, plan := range plans {
			execItem, ok := s.moveSingleOrganizeItem(ctx, plan, &results[plan.index])
			if ok {
				executed = append(executed, execItem)
			}
		}
		if len(executed) == 0 {
			return nil
		}
		if commitErr := s.commitBatchOrganizeTx(ctx, executed); commitErr != nil {
			s.rollbackExecutedOrganizeMoves(ctx, executed)
			return fail(InternalFailure, "提交批量整理事务", commitErr)
		}
		for _, ex := range executed {
			res := &results[ex.plan.index]
			res.Status = BatchOrganizeMoved
			res.SubtitlesMoved = len(ex.subPairs)
			res.Warnings = ex.warnings
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.postCommitBatchOrganize(ctx, executed)
	return nil
}

func (s *Service) moveSingleOrganizeItem(
	ctx context.Context,
	plan plannedOrganizeMove,
	res *BatchOrganizeItemResult,
) (executedOrganizeMove, bool) {
	current, err := s.q.GetAssetWithLibrary(ctx, plan.row.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "CONFLICT", "资产在整理执行前已不存在"
		return executedOrganizeMove{}, false
	}
	if err != nil {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "INTERNAL", "复核待整理资产失败"
		return executedOrganizeMove{}, false
	}
	if current.LibraryID != plan.row.LibraryID || current.RelPath != plan.row.RelPath || current.RootPath != plan.row.RootPath {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "CONFLICT", "资产位置在整理执行前已变化"
		return executedOrganizeMove{}, false
	}
	curTargetLib, err := s.q.GetLibrary(ctx, plan.targetLib.ID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (curTargetLib.Enabled != 1 || curTargetLib.RootPath != plan.targetLib.RootPath || curTargetLib.Kind != plan.targetLib.Kind)) {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "CONFLICT", "目标媒体库状态在整理执行前已变化"
		return executedOrganizeMove{}, false
	}
	if err != nil {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "INTERNAL", "复核目标媒体库失败"
		return executedOrganizeMove{}, false
	}

	srcRoot, err := os.OpenRoot(plan.row.RootPath)
	if err != nil {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "INTERNAL", "打开源媒体库失败"
		return executedOrganizeMove{}, false
	}
	defer filing.CloseRoot(srcRoot)

	dstRoot := srcRoot
	if !plan.sameLibrary {
		dstRoot, err = os.OpenRoot(plan.targetLib.RootPath)
		if err != nil {
			res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "INTERNAL", "打开目标媒体库失败"
			return executedOrganizeMove{}, false
		}
		defer filing.CloseRoot(dstRoot)
	}
	if err := checkBatchTargetConflict(ctx, s.q, dstRoot, plan.targetLib.ID, plan.row.AssetID, plan.row.RelPath, plan.targetRel, plan.sameLibrary); err != nil {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "TARGET_EXISTS", "目标位置已被占用"
		return executedOrganizeMove{}, false
	}
	if err := dstRoot.MkdirAll(filepath.FromSlash(path.Dir(plan.targetRel)), dirPerm); err != nil {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "INTERNAL", "创建目标目录失败"
		return executedOrganizeMove{}, false
	}
	var payloadJSON string
	if !plan.sameLibrary {
		payloadBytes, err := json.Marshal(moveIntentPayload{SourceLibraryID: plan.row.LibraryID})
		if err != nil {
			res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "INTERNAL", "序列化整理意图失败"
			return executedOrganizeMove{}, false
		}
		payloadJSON = string(payloadBytes)
	}
	intent := s.newIntent(store.FileIntentMove, plan.targetLib.ID, plan.row.AssetID, plan.row.RelPath, plan.targetRel, "", payloadJSON)
	if err := store.CreateFileIntent(ctx, s.conn, intent); err != nil {
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "INTERNAL", "记录整理意图失败"
		return executedOrganizeMove{}, false
	}

	srcRelOS, dstRelOS := filepath.FromSlash(plan.row.RelPath), filepath.FromSlash(plan.targetRel)
	var moveErr error
	if plan.sameLibrary {
		moveErr = s.renameFile(srcRoot, srcRelOS, dstRelOS)
	} else {
		moveErr = s.moveBetweenRoots(srcRoot, srcRelOS, dstRoot, dstRelOS)
	}
	if moveErr != nil {
		if !plan.sameLibrary {
			s.cleanupMoveResidueBetweenRoots(srcRoot, srcRelOS, dstRoot, dstRelOS)
		}
		s.deleteIntentBestEffort(ctx, intent.IntentID)
		res.Status, res.ErrorCode, res.ErrorMessage = BatchOrganizeFailed, "TARGET_EXISTS", "移动文件失败"
		if !errors.Is(moveErr, filing.ErrMoveTargetExists) {
			res.ErrorCode = "INTERNAL"
		}
		return executedOrganizeMove{}, false
	}

	var subPairs []subtitle.MigratedPair
	var warnings []string
	if plan.row.MediaType == scanner.MediaTypeVideo {
		oldAbs := filepath.Join(plan.row.RootPath, srcRelOS)
		newAbs := filepath.Join(plan.targetLib.RootPath, dstRelOS)
		_, subPairs, warnings = subtitle.MigrateSidecarsWithPairs(plan.row.RootPath, oldAbs, plan.targetLib.RootPath, newAbs)
	}
	return executedOrganizeMove{plan: plan, intentID: intent.IntentID, subPairs: subPairs, warnings: warnings}, true
}

func (s *Service) commitBatchOrganizeTx(ctx context.Context, executed []executedOrganizeMove) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer s.rollback(tx, "批量整理资产")
	qtx := s.q.WithTx(tx)
	now := s.now()
	nowStr := store.FormatTimestamp(now)
	attachSvc := &authorattach.Service{Logger: s.logger}

	for _, ex := range executed {
		if ex.plan.sameLibrary {
			if _, err := qtx.MoveAssetPath(ctx, db.MoveAssetPathParams{
				RelPath: ex.plan.targetRel, FileName: ex.plan.targetName,
				UpdatedAt: nowStr, AssetID: ex.plan.row.AssetID,
			}); err != nil {
				return err
			}
		} else {
			if _, err := qtx.MoveAssetLibraryAndPath(ctx, db.MoveAssetLibraryAndPathParams{
				LibraryID: ex.plan.targetLib.ID, RelPath: ex.plan.targetRel,
				FileName: ex.plan.targetName, UpdatedAt: nowStr, AssetID: ex.plan.row.AssetID,
			}); err != nil {
				return err
			}
		}
		oldName := path.Base(ex.plan.row.RelPath)
		if oldName != ex.plan.targetName {
			if err := attachSvc.RenameAssetWorks(ctx, qtx, now, ex.plan.row.AssetID, oldName, ex.plan.targetName); err != nil {
				return err
			}
		}
		if err := store.DeleteFileIntent(ctx, tx, ex.intentID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Service) rollbackExecutedOrganizeMoves(ctx context.Context, executed []executedOrganizeMove) {
	for i := len(executed) - 1; i >= 0; i-- {
		ex := executed[i]
		if len(ex.subPairs) > 0 {
			for _, subErr := range subtitle.RollbackMigratedPairs(ex.subPairs) {
				s.logger.Warn("回滚批量整理外挂字幕失败", "assetId", ex.plan.row.AssetID, "err", subErr)
			}
		}
		srcRoot, err1 := os.OpenRoot(ex.plan.row.RootPath)
		dstRoot, err2 := os.OpenRoot(ex.plan.targetLib.RootPath)
		if err1 != nil || err2 != nil {
			if srcRoot != nil {
				filing.CloseRoot(srcRoot)
			}
			if dstRoot != nil {
				filing.CloseRoot(dstRoot)
			}
			continue
		}
		srcRelOS, dstRelOS := filepath.FromSlash(ex.plan.row.RelPath), filepath.FromSlash(ex.plan.targetRel)
		var rbErr error
		if ex.plan.sameLibrary {
			rbErr = s.renameFile(srcRoot, dstRelOS, srcRelOS)
		} else {
			rbErr = s.moveBetweenRoots(dstRoot, dstRelOS, srcRoot, srcRelOS)
		}
		filing.CloseRoot(srcRoot)
		filing.CloseRoot(dstRoot)
		if rbErr != nil {
			s.logger.Error("批量整理回滚文件失败（保留意图待启动恢复）", "assetId", ex.plan.row.AssetID, "err", rbErr)
			continue
		}
		s.deleteIntentBestEffort(ctx, ex.intentID)
	}
}

func (s *Service) postCommitBatchOrganize(ctx context.Context, executed []executedOrganizeMove) {
	if len(executed) == 0 {
		return
	}
	affectedLibs := make(map[string]struct{})
	for _, ex := range executed {
		affectedLibs[ex.plan.row.LibraryID] = struct{}{}
		affectedLibs[ex.plan.targetLib.ID] = struct{}{}
		if err := s.enrichAsset(ctx, ex.plan.targetLib.ID, ex.plan.row.AssetID); err != nil {
			s.logger.Warn("批量整理后重算出处失败（可重扫自愈）", "assetId", ex.plan.row.AssetID, "err", err)
		}
	}
	(&authorattach.MirrorWriter{Logger: s.logger}).Refresh(ctx, s.q)
	for libID := range affectedLibs {
		s.PublishLibraryChanged(events.LibraryChangeScope{LibraryID: libID})
	}
}

func collectSortedGateIDs(plans []plannedOrganizeMove) []string {
	seen := make(map[string]struct{}, len(plans)*2)
	for _, p := range plans {
		seen[p.row.LibraryID] = struct{}{}
		seen[p.targetLib.ID] = struct{}{}
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func withSortedLibraryGates(ids []string, fn func() error) error {
	if len(ids) == 0 {
		return fn()
	}
	return filing.WithLibraryGate(ids[0], func() error {
		return withSortedLibraryGates(ids[1:], fn)
	})
}
