package mediawrite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/eventstats"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

const (
	maxMergeBatchSize    = 100
	maxIdempotencyKeyLen = 128
)

// MergeDuplicatesRequest 是人工触发同指纹重复资产合并的请求参数（Phase 4 D-11 / ADR-0059）。
type MergeDuplicatesRequest struct {
	KeepAssetID    string
	MergeAssetIDs  []string
	IdempotencyKey string
}

// MergedTrashItem 记录被合并并移入回收站的单个副本原件。
type MergedTrashItem struct {
	AssetID   string `json:"assetId"`
	LibraryID string `json:"libraryId"`
	RelPath   string `json:"relPath"`
	TrashID   string `json:"trashId"`
}

// MergeDuplicatesResult 是同指纹重复合并的持久化回执结构（同时写入 asset_merges.result_json）。
type MergeDuplicatesResult struct {
	MergeID           string            `json:"mergeId"`
	KeepAssetID       string            `json:"keepAssetId"`
	MergedAssetIDs    []string          `json:"mergedAssetIds"`
	ContentSHA256     string            `json:"contentSha256"`
	LibraryKind       string            `json:"libraryKind"`
	ReclaimedBytes    int64             `json:"reclaimedBytes"`
	TrashedItems      []MergedTrashItem `json:"trashedItems"`
	MigratedSubtitles []string          `json:"migratedSubtitles"`
	Warnings          []string          `json:"warnings"`
	Replayed          bool              `json:"replayed"`
	CreatedAt         string            `json:"createdAt"`
}

type dedupMergeIntentPayload struct {
	KeepAssetID       string                  `json:"keepAssetId"`
	PreviousTrashID   string                  `json:"previousTrashId"`
	MigratedSubtitles []subtitle.MigratedPair `json:"migratedSubtitles,omitempty"`
}

type stagedTrashMove struct {
	meta     store.MergeAssetMeta
	trashID  string
	trashRel string
	metaFile string
	intentID string
}

// MergeDuplicates 显式人工同指纹合并：幂等复核 → 同库类型与同哈希硬校验 → 全序加锁
// → 双 os.Root 移副本入回收站与外挂字幕随动迁移 → 单写事务全表守恒、ADR-0059 事件归并与统计重算、
// 写 asset_merges 审计并清 file_intents → 锁外清理副本缩略图与通知。
func (s *Service) MergeDuplicates(ctx context.Context, req MergeDuplicatesRequest) (MergeDuplicatesResult, error) {
	keepID, mergeIDs, canonicalIDs, idemKey, err := validateMergeRequest(req)
	if err != nil {
		return MergeDuplicatesResult{}, err
	}
	if idemKey != "" {
		if replayed, hit, err := s.tryReplayMerge(ctx, idemKey, keepID, canonicalIDs); hit || err != nil {
			return replayed, err
		}
	}

	keepMeta, dupMetas, err := s.loadAndValidateMergeMetas(ctx, keepID, mergeIDs)
	if err != nil {
		// 并发同幂等键请求可能在首次 tryReplayMerge 之后、loadAndValidateMergeMetas 之前提交并删除了副本行；
		// 遇 AssetMissing 时补查一次幂等记录，避免竞态重试误返 404（#99 P2 修复）。
		var failure *Failure
		if idemKey != "" && errors.As(err, &failure) && failure.Kind == AssetMissing {
			if replayed, hit, rerr := s.tryReplayMerge(ctx, idemKey, keepID, canonicalIDs); hit || rerr != nil {
				return replayed, rerr
			}
		}
		return MergeDuplicatesResult{}, err
	}
	unlockAll := lockMergeLibraries(keepMeta, dupMetas)
	result, err := s.executeMergeLocked(ctx, keepID, mergeIDs, canonicalIDs, idemKey)
	unlockAll()
	if err != nil {
		return MergeDuplicatesResult{}, err
	}
	if !result.Replayed {
		s.finalizeMergePostCommit(ctx, keepMeta, dupMetas)
	}
	return result, nil
}

