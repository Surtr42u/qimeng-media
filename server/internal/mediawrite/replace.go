package mediawrite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
	"qimeng-media/server/internal/thumbnail"
)

// ReplaceAssetRequest 是原件无损替换的单步调用请求（Phase 4 P4-3c）。
type ReplaceAssetRequest struct {
	AssetID                string
	ExpectedContentVersion int64
	Filename               string // 可选；空表示沿用原资产文件名
	ContentLength          int64  // 可选；未知流长度传 -1
	Body                   io.Reader
}

// ReplaceAssetResult 是原件无损替换成功后的结构化回执。
type ReplaceAssetResult struct {
	AssetID         string
	Path            string
	FileName        string
	MediaType       string
	SizeBytes       int64
	ContentSHA256   string
	ContentVersion  int64
	PreviousTrashID string
	Warnings        []string
}

// StagedReplace 持有已流式落盘到库内同目录隐藏暂存文件的新原件及其摘要/魔数头。
// 支持 HTTP multipart 流式任意字段顺序：先收流落暂存，再按表单完整参数校验并提交。
type StagedReplace struct {
	assetID       string
	libraryID     string
	rootPath      string
	origRelPath   string
	origMediaType string
	dir           string
	stagingRel    string // POSIX 相对路径
	head          []byte
	sizeBytes     int64
	mtime         string
	contentSHA256 string
	committed     bool
}

type replaceIntentPayload struct {
	PreviousTrashID string `json:"previousTrashId"`
	NewSHA256       string `json:"newSha256"`
	ExpectedVersion int64  `json:"expectedVersion"`
}

// Cleanup 删除尚未转正的隐藏暂存文件（幂等；已转正则 no-op）。
func (r *StagedReplace) Cleanup() {
	if r == nil || r.committed || r.rootPath == "" || r.stagingRel == "" {
		return
	}
	root, err := os.OpenRoot(r.rootPath)
	if err != nil {
		return
	}
	defer filing.CloseRoot(root)
	_ = root.Remove(filepath.FromSlash(r.stagingRel))
}

func (r *StagedReplace) stagingAbs() string {
	return filepath.Join(r.rootPath, filepath.FromSlash(r.stagingRel))
}

// ReplaceAssetContent 一步完成收流暂存、乐观锁校验、旧原件入回收站与新原件原子转正。
func (s *Service) ReplaceAssetContent(ctx context.Context, req ReplaceAssetRequest) (ReplaceAssetResult, error) {
	if req.ExpectedContentVersion < 1 {
		return ReplaceAssetResult{}, fail(InvalidReplaceInput, "expectedContentVersion 须为正整数", nil)
	}
	staged, err := s.StageReplaceFile(ctx, req.AssetID, req.ContentLength, req.Body)
	if err != nil {
		return ReplaceAssetResult{}, err
	}
	defer staged.Cleanup()
	return s.CommitStagedReplace(ctx, staged, req.ExpectedContentVersion, req.Filename)
}

// StageReplaceFile 在库锁外前置核验资产存在与磁盘余量，并流式写入同目录隐藏暂存文件同时计算 SHA-256。
func (s *Service) StageReplaceFile(ctx context.Context, assetID string, contentLength int64, body io.Reader) (*StagedReplace, error) {
	if body == nil {
		return nil, fail(InvalidReplaceInput, "缺少替换文件流", nil)
	}
	row, err := s.q.GetAssetWithLibrary(ctx, assetID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fail(AssetMissing, "资产不存在", nil)
	}
	if err != nil {
		return nil, fail(InternalFailure, "查询待替换资产", err)
	}
	lib, err := s.q.GetLibrary(ctx, row.LibraryID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fail(LibraryGone, "目标媒体库不存在", err)
	}
	if err != nil {
		return nil, fail(InternalFailure, "查询目标媒体库", err)
	}
	origAbs := filepath.Join(row.RootPath, filepath.FromSlash(row.RelPath))
	if !filing.PathWithinRoot(row.RootPath, origAbs) {
		return nil, fail(InvalidAssetPath, "原资产路径不合法", nil)
	}
	if err := s.checkUploadStorage(ctx, row.RootPath, contentLength); err != nil {
		return nil, err
	}
	dir := dirOfRelPath(row.RelPath)
	root, err := os.OpenRoot(row.RootPath)
	if err != nil {
		return nil, fail(InternalFailure, "打开媒体库根", err)
	}
	defer filing.CloseRoot(root)
	if dir != "" {
		if err := root.MkdirAll(filepath.FromSlash(dir), dirPerm); err != nil {
			return nil, fail(InternalFailure, "准备替换暂存目录", err)
		}
	}
	staged, err := s.receiveReplaceToRoot(ctx, root, row, lib, dir, body)
	if err != nil {
		return nil, err
	}
	return staged, nil
}

