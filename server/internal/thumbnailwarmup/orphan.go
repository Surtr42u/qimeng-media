package thumbnailwarmup

import (
	"context"
	"errors"
	"time"

	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
	"qimeng-media/server/internal/thumbnail"
)

// orphanReconcileInterval 是后台全量回填完成后的孤儿对账默认冷却间隔（1 小时）：
// 首次全量回填完成（如 v4→v5 升级重启）立即执行一次回收旧缓存，其后按冷却间隔节流，
// 避免频繁扫描 thumbs/ 目录树。
const orphanReconcileInterval = time.Hour

// OrphanReconciler 由 *thumbnail.Generator 实现，提供规范缓存路径计算与孤儿对账能力。
type OrphanReconciler interface {
	StoredRelPath(assetID string, sizeBytes int64, mtime string) string
	ReconcileOrphans(ctx context.Context, validRelPaths map[string]struct{}, opts thumbnail.ReconcileOptions) (thumbnail.ReconcileReport, error)
}

var _ OrphanReconciler = (*thumbnail.Generator)(nil)

// EstimateOrphans 只读估算 dataDir/thumbs/ 下的孤儿缩略图规模，不删除任何文件。
func (s *Service) EstimateOrphans(ctx context.Context) (thumbnail.ReconcileReport, error) {
	return s.ReconcileOrphans(ctx, true)
}

// ReconcileOrphans 执行一次全量缩略图孤儿对账（dryRun=true 只读估算，false 安全清理）。
// 先按 256/页无长事务游标分页枚举全部启用库资产的当前规范表示；若枚举期间发生任何
// DB 错误或 ctx 取消，立即中止且零删除。
func (s *Service) ReconcileOrphans(ctx context.Context, dryRun bool) (thumbnail.ReconcileReport, error) {
	if err := ctx.Err(); err != nil {
		return thumbnail.ReconcileReport{}, err
	}
	reconciler, ok := s.thumbs.(OrphanReconciler)
	if !ok {
		return thumbnail.ReconcileReport{}, errors.New("thumbnailwarmup: 当前缩略图生成器不支持孤儿对账")
	}
	select {
	case s.orphanGate <- struct{}{}:
		defer func() { <-s.orphanGate }()
	case <-ctx.Done():
		return thumbnail.ReconcileReport{}, ctx.Err()
	}

	wallStart := time.Now()
	snapshotAt := s.now()
	validRelPaths, err := s.collectValidThumbPaths(ctx, reconciler)
	if err != nil {
		if ctx.Err() == nil {
			sysmon.Default.IncThumbOrphanReconcileError(dryRun)
		}
		return thumbnail.ReconcileReport{}, err
	}
	report, err := reconciler.ReconcileOrphans(ctx, validRelPaths, thumbnail.ReconcileOptions{
		DryRun:     dryRun,
		SnapshotAt: snapshotAt,
		MinAge:     s.orphanMinAge,
	})
	if err != nil {
		if ctx.Err() == nil {
			sysmon.Default.IncThumbOrphanReconcileError(dryRun)
		}
		return report, err
	}

	sysmon.Default.ObserveThumbOrphanReconcile(dryRun, report.OrphanFiles, report.OrphanBytes, report.DeletedFiles, report.DeletedBytes)
	if !dryRun {
		s.orphanMu.Lock()
		s.lastOrphanAt = s.now()
		s.lastOrphanEpoch = s.epoch.Load()
		s.lastOrphanNeedFollowup = report.SkippedActiveFiles > 0 || report.SkippedFreshFiles > 0
		s.orphanMu.Unlock()
	}
	s.logOrphanReport(dryRun, report, time.Since(wallStart))
	return report, nil
}

// collectValidThumbPaths 沿用 256/页游标分页枚举启用库全部有效资产的规范缩略图路径；
// 任一页出错或取消立即中止，确保对账层绝不拿到不完整快照。
func (s *Service) collectValidThumbPaths(ctx context.Context, reconciler OrphanReconciler) (map[string]struct{}, error) {
	valid := make(map[string]struct{})
	after := ""
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rows, err := s.q.ListThumbnailWarmupPage(ctx, db.ListThumbnailWarmupPageParams{
			AfterID:  after,
			PageSize: pageSize,
		})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			valid[reconciler.StoredRelPath(r.AssetID, r.SizeBytes, r.Mtime)] = struct{}{}
		}
		if len(rows) < pageSize {
			return valid, nil
		}
		after = rows[len(rows)-1].AssetID
	}
}

// maybeReconcileOrphans 在全量回填成功完成后按冷却间隔触发后台孤儿清理：
// 进程启动后的首次全量回填完成立即执行（自动回收 v4→v5 历史旧缓存）；
// 其后仅在冷却期满且库/缓存自上次清理以来确有变更（或上次留有新鲜/活跃跳过项）时才执行，
// 空闲态零扫库、零遍历 thumbs/ 目录树。
func (s *Service) maybeReconcileOrphans(ctx context.Context, mutatedThisRun bool) {
	if ctx.Err() != nil {
		return
	}
	if _, ok := s.thumbs.(OrphanReconciler); !ok {
		return
	}
	if !s.shouldRunPeriodicOrphanReconcile(mutatedThisRun) {
		return
	}
	if _, err := s.ReconcileOrphans(ctx, false); err != nil && ctx.Err() == nil {
		s.logger.Warn("缩略图孤儿对账失败，待下轮全量回填重试", "err", err)
	}
}

func (s *Service) shouldRunPeriodicOrphanReconcile(mutatedThisRun bool) bool {
	s.orphanMu.Lock()
	last := s.lastOrphanAt
	lastEpoch := s.lastOrphanEpoch
	needFollowup := s.lastOrphanNeedFollowup
	s.orphanMu.Unlock()
	if last.IsZero() {
		return true
	}
	interval := s.orphanInterval
	if interval <= 0 {
		interval = orphanReconcileInterval
	}
	if s.now().Sub(last) < interval {
		return false
	}
	if mutatedThisRun || needFollowup {
		return true
	}
	return s.epoch.Load() != lastEpoch
}

func (s *Service) logOrphanReport(dryRun bool, r thumbnail.ReconcileReport, elapsed time.Duration) {
	attrs := []any{
		"dryRun", dryRun,
		"scannedFiles", r.ScannedFiles,
		"orphanFiles", r.OrphanFiles,
		"orphanBytes", r.OrphanBytes,
		"deletedFiles", r.DeletedFiles,
		"deletedBytes", r.DeletedBytes,
		"skippedActiveFiles", r.SkippedActiveFiles,
		"skippedFreshFiles", r.SkippedFreshFiles,
		"legacyFlatFiles", r.LegacyFlatFiles,
		"emptyDirsRemoved", r.EmptyDirsRemoved,
		"elapsedMs", elapsed.Milliseconds(),
	}
	if r.OrphanFiles > 0 || r.DeletedFiles > 0 || r.EmptyDirsRemoved > 0 {
		s.logger.Info("缩略图孤儿对账完成", attrs...)
		return
	}
	s.logger.Debug("缩略图孤儿对账完成（无待回收孤儿）", attrs...)
}