func validateMergeRequest(req MergeDuplicatesRequest) (string, []string, []string, string, error) {
	keepID := strings.TrimSpace(req.KeepAssetID)
	idemKey := strings.TrimSpace(req.IdempotencyKey)
	if keepID == "" || len(req.MergeAssetIDs) == 0 || len(req.MergeAssetIDs) > maxMergeBatchSize {
		return "", nil, nil, "", fail(InvalidMergeInput, "keepAssetId 与 mergeAssetIds(1-100) 必填", nil)
	}
	if len(idemKey) > maxIdempotencyKeyLen {
		return "", nil, nil, "", fail(InvalidMergeInput, "idempotencyKey 超过长度上限", nil)
	}
	seen := make(map[string]struct{}, len(req.MergeAssetIDs)+1)
	seen[keepID] = struct{}{}
	mergeIDs := make([]string, 0, len(req.MergeAssetIDs))
	for _, raw := range req.MergeAssetIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return "", nil, nil, "", fail(InvalidMergeInput, "mergeAssetIds 不得包含空值", nil)
		}
		if _, dup := seen[id]; dup {
			return "", nil, nil, "", fail(InvalidMergeInput, "mergeAssetIds 不得包含 keepAssetId 或重复项", nil)
		}
		seen[id] = struct{}{}
		mergeIDs = append(mergeIDs, id)
	}
	canonical := append([]string(nil), mergeIDs...)
	sort.Strings(canonical)
	return keepID, mergeIDs, canonical, idemKey, nil
}

func (s *Service) tryReplayMerge(ctx context.Context, idemKey, keepID string, canonicalMergeIDs []string) (MergeDuplicatesResult, bool, error) {
	rec, err := store.GetAssetMergeByIdempotencyKey(ctx, s.conn, idemKey)
	if errors.Is(err, sql.ErrNoRows) {
		return MergeDuplicatesResult{}, false, nil
	}
	if err != nil {
		return MergeDuplicatesResult{}, false, fail(InternalFailure, "查询合并幂等记录", err)
	}
	var recordedIDs []string
	if err := json.Unmarshal([]byte(rec.MergedAssetIDsJSON), &recordedIDs); err != nil {
		return MergeDuplicatesResult{}, false, fail(InternalFailure, "解析合并审计记录", err)
	}
	sort.Strings(recordedIDs)
	if rec.KeepAssetID != keepID || !slices.Equal(recordedIDs, canonicalMergeIDs) {
		return MergeDuplicatesResult{}, true, fail(IdempotencyConflict, "idempotencyKey 已被不同参数的合并请求使用", nil)
	}
	var res MergeDuplicatesResult
	if err := json.Unmarshal([]byte(rec.ResultJSON), &res); err != nil {
		return MergeDuplicatesResult{}, false, fail(InternalFailure, "反序列化合并回执", err)
	}
	res.Replayed = true
	return res, true, nil
}