func (s *Service) receiveReplaceToRoot(ctx context.Context, root *os.Root, row db.GetAssetWithLibraryRow, lib db.Library, dir string, body io.Reader) (*StagedReplace, error) {
	stagingRel := path.Join(dir, UploadTmpPrefix+uuid.NewString()+uploadTmpSuffix)
	stagingOS := filepath.FromSlash(stagingRel)
	file, err := root.OpenFile(stagingOS, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, fail(InternalFailure, "创建替换暂存文件", err)
	}
	head := make([]byte, filing.RecommendedHeadBytes)
	n, readErr := io.ReadFull(body, head)
	if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
		_ = file.Close()
		s.cleanStaging(root, stagingOS)()
		return nil, fail(ReadStreamFailure, "读取替换文件流", readErr)
	}
	head = head[:n]
	if cat, ok := filing.SniffMediaCategory(head); ok {
		if err := s.checkLibraryAllowedMediaType(ctx, lib, cat); err != nil {
			_ = file.Close()
			s.cleanStaging(root, stagingOS)()
			return nil, err
		}
	}
	hasher := sha256.New()
	var writeErr error
	if n > 0 {
		_, writeErr = file.Write(head)
		if writeErr == nil {
			_, _ = hasher.Write(head)
		}
	}
	if writeErr == nil && n == filing.RecommendedHeadBytes {
		guard := &uploadSpaceWriter{
			destination: file,
			check:       func() error { return s.checkUploadStorage(ctx, root.Name(), 0) },
		}
		_, writeErr = io.Copy(io.MultiWriter(guard, hasher), body)
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if closeErr := file.Close(); closeErr != nil {
		writeErr = errors.Join(writeErr, closeErr)
	}
	if writeErr != nil {
		s.cleanStaging(root, stagingOS)()
		var failure *Failure
		if errors.As(writeErr, &failure) && failure.Kind == StorageUnavailable {
			return nil, writeErr
		}
		return nil, fail(ReadStreamFailure, "写入替换暂存文件", writeErr)
	}
	fi, err := root.Stat(stagingOS)
	if err != nil {
		s.cleanStaging(root, stagingOS)()
		return nil, fail(InternalFailure, "读取替换暂存信息", err)
	}
	return &StagedReplace{
		assetID:       row.AssetID,
		libraryID:     row.LibraryID,
		rootPath:      row.RootPath,
		origRelPath:   row.RelPath,
		origMediaType: row.MediaType,
		dir:           dir,
		stagingRel:    stagingRel,
		head:          head,
		sizeBytes:     fi.Size(),
		mtime:         store.FormatTimestamp(fi.ModTime()),
		contentSHA256: hex.EncodeToString(hasher.Sum(nil)),
	}, nil
}

