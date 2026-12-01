package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// MoveRequest 是整理意图；空目标目录为库根，未给/空新名保留原名。
type MoveRequest struct {
	TargetDirectory string
	NewName         *string
}

// MoveAsset 保留资产身份/关联，只改路径属性；先文件后库行，提交失败尝试无覆盖回滚。
func (s *Service) MoveAsset(ctx context.Context, assetID string, req MoveRequest) error {
	row, err := s.q.GetAssetWithLibrary(ctx, assetID)
	if errors.Is(err, sql.ErrNoRows) {
		return fail(AssetMissing, "资产不存在", nil)
	}
	if err != nil {
		return fail(InternalFailure, "查询资产", err)
	}
	dir := req.TargetDirectory
	if dir != "" {
		dir, err = filing.NormalizeRelPath(dir)
		if err != nil {
			return fail(InvalidDirectory, "目标目录不合法", err)
		}
	}
	name := path.Base(row.RelPath)
	if req.NewName != nil && *req.NewName != "" {
		// JSON 解码可能把客户端坏 UTF-8 替换为 U+FFFD；显式改名不能把
		// 已损坏的名称发布到文件、TXT 和富化。上传的既有清洗语义不变。
		if !utf8.ValidString(*req.NewName) || strings.ContainsRune(*req.NewName, utf8.RuneError) {
			return fail(InvalidFilename, "新文件名包含编码替换符", nil)
		}
		name, err = filing.SanitizeFilename(*req.NewName)
		if err != nil {
			return fail(InvalidFilename, "新文件名不合法", err)
		}
	}
	newRel := path.Join(dir, name)
	if newRel == row.RelPath {
		return nil
	} // 幂等请求不更新时刻/富化/广播。
	if err := filing.WithLibraryGate(row.LibraryID, func() error {
		return s.commitMove(ctx, row, newRel, name)
	}); err != nil {
		return err
	}
	// 改名/移动的 size+mtime 不变，扫描不会自然重 ingest，必须显式重算富化。
	if err := s.enrichAsset(ctx, row.LibraryID, row.AssetID); err != nil {
		s.logger.Warn("移动后重算出处失败（可重扫自愈）", "err", err, "assetId", row.AssetID)
	}
	(&authorattach.MirrorWriter{Logger: s.logger}).Refresh(ctx, s.q)
	s.PublishLibraryChanged(events.LibraryChangeScope{LibraryID: row.LibraryID, AssetID: row.AssetID})
	return nil
}