func (s *Service) loadAndValidateMergeMetas(ctx context.Context, keepID string, mergeIDs []string) (store.MergeAssetMeta, []store.MergeAssetMeta, error) {
	keepMeta, err := store.GetMergeAssetMeta(ctx, s.conn, keepID)
	if errors.Is(err, sql.ErrNoRows) {
		return store.MergeAssetMeta{}, nil, fail(AssetMissing, "保留资产不存在", nil)
	}
	if err != nil {
		return store.MergeAssetMeta{}, nil, fail(InternalFailure, "查询保留资产", err)
	}
	if !keepMeta.LibraryEnabled {
		return store.MergeAssetMeta{}, nil, fail(AssetMissing, "保留资产所属媒体库已停用", nil)
	}
	if keepMeta.ContentSHA256 == "" {
		return store.MergeAssetMeta{}, nil, fail(ContentHashMismatch, "保留资产尚未完成内容哈希计算", nil)
	}

	dups := make([]store.MergeAssetMeta, 0, len(mergeIDs))
	for _, id := range mergeIDs {
		dup, derr := store.GetMergeAssetMeta(ctx, s.conn, id)
		if errors.Is(derr, sql.ErrNoRows) {
			return store.MergeAssetMeta{}, nil, fail(AssetMissing, "待合并资产不存在", nil)
		}
		if derr != nil {
			return store.MergeAssetMeta{}, nil, fail(InternalFailure, "查询待合并资产", derr)
		}
		if !dup.LibraryEnabled {
			return store.MergeAssetMeta{}, nil, fail(AssetMissing, "待合并资产所属媒体库已停用", nil)
		}
		if dup.LibraryKind != keepMeta.LibraryKind {
			return store.MergeAssetMeta{}, nil, fail(CrossLibraryKindMergeForbidden, "禁止跨库类型合并（normal 与 cos 必须隔离）", nil)
		}
		if dup.ContentSHA256 == "" || dup.ContentSHA256 != keepMeta.ContentSHA256 {
			return store.MergeAssetMeta{}, nil, fail(ContentHashMismatch, "待合并资产内容哈希缺失或与保留资产不一致", nil)
		}
		dups = append(dups, dup)
	}
	return keepMeta, dups, nil
}

// lockMergeLibraries 按全局固定顺序加锁（先 trashOperationGate，再按库 ID 字典序升序），杜绝并发死锁。
func lockMergeLibraries(keep store.MergeAssetMeta, dups []store.MergeAssetMeta) func() {
	libSet := map[string]struct{}{keep.LibraryID: {}}
	for _, d := range dups {
		libSet[d.LibraryID] = struct{}{}
	}
	libs := make([]string, 0, len(libSet))
	for id := range libSet {
		libs = append(libs, id)
	}
	sort.Strings(libs)

	unlocks := make([]func(), 0, len(libs)+1)
	unlocks = append(unlocks, filing.LockLibrary(trashOperationGate))
	for _, libID := range libs {
		unlocks = append(unlocks, filing.LockLibrary(libID))
	}
	return func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
}

func (s *Service) executeMergeLocked(ctx context.Context, keepID string, mergeIDs, canonicalIDs []string, idemKey string) (MergeDuplicatesResult, error) {
	if idemKey != "" {
		if replayed, hit, err := s.tryReplayMerge(ctx, idemKey, keepID, canonicalIDs); hit || err != nil {
			return replayed, err
		}
	}
	keepMeta, dupMetas, err := s.loadAndValidateMergeMetas(ctx, keepID, mergeIDs)
	if err != nil {
		return MergeDuplicatesResult{}, err
	}

	now := s.now()
	staged, trashedItems, warnings, err := s.stageMergeCopiesToTrash(ctx, keepMeta, dupMetas, now)
	if err != nil {
		return MergeDuplicatesResult{}, err
	}

	// 外挂字幕随动迁移（在事务提交前执行以便准确写入不可篡改 result_json，事务失败时精确回滚；
	// 并同步记入对应副本的 dedup_merge 意图 payload 供崩溃重启回迁）。
	keepAbs := filepath.Join(keepMeta.RootPath, filepath.FromSlash(keepMeta.RelPath))
	migratedSubs := []string{}
	var migratedPairs []subtitle.MigratedPair
	stagedByAsset := make(map[string]stagedTrashMove, len(staged))
	for _, st := range staged {
		stagedByAsset[st.meta.AssetID] = st
	}
	for _, dup := range dupMetas {
		dupAbs := filepath.Join(dup.RootPath, filepath.FromSlash(dup.RelPath))
		moved, pairs, subWarns := subtitle.MigrateSidecarsWithPairs(dup.RootPath, dupAbs, keepMeta.RootPath, keepAbs)
		migratedSubs = append(migratedSubs, moved...)
		migratedPairs = append(migratedPairs, pairs...)
		warnings = append(warnings, subWarns...)
		if len(pairs) > 0 {
			if st, ok := stagedByAsset[dup.AssetID]; ok {
				updatedPayload, _ := json.Marshal(dedupMergeIntentPayload{
					KeepAssetID:       keepMeta.AssetID,
					PreviousTrashID:   st.trashID,
					MigratedSubtitles: pairs,
				})
				_ = store.UpdateFileIntentStage(ctx, s.conn, st.intentID, "", string(updatedPayload), store.FormatTimestamp(s.now()))
			}
		}
	}

	var reclaimedBytes int64
	for _, dup := range dupMetas {
		reclaimedBytes += dup.SizeBytes
	}
	if warnings == nil {
		warnings = []string{}
	}
	result := MergeDuplicatesResult{
		MergeID:           uuid.NewString(),
		KeepAssetID:       keepMeta.AssetID,
		MergedAssetIDs:    append([]string(nil), mergeIDs...),
		ContentSHA256:     keepMeta.ContentSHA256,
		LibraryKind:       keepMeta.LibraryKind,
		ReclaimedBytes:    reclaimedBytes,
		TrashedItems:      trashedItems,
		MigratedSubtitles: migratedSubs,
		Warnings:          warnings,
		Replayed:          false,
		CreatedAt:         store.FormatTimestamp(now),
	}
	if err := s.commitDedupMergeTx(ctx, keepMeta, dupMetas, staged, canonicalIDs, idemKey, result, now); err != nil {
		s.rollbackMigratedSubtitles(migratedPairs)
		s.rollbackStagedTrashMoves(ctx, staged, err)
		return MergeDuplicatesResult{}, err
	}
	return result, nil
}