// CommitStagedReplace 对已暂存的新原件完成扩展名/MIME 终检、乐观锁校验、旧原件移入回收站、
// 新原件原子转正、数据库事务提交及缩略图/字幕/作者 TXT 联动。
func (s *Service) CommitStagedReplace(ctx context.Context, staged *StagedReplace, expectedContentVersion int64, requestedFilename string) (ReplaceAssetResult, error) {
	if staged == nil {
		return ReplaceAssetResult{}, fail(InvalidReplaceInput, "缺少已暂存替换文件", nil)
	}
	if expectedContentVersion < 1 {
		return ReplaceAssetResult{}, fail(InvalidReplaceInput, "expectedContentVersion 须为正整数", nil)
	}
	targetName, newMediaType, err := resolveReplaceTargetName(staged.origRelPath, requestedFilename)
	if err != nil {
		return ReplaceAssetResult{}, err
	}
	if err := filing.ValidateUpload(targetName, staged.sizeBytes, math.MaxInt64, staged.head); err != nil {
		return ReplaceAssetResult{}, err
	}
	lib, err := s.q.GetLibrary(ctx, staged.libraryID)
	if errors.Is(err, sql.ErrNoRows) {
		return ReplaceAssetResult{}, fail(LibraryGone, "目标媒体库不存在", err)
	}
	if err != nil {
		return ReplaceAssetResult{}, fail(InternalFailure, "查询目标媒体库", err)
	}
	detectedCat := newMediaType
	if cat, ok := filing.SniffMediaCategory(staged.head); ok {
		detectedCat = cat
	}
	if err := s.checkLibraryAllowedMediaType(ctx, lib, detectedCat); err != nil {
		return ReplaceAssetResult{}, err
	}
	if fileMediaType, ok := filing.SniffMagic(staged.head); ok {
		libRoot, rerr := os.OpenRoot(staged.rootPath)
		if rerr != nil {
			return ReplaceAssetResult{}, fail(InternalFailure, "打开媒体库根校验替换文件", rerr)
		}
		cerr := filing.ValidateFileCompletenessInRoot(libRoot, filepath.FromSlash(staged.stagingRel), fileMediaType)
		filing.CloseRoot(libRoot)
		if cerr != nil {
			if errors.Is(cerr, filing.ErrIncompleteMedia) {
				return ReplaceAssetResult{}, cerr
			}
			return ReplaceAssetResult{}, fail(InternalFailure, "校验替换文件容器完整性", cerr)
		}
	}
	if detectedCat == filing.MediaCategoryVideo && s.videoProbe != nil {
		if err := s.probeVideoComplete(ctx, staged.stagingAbs()); err != nil {
			return ReplaceAssetResult{}, err
		}
	}
	targetRel := path.Join(staged.dir, targetName)
	if !filing.PathWithinRoot(staged.rootPath, filepath.Join(staged.rootPath, filepath.FromSlash(targetRel))) {
		return ReplaceAssetResult{}, ErrTargetEscape
	}
	probeRes := s.probeReplaceVideo(ctx, newMediaType, staged.stagingAbs(), targetRel)

	// 锁顺序严格与 MoveToTrash 一致：先 trashOperationGate，再 library gate，严防死锁。
	unlockTrash := filing.LockLibrary(trashOperationGate)
	unlockLib := filing.LockLibrary(staged.libraryID)
	prevTrashID, newVersion, err := s.commitReplaceLocked(ctx, staged, expectedContentVersion, targetRel, targetName, newMediaType, probeRes)
	unlockLib()
	unlockTrash()
	if err != nil {
		return ReplaceAssetResult{}, err
	}
	staged.committed = true

	warnings := s.finalizeReplacePostCommit(ctx, staged, targetRel, targetName, newMediaType)
	if warnings == nil {
		warnings = []string{}
	}
	return ReplaceAssetResult{
		AssetID:         staged.assetID,
		Path:            targetRel,
		FileName:        targetName,
		MediaType:       newMediaType,
		SizeBytes:       staged.sizeBytes,
		ContentSHA256:   staged.contentSHA256,
		ContentVersion:  newVersion,
		PreviousTrashID: prevTrashID,
		Warnings:        warnings,
	}, nil
}