// commitMove 在库锁内实时复核身份/根/路径和目标占用，完成文件+库行或尝试回滚。
func (s *Service) commitMove(ctx context.Context, row db.GetAssetWithLibraryRow, newRel, name string) error {
	current, err := s.q.GetAssetWithLibrary(ctx, row.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		return fail(AssetMissing, "资产不存在", nil)
	}
	if err != nil {
		return fail(InternalFailure, "复核移动资产", err)
	}
	if current.LibraryID != row.LibraryID || current.RelPath != row.RelPath || current.RootPath != row.RootPath {
		return fail(MoveRecordConflict, "资产位置已经变化", nil)
	}
	source := filepath.Join(row.RootPath, filepath.FromSlash(row.RelPath))
	target := filepath.Join(row.RootPath, filepath.FromSlash(newRel))
	if !filing.PathWithinRoot(row.RootPath, source) || !filing.PathWithinRoot(row.RootPath, target) {
		return fail(MovePathEscape, "移动路径不合法", nil)
	}
	root, err := os.OpenRoot(row.RootPath)
	if err != nil {
		return fail(InternalFailure, "打开媒体库", err)
	}
	defer filing.CloseRoot(root)
	if err := s.checkMoveTarget(ctx, root, row.LibraryID, row.AssetID, row.RelPath, newRel); err != nil {
		return err
	}
	if err := root.MkdirAll(filepath.FromSlash(path.Dir(newRel)), dirPerm); err != nil {
		return fail(InternalFailure, "创建目标目录", err)
	}
	intent := s.newIntent(store.FileIntentMove, row.LibraryID, row.AssetID, row.RelPath, newRel, "", "")
	if err := store.CreateFileIntent(ctx, s.conn, intent); err != nil {
		return fail(InternalFailure, "记录移动意图", err)
	}
	sourceRel, targetRel := filepath.FromSlash(row.RelPath), filepath.FromSlash(newRel)
	// 先改名再开 SQLite IMMEDIATE 写事务：避免改名失败时持有全局写锁再去 s.conn 删意图引发自死锁。
	if err := s.renameFile(root, sourceRel, targetRel); err != nil {
		s.deleteIntentBestEffort(ctx, intent.IntentID)
		if errors.Is(err, filing.ErrMoveTargetExists) {
			return fail(MoveFileConflict, "目标位置已有同名文件", err)
		}
		return fail(InternalFailure, "移动文件", err)
	}
	updateErr := s.commitMoveTx(ctx, row, newRel, name, intent.IntentID)
	if updateErr != nil {
		if rollbackErr := s.renameFile(root, targetRel, sourceRel); rollbackErr != nil {
			// 回滚文件也失败时保留 file_intents 记录，供进程重启恢复接手。
			s.logger.Error("更新移动资料失败且文件回滚失败（原件与意图保留）", "err", updateErr, "rollbackErr", rollbackErr, "assetId", row.AssetID)
			return fail(InternalFailure, "更新移动资料并回滚", errors.Join(updateErr, fmt.Errorf("回滚移动: %w", rollbackErr)))
		}
		// commitMoveTx 返回前已显式 Rollback 释放写锁，此处可安全经 s.conn 清理意图。
		s.deleteIntentBestEffort(ctx, intent.IntentID)
		return fail(InternalFailure, "更新移动资料", updateErr)
	}
	return nil
}

// commitMoveTx 在独立单写事务内更新资产路径、作者 TXT 作品行并同事务删除文件意图；
// 失败返回前立即 Rollback 释放 SQLite IMMEDIATE 写锁，避免调用方清理意图时自死锁。
func (s *Service) commitMoveTx(ctx context.Context, row db.GetAssetWithLibraryRow, newRel, name, intentID string) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开始移动资料事务: %w", err)
	}
	defer s.rollback(tx, "移动文件及作者TXT")
	qtx := s.q.WithTx(tx)
	if _, err := qtx.MoveAssetPath(ctx, db.MoveAssetPathParams{
		RelPath: newRel, FileName: name, UpdatedAt: store.FormatTimestamp(s.now()), AssetID: row.AssetID,
	}); err != nil {
		return err
	}
	// 改名=替换 TXT 作品行，不是追加：旧文件名行必须与路径更新同事务
	// 消失，否则下次统一重建会把旧行当成无文件可匹配的污染（ADR-0024
	// 片段本体唯一真相）。oldFileName 必须在 MoveAssetPath 之前取。
	if err := (&authorattach.Service{Logger: s.logger}).RenameAssetWorks(
		ctx, qtx, s.now(), row.AssetID, path.Base(row.RelPath), name); err != nil {
		return err
	}
	if err := store.DeleteFileIntent(ctx, tx, intentID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) checkMoveTarget(ctx context.Context, root *os.Root, libraryID, assetID, sourceRel, targetRel string) error {
	targetOS := filepath.FromSlash(targetRel)
	if _, err := root.Lstat(targetOS); err == nil {
		sameFile, caseErr := filing.IsCaseOnlySameFileInRoot(root, filepath.FromSlash(sourceRel), targetOS)
		if caseErr != nil {
			return fail(InternalFailure, "检查大小写改名目标", caseErr)
		}
		if !sameFile {
			return fail(MoveFileConflict, "目标位置已有同名文件", nil)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(InternalFailure, "检查移动目标", err)
	}
	if existing, err := s.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: libraryID, RelPath: targetRel}); err == nil {
		if existing.AssetID != assetID {
			return fail(MoveRecordConflict, "目标位置已被占用", nil)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return fail(InternalFailure, "检查目标资产占用", err)
	}
	return nil
}