func (s *Service) stageMergeCopiesToTrash(
	ctx context.Context,
	keepMeta store.MergeAssetMeta,
	dupMetas []store.MergeAssetMeta,
	now time.Time,
) ([]stagedTrashMove, []MergedTrashItem, []string, error) {
	staged := make([]stagedTrashMove, 0, len(dupMetas))
	trashed := make([]MergedTrashItem, 0, len(dupMetas))
	var warnings []string

	for _, dup := range dupMetas {
		srcAbs := filepath.Join(dup.RootPath, filepath.FromSlash(dup.RelPath))
		if !filing.PathWithinRoot(dup.RootPath, srcAbs) {
			s.rollbackStagedTrashMoves(ctx, staged, ErrTargetEscape)
			return nil, nil, nil, fail(InvalidAssetPath, "待合并资产路径越界", nil)
		}
		srcRelOS := filepath.FromSlash(dup.RelPath)
		trashFile, metaFile, err := filing.TrashPathFor(s.cfg.DataDir, dup.RelPath, now, dup.AssetID)
		if err != nil {
			s.rollbackStagedTrashMoves(ctx, staged, err)
			return nil, nil, nil, fail(InvalidTrashPath, "计算副本回收站路径失败", err)
		}
		trashID := fmt.Sprintf("%019d", now.UnixNano()) + trashIDSep + dup.AssetID

		libRoot, trashRoot, trashRel, err := s.openTrashMoveRoots(dup.RootPath, srcRelOS, trashFile)
		if err != nil {
			var failure *Failure
			if errors.As(err, &failure) && failure.Kind == MediaFileMissing {
				warnings = append(warnings, fmt.Sprintf("副本磁盘文件已缺失，跳过物理移入回收站：%s", dup.RelPath))
				continue
			}
			s.rollbackStagedTrashMoves(ctx, staged, err)
			return nil, nil, nil, err
		}
		payloadBytes, _ := json.Marshal(dedupMergeIntentPayload{
			KeepAssetID:     keepMeta.AssetID,
			PreviousTrashID: trashID,
		})
		intent := s.newIntent(store.FileIntentDedupMerge, dup.LibraryID, dup.AssetID, dup.RelPath, dup.RelPath, "", string(payloadBytes))
		if err := store.CreateFileIntent(ctx, s.conn, intent); err != nil {
			filing.CloseRoot(trashRoot)
			filing.CloseRoot(libRoot)
			s.rollbackStagedTrashMoves(ctx, staged, err)
			return nil, nil, nil, fail(InternalFailure, "记录合并回收站意图", err)
		}
		if err := s.moveBetweenRoots(libRoot, srcRelOS, trashRoot, trashRel); err != nil {
			if !errors.Is(err, filing.ErrMoveTargetExists) && !errors.Is(err, filing.ErrMoveDidNotCreateTarget) {
				s.cleanupMoveResidueBetweenRoots(libRoot, srcRelOS, trashRoot, trashRel)
			}
			s.deleteIntentBestEffort(ctx, intent.IntentID)
			filing.CloseRoot(trashRoot)
			filing.CloseRoot(libRoot)
			s.rollbackStagedTrashMoves(ctx, staged, err)
			return nil, nil, nil, fail(InternalFailure, "合并副本移入回收站", err)
		}
		meta := filing.TrashMeta{
			AssetID:      dup.AssetID,
			LibraryID:    dup.LibraryID,
			OriginalPath: dup.RelPath,
			MediaType:    dup.MediaType,
			DeletedAt:    now,
		}
		if err := writeTrashMeta(metaFile, meta); err != nil {
			_ = s.moveBetweenRoots(trashRoot, trashRel, libRoot, srcRelOS)
			s.deleteIntentBestEffort(ctx, intent.IntentID)
			filing.CloseRoot(trashRoot)
			filing.CloseRoot(libRoot)
			s.rollbackStagedTrashMoves(ctx, staged, err)
			return nil, nil, nil, fail(InternalFailure, "写入副本回收站元数据", err)
		}
		filing.CloseRoot(trashRoot)
		filing.CloseRoot(libRoot)
		staged = append(staged, stagedTrashMove{
			meta: dup, trashID: trashID, trashRel: trashRel, metaFile: metaFile, intentID: intent.IntentID,
		})
		trashed = append(trashed, MergedTrashItem{
			AssetID: dup.AssetID, LibraryID: dup.LibraryID, RelPath: dup.RelPath, TrashID: trashID,
		})
	}
	return staged, trashed, warnings, nil
}