func (s *Service) commitReplaceLocked(
	ctx context.Context,
	staged *StagedReplace,
	expectedVersion int64,
	targetRel, targetName, newMediaType string,
	probeRes *thumbnail.ProbeResult,
) (string, int64, error) {
	current, err := s.q.GetAssetWithLibrary(ctx, staged.assetID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, fail(AssetMissing, "资产不存在", nil)
	}
	if err != nil {
		return "", 0, fail(InternalFailure, "复核待替换资产", err)
	}
	if current.LibraryID != staged.libraryID || current.RelPath != staged.origRelPath || current.RootPath != staged.rootPath {
		return "", 0, fail(MoveRecordConflict, "资产位置在替换期间发生变化", nil)
	}
	_, _, currentVer, err := store.GetAssetContentMeta(ctx, s.conn, current.AssetID)
	if err != nil {
		return "", 0, fail(InternalFailure, "读取资产版本号", err)
	}
	if currentVer != expectedVersion {
		return "", 0, fail(ContentVersionConflict, "资产内容版本已变更", nil)
	}

	oldRelOS := filepath.FromSlash(current.RelPath)
	targetRelOS := filepath.FromSlash(targetRel)
	stagingRelOS := filepath.FromSlash(staged.stagingRel)
	now := s.now()
	trashFile, metaFile, err := filing.TrashPathInDir(s.trashRootDir(), current.RelPath, now, current.AssetID)
	if err != nil {
		return "", 0, fail(InvalidTrashPath, "原资产路径不合法", err)
	}
	previousTrashID := fmt.Sprintf("%019d", now.UnixNano()) + trashIDSep + current.AssetID

	libRoot, trashRoot, trashRel, err := s.openTrashMoveRoots(current.RootPath, oldRelOS, trashFile)
	if err != nil {
		return "", 0, err
	}
	defer filing.CloseRoot(libRoot)
	defer filing.CloseRoot(trashRoot)

	if targetRel != current.RelPath {
		if err := s.checkMoveTarget(ctx, libRoot, current.LibraryID, current.AssetID, current.RelPath, targetRel); err != nil {
			return "", 0, err
		}
	}
	payloadBytes, _ := json.Marshal(replaceIntentPayload{
		PreviousTrashID: previousTrashID,
		NewSHA256:       staged.contentSHA256,
		ExpectedVersion: expectedVersion,
	})
	intent := s.newIntent(store.FileIntentReplace, current.LibraryID, current.AssetID, current.RelPath, targetRel, staged.stagingRel, string(payloadBytes))
	if err := store.CreateFileIntent(ctx, s.conn, intent); err != nil {
		return "", 0, fail(InternalFailure, "记录原件替换意图", err)
	}

	if err := s.swapReplaceFilesLocked(ctx, current, libRoot, trashRoot, oldRelOS, trashRel, metaFile, stagingRelOS, targetRelOS, intent.IntentID, now); err != nil {
		return "", 0, err
	}

	// 独立单写事务：乐观锁更新资产 + 同步作者 TXT 作品行 + 同事务删 file_intents。
	if err := s.commitReplaceTx(ctx, current, expectedVersion, targetRel, targetName, newMediaType, staged, probeRes, intent.IntentID, now); err != nil {
		// 事务返回前已 Rollback 释放 SQLite 写锁；先尝试退回新文件并还原旧原件。
		if rbNewErr := s.renameFile(libRoot, targetRelOS, stagingRelOS); rbNewErr != nil {
			s.logger.Error("替换数据库提交失败且回滚新文件失败（保留旧原件于回收站与意图）",
				"err", err, "rollbackNewErr", rbNewErr, "assetId", current.AssetID)
			return "", 0, err
		}
		s.rollbackReplacedTrashFile(ctx, libRoot, trashRoot, trashRel, oldRelOS, metaFile, intent.IntentID, current.AssetID, err)
		return "", 0, err
	}
	return previousTrashID, expectedVersion + 1, nil
}

