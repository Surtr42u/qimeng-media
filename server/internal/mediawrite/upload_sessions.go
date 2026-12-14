package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"github.com/google/uuid"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
	"qimeng-media/server/internal/uploadsess"
)

type SessionUpload struct {
	UploadID                       string
	SourceMtime                    *int64
	LibraryID, Filename, Directory string
	Size                           int64
	DuplicatePolicy                DuplicatePolicy
}

// CreateUploadSession 的前置校验在创建暂存文件之前完成，避免坏请求占用会话。
func (s *Service) CreateUploadSession(ctx context.Context, input SessionUpload) (uploadsess.Snapshot, error) {
	empty := uploadsess.Snapshot{}
	if err := validateUploadMetadata(input.UploadID, input.SourceMtime); err != nil {
		return empty, err
	}
	dupPolicy, err := ParseDuplicatePolicy(string(input.DuplicatePolicy))
	if err != nil {
		return empty, err
	}
	if input.UploadID == "" {
		input.UploadID = uuid.NewString()
	}
	unlock := s.lockUpload(input.UploadID)
	defer unlock()
	hash := uploadRequestHash("chunked", input.LibraryID, input.Filename, input.Directory, input.Size, input.SourceMtime)
	if r, err := s.uploadReceipt(ctx, input.UploadID); err == nil {
		if r.RequestHash != hash {
			return empty, ErrUploadConflict
		}
		return uploadsess.Snapshot{ID: input.UploadID, Offset: r.SizeBytes, Size: r.SizeBytes}, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	name, mediaType, err := uploadFilename(input.Filename)
	if err != nil {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return empty, err
	}
	dir, err := normalizeUploadDir(input.Directory)
	if err != nil {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return empty, err
	}
	if input.LibraryID == "" || input.Size < 1 {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return empty, fail(InvalidSessionInput, "libraryId 与 size 必填", nil)
	}
	lib, err := s.q.GetLibrary(ctx, input.LibraryID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && lib.Enabled != 1) {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return empty, fail(ActiveLibraryRequired, "查询库", err)
	}
	if err != nil {
		return empty, fail(InternalFailure, "查询库", err)
	}
	if err := s.precheckSessionAllowedExtension(ctx, lib, name, mediaType); err != nil {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return empty, err
	}
	policy := s.UploadPolicy(ctx)
	if policy.Disabled {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return empty, fail(UploadDisabled, "上传已关闭", nil)
	}
	if input.Size > policy.MaxBytes {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return empty, filing.ErrUploadTooLarge
	}
	// 复用不新增空间预留；不能因已传入的字节占盘而阻挡创建响应丢失后的重试。
	if snapshot, found, err := s.uploads.Reuse(input.UploadID, hash); found || err != nil {
		return snapshot, err
	}
	if err := os.MkdirAll(s.cfg.DataDir, 0o700); err != nil {
		return empty, fail(StorageUnavailable, "创建上传数据目录", err)
	}
	if err := s.checkUploadStorage(ctx, s.cfg.DataDir, input.Size); err != nil {
		return empty, err
	}
	if err := s.checkUploadStorage(ctx, lib.RootPath, input.Size); err != nil {
		return empty, err
	}
	snapshot, err := s.uploads.CreateWithMetadata(lib.ID, name, dir, input.Size, uploadsess.Metadata{
		ID:              input.UploadID,
		RequestHash:     hash,
		SourceMtime:     input.SourceMtime,
		DuplicatePolicy: string(dupPolicy),
	})
	if err != nil {
		return empty, fail(InternalFailure, "创建上传会话", err)
	}
	return snapshot, nil
}

// CompleteUploadSession 兼容既有调用方：沿用会话/缺省策略并仅返回资产行。
func (s *Service) CompleteUploadSession(ctx context.Context, id string) (db.Asset, error) {
	res, err := s.CompleteUploadSessionWithResult(ctx, id, "")
	return res.Asset, err
}

// CompleteUploadSessionWithResult 独占完成流程：校验后先按内容指纹执行防重，
// skip 时清理会话不落盘，reject 时返回 DuplicateAssetError，allow 照常落盘入库。
func (s *Service) CompleteUploadSessionWithResult(ctx context.Context, id string, overridePolicy DuplicatePolicy) (UploadResult, error) {
	requestUnlock := s.lockUpload(id)
	defer requestUnlock()
	if asset, found, err := s.replayUpload(ctx, id, ""); found || err != nil {
		return UploadResult{Asset: asset}, err
	}
	unlock, err := s.uploads.LockCompletion(id)
	if err != nil {
		return UploadResult{}, err
	}
	defer unlock()
	if err := s.uploads.Touch(id); err != nil {
		return UploadResult{}, fail(InternalFailure, "查询上传会话", err)
	}
	seal, err := s.uploads.Seal(id)
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "终结上传会话", err)
	}
	dupPolicy, err := effectiveDuplicatePolicy(overridePolicy, DuplicatePolicy(seal.DuplicatePolicy))
	if err != nil {
		return UploadResult{}, err
	}
	policy := s.UploadPolicy(ctx)
	if policy.Disabled {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return UploadResult{}, fail(UploadDisabled, "上传已关闭", nil)
	}
	head, err := ReadUploadHead(seal.Path)
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "读取分片文件头", err)
	}
	if err := filing.ValidateUpload(seal.FileName, seal.Size, policy.MaxBytes, head); err != nil {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return UploadResult{}, err
	}
	lib, err := s.q.GetLibrary(ctx, seal.LibraryID)
	if errors.Is(err, sql.ErrNoRows) {
		return UploadResult{}, fail(LibraryGone, "查询库", err)
	}
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "查询库", err)
	}
	mediaType, ok := scanner.ClassifyMedia(seal.FileName)
	if !ok {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return UploadResult{}, filing.ErrUploadExtension
	}
	detectedCat := mediaType
	if cat, sniffed := filing.SniffMediaCategory(head); sniffed {
		detectedCat = cat
	}
	if err := s.checkLibraryAllowedMediaType(ctx, lib, detectedCat); err != nil {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return UploadResult{}, err
	}
	if fileMediaType, ok := filing.SniffMagic(head); ok {
		if err := filing.ValidateFileCompleteness(seal.Path, fileMediaType); err != nil {
			sysmon.Default.IncUpload(sysmon.UploadFail)
			if errors.Is(err, filing.ErrIncompleteMedia) {
				return UploadResult{}, err
			}
			return UploadResult{}, fail(InternalFailure, "校验分片成品容器完整性", err)
		}
	}
	if detectedCat == filing.MediaCategoryVideo && s.videoProbe != nil {
		if err := s.probeVideoComplete(ctx, seal.Path); err != nil {
			sysmon.Default.IncUpload(sysmon.UploadFail)
			return UploadResult{}, err
		}
	}
	var duplicates []DuplicateAsset
	if seal.PlacedRel == "" {
		contentSHA := seal.ContentSHA256
		if contentSHA == "" {
			if digest, derr := filing.FileSHA256(seal.Path); derr == nil {
				contentSHA = digest.SHA256
				seal.ContentSHA256 = contentSHA
			}
		}
		var (
			skipRes UploadResult
			skipped bool
		)
		duplicates, skipRes, skipped, err = s.checkUploadDuplicates(ctx, seal.Size, contentSHA, dupPolicy)
		if err != nil {
			return UploadResult{}, err
		}
		if skipped {
			if ferr := s.uploads.Finish(id); ferr != nil && !errors.Is(ferr, uploadsess.ErrSessionNotFound) {
				s.logger.Warn("跳过重复后清理上传会话失败", "id", id, "err", ferr)
			}
			return skipRes, nil
		}
	}
	if err := s.checkUploadStorage(ctx, s.cfg.DataDir, 0); err != nil {
		return UploadResult{}, err
	}
	if err := s.checkUploadStorage(ctx, lib.RootPath, 0); err != nil {
		return UploadResult{}, err
	}
	name, rel, absolute, intentID, err := s.placeSealedWithIntent(ctx, lib, seal, true)
	if err != nil {
		if errors.Is(err, ErrSealedSizeMismatch) {
			sysmon.Default.IncUpload(sysmon.UploadFail)
		}
		return UploadResult{}, fail(InternalFailure, "落盘分片成品文件", err)
	}
	receipt := &db.SaveUploadReceiptParams{UploadID: id, RequestHash: seal.RequestHash}
	clearKind := ""
	if intentID == "" {
		clearKind = store.FileIntentUploadPublish
	}
	asset, err := s.ingestPlaced(ctx, lib.ID, absolute, rel, name, mediaType, receipt, true, seal.ContentSHA256, intentID, clearKind)
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "入库上传资产", err)
	}
	if err := s.uploads.Finish(id); err != nil && !errors.Is(err, uploadsess.ErrSessionNotFound) {
		s.logger.Warn("清理已完成上传会话失败", "id", id, "err", err)
	}
	return UploadResult{Asset: asset, DuplicateMatches: duplicates}, nil
}

func uploadFilename(raw string) (string, string, error) {
	name, err := filing.SanitizeFilename(raw)
	if err != nil {
		return "", "", filing.ErrUploadFilename
	}
	mediaType, ok := scanner.ClassifyMedia(name)
	if !ok {
		return "", "", filing.ErrUploadExtension
	}
	return name, mediaType, nil
}
