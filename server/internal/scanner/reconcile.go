// reconcile.go 负责扫描快照与当前文件/身份的短事务对账；不得持库锁遍历或探测视频。
package scanner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// reconcile 扫描收尾对账：对"库内有记录但文件树没看到"的消失集执行
// 移动合并或删除，计数直接累计进 res（合并会把 walk 阶段预记的 Added
// 回退——被合并的新路径不是"新增"，是老身份换了住址）。
//
// Phase 4 P4-3a：按 size_bytes 分桶；若失踪旧资产已有 content_sha256，
// 在库锁外经安全 os.Root 对同大小新增候选计算 SHA-256 精确比对：
//   - 哈希一致优先续接原 asset_id（即使 mtime 改变或跨目录搬家也不丢关联）；
//   - 同大小但哈希不同绝不误续接身份；
//   - 存量旧资产 content_sha256 为空时优雅回落既有 size+mtime 匹配逻辑。
func (s *Scanner) reconcile(ctx context.Context, lib db.Library, existing []db.ListScanAssetSnapshotsRow, seen map[string]struct{}, added []db.Asset, res *ScanResult) error {
	// 候选按 size_bytes 分桶并按既有 tie-break 预排序；每个候选至多算一次哈希、消费一次。
	sizeBuckets := make(map[int64][]db.Asset)
	for _, cand := range added {
		sizeBuckets[cand.SizeBytes] = append(sizeBuckets[cand.SizeBytes], cand)
	}
	for _, bucket := range sizeBuckets {
		sort.Slice(bucket, func(i, j int) bool {
			return bucket[i].CreatedAt > bucket[j].CreatedAt || (bucket[i].CreatedAt == bucket[j].CreatedAt && bucket[i].AssetID > bucket[j].AssetID)
		})
	}
	consumed := make(map[string]struct{}, len(added))
	candHashes := make(map[string]string)
	var libRoot *os.Root
	defer func() {
		if libRoot != nil {
			filing.CloseRoot(libRoot)
		}
	}()

	// reconcileDeleteBatchSize 控制对账删除的微批次上限（64 条/事务），
	// 批次间释放库锁、检查取消并让路前台，避免删除整目录时产生数百次独立 fsync。
	const reconcileDeleteBatchSize = 64

	missing := make([]db.ListScanAssetSnapshotsRow, 0)
	for _, gone := range existing {
		if _, ok := seen[gone.RelPath]; !ok {
			missing = append(missing, gone)
		}
	}
	yieldStreak := 0
	for start := 0; start < len(missing); start += reconcileDeleteBatchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.yieldForForeground(ctx, &yieldStreak); err != nil {
			return err
		}
		end := min(start+reconcileDeleteBatchSize, len(missing))
		chunk := missing[start:end]

		// 仅在存在同大小新增候选且旧资产已有哈希时，在库锁外惰性计算候选哈希，
		// 避免持库锁长时间读盘阻塞同库写入，也避免无候选时的任何磁盘 IO。
		for _, gone := range chunk {
			if err := ctx.Err(); err != nil {
				return err
			}
			if bucket := sizeBuckets[gone.SizeBytes]; len(bucket) > 0 {
				if snap, err := s.q.GetAsset(ctx, gone.AssetID); err == nil && snap.ContentSha256.Valid && snap.ContentSha256.String != "" {
					s.ensureBucketHashes(ctx, lib.RootPath, &libRoot, bucket, consumed, candHashes)
				}
			}
		}

		err := filing.WithLibraryGate(lib.ID, func() error {
			toDelete := make([]db.Asset, 0, len(chunk))
			for _, gone := range chunk {
				if err := ctx.Err(); err != nil {
					return err
				}
				current, err := s.q.GetAsset(ctx, gone.AssetID)
				if errors.Is(err, sql.ErrNoRows) {
					continue
				}
				if err != nil {
					return err
				}
				if current.RelPath != gone.RelPath || current.UpdatedAt != gone.UpdatedAt {
					continue
				}
				_, err = os.Stat(filepath.Join(lib.RootPath, filepath.FromSlash(gone.RelPath)))
				if err == nil {
					continue
				}
				if !errors.Is(err, os.ErrNotExist) {
					return err
				}
				cand, found, err := s.takeLiveMergeCandidate(ctx, lib, current, sizeBuckets[current.SizeBytes], consumed, candHashes)
				if err != nil {
					return err
				}
				if !found {
					toDelete = append(toDelete, current)
					continue
				}
				if err := s.applyMoveMerge(ctx, lib, current, cand); err != nil {
					return err
				}
				consumed[cand.AssetID] = struct{}{}
				res.Moved++
				res.Added--
			}
			if len(toDelete) > 0 {
				if err := s.deleteGoneBatch(ctx, lib, toDelete); err != nil {
					return err
				}
				res.Removed += len(toDelete)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// ensureBucketHashes 在库锁外经安全 os.Root 为尚未缓存的同大小候选计算 SHA-256。
// 单候选最多算一次；读盘失败/非常规文件/并发变更的候选记空串跳过（绝不误匹配）。
func (s *Scanner) ensureBucketHashes(ctx context.Context, rootPath string, rootPtr **os.Root, bucket []db.Asset, consumed map[string]struct{}, cache map[string]string) {
	if *rootPtr == nil {
		root, err := os.OpenRoot(rootPath)
		if err != nil {
			s.logger.Warn("scanner: 打开库根计算搬家候选哈希失败", "err", err)
			return
		}
		*rootPtr = root
	}
	root := *rootPtr
	yieldStreak := 0
	for _, cand := range bucket {
		if ctx.Err() != nil {
			return
		}
		if _, used := consumed[cand.AssetID]; used {
			continue
		}
		if _, cached := cache[cand.AssetID]; cached {
			continue
		}
		relOS := filepath.FromSlash(cand.RelPath)
		fi, err := root.Lstat(relOS)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			cache[cand.AssetID] = ""
			continue
		}
		if fi.Size() != cand.SizeBytes || store.FormatTimestamp(fi.ModTime()) != cand.Mtime {
			cache[cand.AssetID] = ""
			continue
		}
		if err := s.yieldForForeground(ctx, &yieldStreak); err != nil {
			return
		}
		digest, err := filing.FileSHA256InRoot(root, relOS)
		if err != nil || digest.Size != cand.SizeBytes {
			cache[cand.AssetID] = ""
			continue
		}
		cache[cand.AssetID] = digest.SHA256
	}
}

// takeLiveMergeCandidate 在同大小候选桶中为失踪资产挑选移动合并目标：
//   - 旧资产已有 content_sha256：严格按哈希一致匹配（同大小异哈希绝不误续接，
//     多哈希匹配时优先 mtime 一致者，其余沿用 CreatedAt/AssetID 降序）；
//   - 旧资产 content_sha256 为空：回落既有 size+mtime 精确匹配。
func (s *Scanner) takeLiveMergeCandidate(ctx context.Context, lib db.Library, gone db.Asset, bucket []db.Asset, consumed map[string]struct{}, candHashes map[string]string) (db.Asset, bool, error) {
	if len(bucket) == 0 {
		return db.Asset{}, false, nil
	}
	if gone.ContentSha256.Valid && gone.ContentSha256.String != "" {
		return s.takeLiveHashCandidate(ctx, lib, gone, bucket, consumed, candHashes)
	}
	return s.takeLiveMtimeCandidate(ctx, lib, gone, bucket, consumed)
}

func (s *Scanner) takeLiveHashCandidate(ctx context.Context, lib db.Library, gone db.Asset, bucket []db.Asset, consumed map[string]struct{}, candHashes map[string]string) (db.Asset, bool, error) {
	wantHash := gone.ContentSha256.String
	var (
		chosen     db.Asset
		chosenMhit bool
		matches    int
	)
	for _, cand := range bucket {
		if cand.AssetID == gone.AssetID {
			continue
		}
		if _, used := consumed[cand.AssetID]; used {
			continue
		}
		candHash := candHashes[cand.AssetID]
		if candHash == "" || candHash != wantHash {
			continue
		}
		live, err := s.verifyLiveCandidate(ctx, lib, cand)
		if err != nil {
			return db.Asset{}, false, err
		}
		if !live {
			continue
		}
		matches++
		mtimeHit := cand.Mtime == gone.Mtime
		// 桶已按 (CreatedAt DESC, AssetID DESC) 预排序：首次命中即为最新；
		// 仅当既有选中 mtime 不一致而当前候选 mtime 也一致时优先提升。
		if matches == 1 || (!chosenMhit && mtimeHit) {
			chosen = cand
			chosenMhit = mtimeHit
		}
	}
	if matches == 0 {
		return db.Asset{}, false, nil
	}
	if matches > 1 {
		s.logger.Warn("scanner: 按哈希移动合并有多个同指纹候选，选择优先匹配项",
			"oldPath", gone.RelPath, "newPath", chosen.RelPath, "candidates", matches)
	}
	return chosen, true, nil
}

func (s *Scanner) takeLiveMtimeCandidate(ctx context.Context, lib db.Library, gone db.Asset, bucket []db.Asset, consumed map[string]struct{}) (db.Asset, bool, error) {
	var (
		chosen  db.Asset
		matches int
	)
	for _, cand := range bucket {
		if cand.AssetID == gone.AssetID || cand.Mtime != gone.Mtime {
			continue
		}
		if _, used := consumed[cand.AssetID]; used {
			continue
		}
		live, err := s.verifyLiveCandidate(ctx, lib, cand)
		if err != nil {
			return db.Asset{}, false, err
		}
		if !live {
			continue
		}
		matches++
		if matches == 1 {
			chosen = cand
		}
	}
	if matches == 0 {
		return db.Asset{}, false, nil
	}
	if matches > 1 {
		s.logger.Warn("scanner: 移动合并快照有多个候选，选择最新有效身份",
			"oldPath", gone.RelPath, "newPath", chosen.RelPath, "candidates", matches)
	}
	return chosen, true, nil
}

// verifyLiveCandidate 锁内复核候选仍是同一 DB 身份与磁盘文件（size+mtime 未漂移）。
func (s *Scanner) verifyLiveCandidate(ctx context.Context, lib db.Library, cand db.Asset) (bool, error) {
	current, err := s.q.GetAsset(ctx, cand.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if current.RelPath != cand.RelPath || current.UpdatedAt != cand.UpdatedAt {
		return false, nil
	}
	fi, err := os.Stat(filepath.Join(lib.RootPath, filepath.FromSlash(cand.RelPath)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fi.Size() != cand.SizeBytes || store.FormatTimestamp(fi.ModTime()) != cand.Mtime {
		return false, nil
	}
	return true, nil
}

// deleteGoneBatch 在单个短事务内批量清理消失资产及其作者 TXT 作品行（保持 synchronous=FULL 不变，
// view_events 无外键，事件流天然保留）。TXT 作品行与资产行同事务先删行再删资产
// （反过来外键级联清空关联后就无法知道该删哪些作者块）。
func (s *Scanner) deleteGoneBatch(ctx context.Context, lib db.Library, items []db.Asset) error {
	if len(items) == 0 {
		return nil
	}
	if s.conn == nil {
		return errors.New("scanner: 删除对账需要事务连接")
	}
	if err := s.runAssetTx(ctx, func(q *db.Queries) error {
		attacher := &authorattach.Service{Logger: s.logger}
		now := s.now()
		for _, gone := range items {
			if err := attacher.DropAssetWorks(ctx, q, now, gone.AssetID, gone.FileName); err != nil {
				return fmt.Errorf("清理作者TXT作品行 %s: %w", gone.RelPath, err)
			}
			if err := q.DeleteAsset(ctx, gone.AssetID); err != nil {
				return fmt.Errorf("删除消失资产 %s: %w", gone.RelPath, err)
			}
		}
		return nil
	}); err != nil {
		return fmt.Errorf("scanner: 批量删除消失资产（%d 条）: %w", len(items), err)
	}
	for _, gone := range items {
		s.logger.Info("scanner: 文件消失，删除记录与TXT作品行（view_events 事件流保留）",
			"libraryId", lib.ID, "relPath", gone.RelPath, "assetId", gone.AssetID)
	}
	return nil
}

// applyMoveMerge 把消失记录的身份搬到新路径（ARCHITECTURE §6 启发式）。
// 顺序严格：先删新插入的记录释放 (library_id, rel_path) 唯一索引，
// 再 UPDATE 旧身份的路径属性；颠倒会撞唯一约束。
// cos 库在改路径后按新 rel 重算作者关联（作者目录整体改名是移动合并的
// 典型场景：旧目录文件消失+新目录文件出现且 size+mtime 一致）；normal
// 库不重算——文件名不变，出处/角色匹配结果不变（文件头注释）。
func (s *Scanner) applyMoveMerge(ctx context.Context, lib db.Library, gone, cand db.Asset) error {
	if gone.AssetID == cand.AssetID {
		return nil
	}
	// 删除候选与迁移旧身份必须一起提交；失败回滚不能级联损失候选关联。
	if s.conn == nil {
		return errors.New("scanner: 移动合并需要事务连接")
	}
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("scanner: 开启移动合并事务 %s→%s: %w", gone.RelPath, cand.RelPath, err)
	}
	defer func() {
		if rerr := tx.Rollback(); rerr != nil && !errors.Is(rerr, sql.ErrTxDone) {
			s.logger.WarnContext(ctx, "scanner: 移动合并事务回滚失败", "error", rerr)
		}
	}()
	qtx := s.q.WithTx(tx)
	now := s.now()
	nowStr := store.FormatTimestamp(now)
	// 改名/移动合并=旧身份换路径：TXT 作品行必须同事务由旧文件名替换为
	// 新文件名（只追加会留下旧行，下次统一重建即成无文件可匹配的污染）。
	if err := (&authorattach.Service{Logger: s.logger}).RenameAssetWorks(
		ctx, qtx, now, gone.AssetID, path.Base(gone.RelPath), path.Base(cand.RelPath)); err != nil {
		return fmt.Errorf("scanner: 移动合并 %s→%s: 更新作者TXT作品行: %w", gone.RelPath, cand.RelPath, err)
	}
	if err := qtx.DeleteAsset(ctx, cand.AssetID); err != nil {
		return fmt.Errorf("scanner: 移动合并 %s→%s: %w", gone.RelPath, cand.RelPath, err)
	}
	if _, err := qtx.MoveAssetPath(ctx, db.MoveAssetPathParams{
		RelPath: cand.RelPath, FileName: cand.FileName,
		UpdatedAt: nowStr, AssetID: gone.AssetID,
	}); err != nil {
		return fmt.Errorf("scanner: 移动合并 %s→%s: %w", gone.RelPath, cand.RelPath, err)
	}
	// 按哈希续接跨工具/改 mtime 搬家时，同事务同步最新 mtime，避免下次扫描误判内容变更并清空 content_sha256。
	if cand.Mtime != gone.Mtime {
		if err := store.UpdateAssetMtime(ctx, tx, gone.AssetID, cand.Mtime, nowStr); err != nil {
			return fmt.Errorf("scanner: 移动合并 %s→%s: %w", gone.RelPath, cand.RelPath, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("scanner: 提交移动合并 %s→%s: %w", gone.RelPath, cand.RelPath, err)
	}

	if lib.Kind == LibraryKindCos {
		// 新路径的作者目录可能不同于旧目录：重算保证映射正确；失败只
		// 警告——重扫自愈（重扫按目录重建关联，见 ingestCosFile）。
		if err := s.recomputeCosAuthor(ctx, gone.AssetID, cand.RelPath); err != nil {
			s.logger.Warn("scanner: 移动合并后重算 COS 作者失败（重扫自愈）",
				"assetId", gone.AssetID, "err", err)
		}
	} else if cand.FileName != gone.FileName {
		// 按哈希续接跨目录改名时（P4-3a），normal 库文件名变化可能改变出处/角色，
		// 显式重算富化避免后续 size+mtime 快路径永久保留旧出处/角色（P4-3 审查 P2 修复）。
		if err := s.EnrichAsset(ctx, lib.ID, gone.AssetID); err != nil {
			s.logger.Warn("scanner: 移动合并改名后重算 normal 富化失败（重扫自愈）",
				"assetId", gone.AssetID, "err", err)
		}
	}
	// 审计日志（adr/0004「合并操作记录审计日志（可追溯）」）。
	s.logger.Info("scanner: 移动合并（身份保留，路径属性更新）",
		"assetId", gone.AssetID, "oldPath", gone.RelPath, "newPath", cand.RelPath)
	return nil
}

// pickMergeCandidate 在候选池中为消失记录找移动合并候选。
// 纯函数（领域规则，便于单测）：匹配条件 = size 与 mtime 字符串完全一致
// （rename/move 不改文件内容与 mtime；任何一项变了都视为"删旧+增新"）。
// 返回 (选中下标, 匹配数)；无候选时下标为 -1。
// 多候选歧义（同名同尺寸批量拷贝后原件消失）：取 (created_at, asset_id)
// 字典序最新者——created_at 同毫秒时 UUIDv7 的时间前缀保证 asset_id
// 字典序仍是时间序，排序确定性可复现。匹配数>1 由调用方 warn 留痕。
func pickMergeCandidate(candidates []db.Asset, gone db.Asset) (best, matches int) {
	best = -1
	for i, c := range candidates {
		if c.SizeBytes != gone.SizeBytes || c.Mtime != gone.Mtime {
			continue
		}
		matches++
		if best < 0 || c.CreatedAt > candidates[best].CreatedAt ||
			(c.CreatedAt == candidates[best].CreatedAt && c.AssetID > candidates[best].AssetID) {
			best = i
		}
	}
	return best, matches
}