// swapReplaceFilesLocked 在双锁与双 os.Root 下先将旧原件移入回收站并落盘 TrashMeta，
// 再将暂存新原件原子转正到目标路径；任一步失败均尝试恢复旧原件并清理意图。
func (s *Service) swapReplaceFilesLocked(
	ctx context.Context,
	current db.GetAssetWithLibraryRow,
	libRoot, trashRoot *os.Root,
	oldRelOS, trashRel, metaFile, stagingRelOS, targetRelOS, intentID string,
	now time.Time,
) error {
	if err := s.moveBetweenRoots(libRoot, oldRelOS, trashRoot, trashRel); err != nil {
		if !errors.Is(err, filing.ErrMoveTargetExists) && !errors.Is(err, filing.ErrMoveDidNotCreateTarget) {
			s.cleanupMoveResidueBetweenRoots(libRoot, oldRelOS, trashRoot, trashRel)
		}
		s.deleteIntentBestEffort(ctx, intentID)
		return fail(InternalFailure, "旧原件移入回收站", err)
	}
	meta := filing.TrashMeta{
		AssetID:      current.AssetID,
		LibraryID:    current.LibraryID,
		OriginalPath: current.RelPath,
		MediaType:    current.MediaType,
		DeletedAt:    now,
	}
	if err := writeTrashMeta(metaFile, meta); err != nil {
		if rbErr := s.moveBetweenRoots(trashRoot, trashRel, libRoot, oldRelOS); rbErr != nil {
			s.logger.Error("替换写入回收站 meta 失败且回滚旧原件失败", "err", err, "rollbackErr", rbErr, "assetId", current.AssetID)
		} else {
			s.deleteIntentBestEffort(ctx, intentID)
		}
		return fail(InternalFailure, "写入旧原件回收站元数据", err)
	}
	if err := s.renameFile(libRoot, stagingRelOS, targetRelOS); err != nil {
		s.rollbackReplacedTrashFile(ctx, libRoot, trashRoot, trashRel, oldRelOS, metaFile, intentID, current.AssetID, err)
		if errors.Is(err, filing.ErrMoveTargetExists) {
			return fail(MoveFileConflict, "目标位置已有同名文件", err)
		}
		return fail(InternalFailure, "转正新原件文件", err)
	}
	return nil
}

func (s *Service) rollbackReplacedTrashFile(
	ctx context.Context,
	libRoot, trashRoot *os.Root,
	trashRel, oldRelOS, metaFile, intentID, assetID string,
	cause error,
) {
	if rbErr := s.moveBetweenRoots(trashRoot, trashRel, libRoot, oldRelOS); rbErr != nil {
		s.logger.Error("替换失败后从回收站还原旧原件失败（旧原件保留于回收站与意图）",
			"cause", cause, "rollbackErr", rbErr, "assetId", assetID)
		return
	}
	_ = os.Remove(metaFile)
	s.deleteIntentBestEffort(ctx, intentID)
}

func (s *Service) commitReplaceTx(
	ctx context.Context,
	current db.GetAssetWithLibraryRow,
	expectedVersion int64,
	targetRel, targetName, newMediaType string,
	staged *StagedReplace,
	probeRes *thumbnail.ProbeResult,
	intentID string,
	now time.Time,
) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fail(InternalFailure, "开启原件替换事务", err)
	}
	defer s.rollback(tx, "原件无损替换")

	params := store.ReplaceAssetContentParams{
		AssetID:                current.AssetID,
		ExpectedContentVersion: expectedVersion,
		RelPath:                targetRel,
		FileName:               targetName,
		MediaType:              newMediaType,
		SizeBytes:              staged.sizeBytes,
		Mtime:                  staged.mtime,
		ContentSHA256:          staged.contentSHA256,
		UpdatedAt:              store.FormatTimestamp(now),
	}
	if probeRes != nil {
		params.DurationMs = sql.NullInt64{Int64: probeRes.Duration.Milliseconds(), Valid: true}
		params.Width = sql.NullInt64{Int64: int64(probeRes.Width), Valid: true}
		params.Height = sql.NullInt64{Int64: int64(probeRes.Height), Valid: true}
		if probeRes.VideoCodec != "" {
			params.VideoCodec = sql.NullString{String: probeRes.VideoCodec, Valid: true}
		}
		if probeRes.AudioCodec != "" {
			params.AudioCodec = sql.NullString{String: probeRes.AudioCodec, Valid: true}
		}
	}
	affected, err := store.ReplaceAssetContentIfVersion(ctx, tx, params)
	if err != nil {
		return fail(InternalFailure, "更新替换资产记录", err)
	}
	if affected == 0 {
		return fail(ContentVersionConflict, "资产内容版本已变更", nil)
	}
	oldName := path.Base(current.RelPath)
	if oldName != targetName {
		qtx := s.q.WithTx(tx)
		if err := (&authorattach.Service{Logger: s.logger}).RenameAssetWorks(ctx, qtx, now, current.AssetID, oldName, targetName); err != nil {
			return fail(InternalFailure, "同步作者TXT作品行", err)
		}
	}
	if err := store.DeleteFileIntent(ctx, tx, intentID); err != nil {
		return fail(InternalFailure, "清理原件替换意图", err)
	}
	if err := tx.Commit(); err != nil {
		return fail(InternalFailure, "提交原件替换事务", err)
	}
	return nil
}

