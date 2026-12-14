package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"time"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
)

type DirectUpload struct {
	UploadID                       string
	SourceMtime                    *int64
	LibraryID, Directory, Filename string
	ContentLength                  int64
	Body                           io.Reader
	DuplicatePolicy                DuplicatePolicy
}

// Direct 兼容既有调用方：沿用缺省 duplicatePolicy=allow 并仅返回资产行。
func (s *Service) Direct(ctx context.Context, input DirectUpload) (db.Asset, error) {
	res, err := s.DirectWithResult(ctx, input)
	return res.Asset, err
}

// DirectWithResult 校验、收流、同指纹防重检查、冲突解析、发布、入库和通知；长时间收流在库锁外。
// 文件发布成功后入库失败不擅自删原件，保留既有重扫/重试恢复边界。
func (s *Service) DirectWithResult(ctx context.Context, input DirectUpload) (UploadResult, error) {
	if err := validateUploadMetadata(input.UploadID, input.SourceMtime); err != nil {
		return UploadResult{}, err
	}
	dupPolicy, err := ParseDuplicatePolicy(string(input.DuplicatePolicy))
	if err != nil {
		return UploadResult{}, err
	}
	input.DuplicatePolicy = dupPolicy
	var receipt *db.SaveUploadReceiptParams
	if input.UploadID != "" {
		unlock := s.lockUpload(input.UploadID)
		defer unlock()
		hash := uploadRequestHash("direct", input.LibraryID, input.Filename, input.Directory, input.ContentLength, input.SourceMtime)
		if asset, found, err := s.replayUpload(ctx, input.UploadID, hash); found || err != nil {
			return UploadResult{Asset: asset}, err
		}
		if _, found, err := s.uploads.Reuse(input.UploadID, hash); found || err != nil {
			return UploadResult{}, ErrUploadConflict
		}
		receipt = &db.SaveUploadReceiptParams{UploadID: input.UploadID, RequestHash: hash}
	}
	return s.direct(ctx, input, receipt)
}