func (s *Service) commitDedupMergeTx(
	ctx context.Context,
	keepMeta store.MergeAssetMeta,
	dupMetas []store.MergeAssetMeta,
	staged []stagedTrashMove,
	canonicalIDs []string,
	idemKey string,
	result MergeDuplicatesResult,
	now time.Time,
) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fail(InternalFailure, "开启同指纹合并事务", err)
	}
	defer s.rollback(tx, "同指纹重复合并")
	qtx := s.q.WithTx(tx)
	nowStr := store.FormatTimestamp(now)

	for _, dup := range dupMetas {
		if err := store.MergeViewEventsForAsset(ctx, tx, keepMeta.AssetID, dup.AssetID); err != nil {
			return fail(InternalFailure, "归并浏览事件", err)
		}
		if err := store.MergeAssetAssociations(ctx, tx, keepMeta.AssetID, dup.AssetID, nowStr); err != nil {
			return fail(InternalFailure, "归并资产关联", err)
		}
	}
	if err := eventstats.RebuildInTx(ctx, db.New(tx), keepMeta.AssetID); err != nil {
		return fail(InternalFailure, "重算保留资产日统计", err)
	}
	attacher := &authorattach.Service{Logger: s.logger}
	if err := attacher.RecordAssetWorks(ctx, qtx, now, keepMeta.AssetID); err != nil {
		return fail(InternalFailure, "同步保留资产作者TXT作品行", err)
	}
	for _, dup := range dupMetas {
		if err := qtx.DeleteAsset(ctx, dup.AssetID); err != nil {
			return fail(InternalFailure, "删除已合并副本记录", err)
		}
	}
	// 删除副本行后再调 DropAssetWorks：当库内已无其他同名资产时自动清掉孤立作品行，
	// 若与 keepAsset 或其他活资产同名则安全保留。
	for _, dup := range dupMetas {
		if err := attacher.DropAssetWorks(ctx, qtx, now, dup.AssetID, dup.FileName); err != nil {
			return fail(InternalFailure, "清理已合并副本作者TXT作品行", err)
		}
	}

	canonicalJSON, _ := json.Marshal(canonicalIDs)
	resultJSON, _ := json.Marshal(result)
	if err := store.InsertAssetMerge(ctx, tx, store.AssetMergeRecord{
		MergeID:            result.MergeID,
		IdempotencyKey:     idemKey,
		KeepAssetID:        keepMeta.AssetID,
		MergedAssetIDsJSON: string(canonicalJSON),
		ContentSHA256:      keepMeta.ContentSHA256,
		LibraryKind:        keepMeta.LibraryKind,
		ResultJSON:         string(resultJSON),
		CreatedAt:          nowStr,
	}); err != nil {
		return fail(InternalFailure, "写入同指纹合并审计记录", err)
	}
	for _, st := range staged {
		if err := store.DeleteFileIntent(ctx, tx, st.intentID); err != nil {
			return fail(InternalFailure, "清理合并文件意图", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fail(InternalFailure, "提交同指纹合并事务", err)
	}
	return nil
}

func (s *Service) rollbackStagedTrashMoves(ctx context.Context, staged []stagedTrashMove, cause error) {
	trashRootPath := filepath.Join(s.cfg.DataDir, filing.TrashRootName)
	trashRoot, err := os.OpenRoot(trashRootPath)
	if err != nil {
		s.logger.Error("合并回滚打开回收站根失败（副本保留于回收站与意图）", "cause", cause, "err", err)
		return
	}
	defer filing.CloseRoot(trashRoot)

	for i := len(staged) - 1; i >= 0; i-- {
		st := staged[i]
		libRoot, lerr := os.OpenRoot(st.meta.RootPath)
		if lerr != nil {
			s.logger.Error("合并回滚打开库根失败（副本保留于回收站与意图）", "assetId", st.meta.AssetID, "err", lerr)
			continue
		}
		if rbErr := s.moveBetweenRoots(trashRoot, st.trashRel, libRoot, filepath.FromSlash(st.meta.RelPath)); rbErr != nil {
			s.logger.Error("合并回滚还原副本失败（副本保留于回收站与意图）", "assetId", st.meta.AssetID, "err", rbErr)
			filing.CloseRoot(libRoot)
			continue
		}
		filing.CloseRoot(libRoot)
		_ = os.Remove(st.metaFile)
		s.deleteIntentBestEffort(ctx, st.intentID)
	}
}

func (s *Service) rollbackMigratedSubtitles(pairs []subtitle.MigratedPair) {
	for _, err := range subtitle.RollbackMigratedPairs(pairs) {
		s.logger.Warn("合并失败后回滚外挂字幕失败", "err", err)
	}
}

func (s *Service) finalizeMergePostCommit(ctx context.Context, keep store.MergeAssetMeta, dups []store.MergeAssetMeta) {
	if s.thumbs != nil {
		for _, dup := range dups {
			s.thumbs.DeleteAssetThumbs(dup.AssetID)
		}
	}
	(&authorattach.MirrorWriter{Logger: s.logger}).Refresh(ctx, s.q)
	s.PublishLibraryChanged(events.LibraryChangeScope{LibraryID: keep.LibraryID, AssetID: keep.AssetID})
	notified := map[string]struct{}{keep.LibraryID: {}}
	for _, dup := range dups {
		if _, ok := notified[dup.LibraryID]; ok {
			continue
		}
		notified[dup.LibraryID] = struct{}{}
		s.PublishLibraryChanged(events.LibraryChangeScope{LibraryID: dup.LibraryID})
	}
	s.RefreshLibraryFileMetrics()
	s.RefreshTrashMetrics()
}