func (s *Service) finalizeReplacePostCommit(ctx context.Context, staged *StagedReplace, targetRel, targetName, newMediaType string) []string {
	var warnings []string
	oldAbs := filepath.Join(staged.rootPath, filepath.FromSlash(staged.origRelPath))
	newAbs := filepath.Join(staged.rootPath, filepath.FromSlash(targetRel))
	if targetRel != staged.origRelPath {
		_, subWarnings := subtitle.MigrateSidecars(staged.rootPath, oldAbs, newAbs)
		warnings = append(warnings, subWarnings...)
	}
	if staged.origMediaType == scanner.MediaTypeVideo && newMediaType != scanner.MediaTypeVideo {
		if tracks, err := subtitle.Tracks(staged.rootPath, newAbs); err == nil && len(tracks) > 0 {
			warnings = append(warnings, fmt.Sprintf("原件已由视频替换为非视频类型，仍存在 %d 条外挂字幕，请按需人工处理", len(tracks)))
		}
	}
	if s.thumbs != nil {
		s.thumbs.DeleteAssetThumbs(staged.assetID)
	}
	if path.Base(staged.origRelPath) != targetName {
		if err := s.enrichAsset(ctx, staged.libraryID, staged.assetID); err != nil {
			s.logger.Warn("替换后重算富化失败（可重扫自愈）", "assetId", staged.assetID, "err", err)
		}
		(&authorattach.MirrorWriter{Logger: s.logger}).Refresh(ctx, s.q)
	}
	s.PublishLibraryChanged(events.LibraryChangeScope{LibraryID: staged.libraryID, AssetID: staged.assetID})
	s.RefreshLibraryFileMetrics()
	s.RefreshTrashMetrics()
	return warnings
}

func (s *Service) probeReplaceVideo(ctx context.Context, mediaType, stagingAbs, targetRel string) *thumbnail.ProbeResult {
	if mediaType != scanner.MediaTypeVideo || s.thumbs == nil {
		return nil
	}
	probeRes, err := s.thumbs.ProbeVideo(ctx, stagingAbs)
	if err != nil {
		s.logger.Warn("替换视频元数据探测失败，留空待重探", "path", targetRel, "err", err)
		return nil
	}
	return probeRes
}

func resolveReplaceTargetName(origRelPath, requestedFilename string) (string, string, error) {
	raw := strings.TrimSpace(requestedFilename)
	if raw == "" {
		return uploadFilename(path.Base(origRelPath))
	}
	if !utf8.ValidString(raw) || strings.ContainsRune(raw, utf8.RuneError) {
		return "", "", fail(InvalidFilename, "替换文件名包含编码替换符", nil)
	}
	if strings.ContainsAny(raw, `/\`) {
		return "", "", fail(InvalidFilename, "替换文件名不得包含目录分隔符", nil)
	}
	return uploadFilename(raw)
}

func dirOfRelPath(rel string) string {
	dir := path.Dir(rel)
	if dir == "." || dir == "/" {
		return ""
	}
	return dir
}