func (s *Service) direct(ctx context.Context, input DirectUpload, receipt *db.SaveUploadReceiptParams) (UploadResult, error) {
	name, mediaType, err := uploadFilename(input.Filename)
	if err != nil {
		return UploadResult{}, err
	}
	dir, err := normalizeUploadDir(input.Directory)
	if err != nil {
		return UploadResult{}, err
	}
	lib, err := s.q.GetLibrary(ctx, input.LibraryID)
	if errors.Is(err, sql.ErrNoRows) || input.LibraryID == "" {
		return UploadResult{}, fail(InvalidLibrary, "查询库", err)
	}
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "查询库", err)
	}
	policy := s.UploadPolicy(ctx)
	if policy.Disabled {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return UploadResult{}, fail(UploadDisabled, "上传已关闭", nil)
	}
	if input.ContentLength > policy.MaxBytes {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return UploadResult{}, filing.ErrUploadTooLarge
	}
	if err := s.checkUploadStorage(ctx, lib.RootPath, input.ContentLength); err != nil {
		return UploadResult{}, err
	}
	base := filepath.Join(lib.RootPath, filepath.FromSlash(dir))
	if !filing.PathWithinRoot(lib.RootPath, base) {
		return UploadResult{}, ErrTargetEscape
	}
	root, err := os.OpenRoot(lib.RootPath)
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "打开媒体库根", err)
	}
	defer filing.CloseRoot(root)
	if err := root.MkdirAll(filepath.FromSlash(path.Join(".", dir)), dirPerm); err != nil {
		return UploadResult{}, fail(InternalFailure, "创建目标目录", err)
	}
	detectedCat := mediaType
	tmp, contentSHA256, err := s.receiveUploadToRoot(ctx, root, dir, input.Filename, input.Body, input.ContentLength, policy.MaxBytes, func(head []byte) error {
		if cat, ok := filing.SniffMediaCategory(head); ok {
			detectedCat = cat
		}
		return s.checkLibraryAllowedMediaType(ctx, lib, detectedCat)
	})
	if err != nil {
		return UploadResult{}, err
	}
	tmpRel := filepath.FromSlash(path.Join(dir, filepath.Base(tmp)))
	defer s.cleanStaging(root, tmpRel)()
	tmpInfo, err := root.Stat(tmpRel)
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "读取上传暂存大小", err)
	}
	if fileMediaType, ok := filing.MediaTypeForFilename(name); ok {
		if err := filing.ValidateFileCompletenessInRoot(root, tmpRel, fileMediaType); err != nil {
			sysmon.Default.IncUpload(sysmon.UploadFail)
			if errors.Is(err, filing.ErrIncompleteMedia) {
				return UploadResult{}, err
			}
			return UploadResult{}, fail(InternalFailure, "校验上传文件容器完整性", err)
		}
	}
	if detectedCat == filing.MediaCategoryVideo && s.videoProbe != nil {
		if err := s.probeVideoComplete(ctx, tmp); err != nil {
			sysmon.Default.IncUpload(sysmon.UploadFail)
			return UploadResult{}, err
		}
	}
	duplicates, skipRes, skipped, err := s.checkUploadDuplicates(ctx, tmpInfo.Size(), contentSHA256, input.DuplicatePolicy)
	if err != nil || skipped {
		return skipRes, err
	}
	if input.SourceMtime != nil {
		when := time.UnixMilli(*input.SourceMtime)
		if err := root.Chtimes(tmpRel, when, when); err != nil {
			return UploadResult{}, fail(InternalFailure, "保留源修改时间", err)
		}
	}
	var finalName, targetRel, intentID string
	err = filing.WithLibraryGate(lib.ID, func() error {
		finalName = filing.ResolveConflict(name, func(n string) bool { _, err := os.Stat(filepath.Join(base, n)); return err == nil })
		targetRel = path.Join(dir, finalName)
		if !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(targetRel))) {
			return ErrTargetEscape
		}
		intent := s.newIntent(store.FileIntentUploadPublish, lib.ID, "", "", targetRel, filepath.ToSlash(tmpRel), "")
		if err := store.CreateFileIntent(ctx, s.conn, intent); err != nil {
			return err
		}
		intentID = intent.IntentID
		if err := root.Rename(tmpRel, filepath.FromSlash(targetRel)); err != nil {
			s.deleteIntentBestEffort(ctx, intentID)
			return err
		}
		return nil
	})
	if err != nil {
		sysmon.Default.IncUpload(sysmon.UploadFail)
		return UploadResult{}, fail(InternalFailure, "落盘上传文件", err)
	}
	asset, err := s.ingestPlaced(ctx, lib.ID, filepath.Join(lib.RootPath, filepath.FromSlash(targetRel)), targetRel, finalName, mediaType, receipt, true, contentSHA256, intentID, "")
	if err != nil {
		return UploadResult{}, fail(InternalFailure, "入库上传资产", err)
	}
	return UploadResult{Asset: asset, DuplicateMatches: duplicates}, nil
}

// checkUploadDuplicates 在文件正式落盘前按 (size_bytes, content_sha256) 检查重复：
// reject 返回 DuplicateAssetError；skip 返回首个匹配资产与 skipped=true；allow 透传匹配摘要继续落盘。
func (s *Service) checkUploadDuplicates(ctx context.Context, sizeBytes int64, contentSHA256 string, policy DuplicatePolicy) ([]DuplicateAsset, UploadResult, bool, error) {
	duplicates, err := s.findDuplicates(ctx, sizeBytes, contentSHA256)
	if err != nil || len(duplicates) == 0 {
		return nil, UploadResult{}, false, err
	}
	switch policy {
	case DuplicatePolicyReject:
		return nil, UploadResult{}, false, &DuplicateAssetError{Duplicates: duplicates}
	case DuplicatePolicySkip:
		first, gerr := s.q.GetAsset(ctx, duplicates[0].AssetID)
		if gerr != nil {
			return nil, UploadResult{}, false, fail(InternalFailure, "查询已存在重复资产", gerr)
		}
		return duplicates, UploadResult{
			Asset:            first,
			DuplicateSkipped: true,
			DuplicateMatches: duplicates,
		}, true, nil
	default:
		return duplicates, UploadResult{}, false, nil
	}
}

func normalizeUploadDir(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	dir, err := filing.NormalizeRelPath(raw)
	if err != nil {
		return "", fail(InvalidDirectory, "目标目录不合法", err)
	}
	return dir, nil
}
