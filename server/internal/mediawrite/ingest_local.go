package mediawrite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// 本机/局域网直接入库（2026-11-28 用户拍板；Phase 4 D-09/D-10 升级双 os.Root 与文件意图恢复）。
//
// 三条硬约束（不放宽）：
//  1. 源必须落在配置的读根内（`ingest_local.read_roots`），目标必须在库根内，
//     两端分别持有独立 os.Root 句柄并拒绝 `..` 与符号链接逃逸；
//  2. 绝不覆盖已存在的目标：同内容返回 already_present，不同内容 409；
//  3. 本通道不删除任何库内资产——删除仍只走回收站端点（move=true 只删除
//     **已校验并入索引**的源文件）。
const (
	// IngestLocalStatusIngested 本次真正落位并入库。
	IngestLocalStatusIngested = "ingested"
	// IngestLocalStatusPresent 目标已存在且 size+SHA256 一致（源未动）。
	IngestLocalStatusPresent = "already_present"
	// IngestLocalStatusDuplicateSkipped duplicatePolicy=skip 命中库内同指纹跳过落盘与入库（源未动）。
	IngestLocalStatusDuplicateSkipped = "duplicate_skipped"
)

var (
	// ErrIngestLocalDisabled 服务端未配置本机入库读根（默认关闭）。
	ErrIngestLocalDisabled = errors.New("mediawrite: 未配置本机直接入库读根")
	// ErrIngestSourceOutsideRoots 源路径不在任何授权读根内。
	ErrIngestSourceOutsideRoots = errors.New("mediawrite: 源路径不在授权读根内")
	// ErrIngestSourceMissing 源文件不存在。
	ErrIngestSourceMissing = errors.New("mediawrite: 源文件不存在")
	// ErrIngestSourceNotRegular 源不是普通文件（目录/符号链接/设备）。
	ErrIngestSourceNotRegular = errors.New("mediawrite: 源不是普通文件")
	// ErrIngestTargetExists 目标已存在且与源内容不同（不覆盖）。
	ErrIngestTargetExists = errors.New("mediawrite: 目标已存在且内容不同")
)

// IngestLocalRequest 本机直接入库请求。
type IngestLocalRequest struct {
	LibraryID       string
	SourcePath      string                 // 源绝对路径（必须落在授权读根内）
	FileName        string                 // 库内文件名（走既有命名/扩展名校验）
	Directory       string                 // 库内目标目录（相对路径，空 = 库根）
	Move            bool                   // true=移动（跨分区校验通过后才删源）；false=复制保留源
	DuplicatePolicy DuplicatePolicy        // allow（缺省）/ skip / reject
	InitialMetadata *IngestInitialMetadata // 可选初始出处/角色/标签/作者元数据（Phase 5 D-18）
}

// IngestLocalResult 本机直接入库结果。
type IngestLocalResult struct {
	Status           string
	AssetID          string
	LibraryID        string
	RelPath          string
	FileName         string
	MediaType        string
	SizeBytes        int64
	SHA256           string // 未撞大小同卷快路径为空；撞大小/复制/幂等比对路径恒有值
	SourceKept       bool
	DuplicateSkipped bool
	DuplicateMatches []DuplicateAsset
}

type ingestLocalIntentPayload struct {
	Move         bool   `json:"move"`
	ReadRoot     string `json:"readRoot"`
	SourceRel    string `json:"sourceRel"`
	ExpectedSize int64  `json:"expectedSize"`
}

// IngestLocal 本机/局域网直接入库：双 os.Root 校验源与目标 → D-09 大小预检与结构化防重
// → 写文件意图 → 移动或复制 → 复用上传建索引管线并同事务删意图。
func (s *Service) IngestLocal(ctx context.Context, req IngestLocalRequest) (IngestLocalResult, error) {
	dupPolicy, err := ParseDuplicatePolicy(string(req.DuplicatePolicy))
	if err != nil {
		return IngestLocalResult{}, err
	}
	lib, name, mediaType, dir, matchedRoot, srcRel, src, err := s.prepareIngestLocal(ctx, req)
	if err != nil {
		return IngestLocalResult{}, err
	}
	if filing.HasPartialDownloadSuffix(filepath.Base(src)) {
		return IngestLocalResult{}, &filing.IncompleteMediaError{
			Reason: "源文件名带未完成下载临时后缀",
		}
	}
	if err := s.validateIngestInitialMetadata(ctx, lib, req.InitialMetadata); err != nil {
		return IngestLocalResult{}, err
	}
	readRoot, err := os.OpenRoot(matchedRoot)
	if err != nil {
		return IngestLocalResult{}, fail(InternalFailure, "打开授权读根", err)
	}
	defer filing.CloseRoot(readRoot)

	if err := s.checkIngestSourceStability(ctx, readRoot, srcRel); err != nil {
		return IngestLocalResult{}, err
	}
	srcInfo, detectedCat, detectedMediaType, err := sniffIngestSourceInRoot(readRoot, srcRel, name, mediaType)
	if err != nil {
		return IngestLocalResult{}, err
	}
	if err := s.checkLibraryAllowedMediaType(ctx, lib, detectedCat); err != nil {
		return IngestLocalResult{}, err
	}
	if err := filing.ValidateFileCompletenessInRoot(readRoot, srcRel, detectedMediaType); err != nil {
		if errors.Is(err, filing.ErrIncompleteMedia) {
			return IngestLocalResult{}, err
		}
		if filing.IsFileBusyError(err) {
			return IngestLocalResult{}, filing.ErrSourceBusy
		}
		if errors.Is(err, os.ErrNotExist) {
			return IngestLocalResult{}, ErrIngestSourceMissing
		}
		if errors.Is(err, filing.ErrSourceNotRegular) {
			return IngestLocalResult{}, ErrIngestSourceNotRegular
		}
		return IngestLocalResult{}, fail(InternalFailure, "校验源文件容器完整性", err)
	}
	if detectedCat == filing.MediaCategoryVideo && s.videoProbe != nil {
		if err := s.probeVideoComplete(ctx, src); err != nil {
			return IngestLocalResult{}, err
		}
	}

	rel := name
	if dir != "" {
		rel = path.Join(dir, name)
	}
	targetRelOS := filepath.FromSlash(rel)
	target := filepath.Join(lib.RootPath, targetRelOS)
	if !filing.PathWithinRoot(lib.RootPath, target) {
		return IngestLocalResult{}, ErrTargetEscape
	}
	libRoot, err := os.OpenRoot(lib.RootPath)
	if err != nil {
		return IngestLocalResult{}, fail(InternalFailure, "打开媒体库根", err)
	}
	defer filing.CloseRoot(libRoot)

	// 目标已存在：双 os.Root 校验同内容幂等返回，不同内容拒绝覆盖（绝不动源）。
	if targetInfo, statErr := libRoot.Lstat(targetRelOS); statErr == nil {
		return s.ingestLocalExisting(ctx, lib, readRoot, srcRel, libRoot, targetRelOS, target, rel, name, mediaType, srcInfo.Size(), targetInfo)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return IngestLocalResult{}, fail(InternalFailure, "检查目标路径", statErr)
	}

	// D-09 同盘快路径预检：先按 size_bytes 查启用库是否存在同大小资产。
	// 无撞大小零读盘直接进入落盘；仅撞大小时算完 SHA-256 并按 duplicatePolicy 执行防重。
	preDigest, duplicates, skipRes, skipped, err := s.precheckIngestLocalDuplicates(ctx, readRoot, srcRel, srcInfo.Size(), dupPolicy)
	if err != nil || skipped {
		return skipRes, err
	}

	if dir != "" {
		if err := libRoot.MkdirAll(filepath.FromSlash(dir), dirPerm); err != nil {
			return IngestLocalResult{}, fail(InternalFailure, "创建目标目录", err)
		}
	}

	payloadBytes, _ := json.Marshal(ingestLocalIntentPayload{
		Move:         req.Move,
		ReadRoot:     matchedRoot,
		SourceRel:    filepath.ToSlash(srcRel),
		ExpectedSize: srcInfo.Size(),
	})
	intent := s.newIntent(store.FileIntentIngestLocal, lib.ID, "", src, rel, "", string(payloadBytes))
	if err := store.CreateFileIntent(ctx, s.conn, intent); err != nil {
		return IngestLocalResult{}, fail(InternalFailure, "记录本机入库意图", err)
	}

	digest, moved, err := s.placeIngestLocalFile(ctx, lib, dir, intent, readRoot, srcRel, src, libRoot, targetRelOS, target, srcInfo.Size(), req.Move, preDigest)
	if err != nil {
		s.deleteIntentBestEffort(ctx, intent.IntentID)
		return IngestLocalResult{}, err
	}

	asset, err := s.ingestPlaced(ctx, lib.ID, target, rel, name, mediaType, nil, false, digest.SHA256, intent.IntentID, "")
	if err != nil {
		// 索引失败保留意图与已落盘文件，供启动恢复自动补齐且不丢源。
		return IngestLocalResult{
			LibraryID:  lib.ID,
			RelPath:    rel,
			FileName:   name,
			MediaType:  mediaType,
			SHA256:     digest.SHA256,
			SourceKept: !moved,
		}, fail(InternalFailure, "入库索引", err)
	}
	sourceKept := !req.Move
	if req.Move && !moved {
		// 跨分区：目标已落位、摘要复核通过且已入库，经读根句柄安全删源。
		if err := readRoot.Remove(srcRel); err != nil {
			s.logger.Warn("本机入库删源失败（目标已入库，源保留）", "src", srcRel, "err", err)
			sourceKept = true
		}
	}
	res := IngestLocalResult{
		Status:           IngestLocalStatusIngested,
		AssetID:          asset.AssetID,
		LibraryID:        lib.ID,
		RelPath:          rel,
		FileName:         name,
		MediaType:        mediaType,
		SizeBytes:        asset.SizeBytes,
		SHA256:           digest.SHA256,
		SourceKept:       sourceKept,
		DuplicateMatches: duplicates,
	}
	if err := s.applyIngestInitialMetadata(ctx, asset.AssetID, req.InitialMetadata); err != nil {
		return res, err
	}
	return res, nil
}

// precheckIngestLocalDuplicates 实现 D-09 预检与 P4-3b 结构化防重：
// 无撞 size_bytes 直接返回零值（毫秒 rename 快路径不读全文件）；撞大小算源 SHA-256 并按策略处理。
func (s *Service) precheckIngestLocalDuplicates(
	ctx context.Context,
	readRoot *os.Root,
	srcRel string,
	srcSize int64,
	dupPolicy DuplicatePolicy,
) (filing.Digest, []DuplicateAsset, IngestLocalResult, bool, error) {
	hasSameSize, err := store.HasEnabledAssetBySize(ctx, s.conn, srcSize)
	if err != nil {
		return filing.Digest{}, nil, IngestLocalResult{}, false, fail(InternalFailure, "按大小预检同指纹候选", err)
	}
	if !hasSameSize {
		return filing.Digest{}, nil, IngestLocalResult{}, false, nil
	}
	digest, err := filing.FileSHA256InRoot(readRoot, srcRel)
	if err != nil {
		if filing.IsFileBusyError(err) {
			return filing.Digest{}, nil, IngestLocalResult{}, false, filing.ErrSourceBusy
		}
		return filing.Digest{}, nil, IngestLocalResult{}, false, fail(InternalFailure, "计算源文件摘要", err)
	}
	duplicates, err := s.findDuplicates(ctx, srcSize, digest.SHA256)
	if err != nil || len(duplicates) == 0 {
		return digest, nil, IngestLocalResult{}, false, err
	}
	switch dupPolicy {
	case DuplicatePolicyReject:
		return digest, nil, IngestLocalResult{}, false, &DuplicateAssetError{Duplicates: duplicates}
	case DuplicatePolicySkip:
		first := duplicates[0]
		return digest, duplicates, IngestLocalResult{
			Status:           IngestLocalStatusDuplicateSkipped,
			AssetID:          first.AssetID,
			LibraryID:        first.LibraryID,
			RelPath:          first.Path,
			FileName:         first.FileName,
			MediaType:        first.MediaType,
			SizeBytes:        first.SizeBytes,
			SHA256:           digest.SHA256,
			SourceKept:       true,
			DuplicateSkipped: true,
			DuplicateMatches: duplicates,
		}, true, nil
	default:
		return digest, duplicates, IngestLocalResult{}, false, nil
	}
}

func (s *Service) prepareIngestLocal(ctx context.Context, req IngestLocalRequest) (db.Library, string, string, string, string, string, string, error) {
	roots := s.cfg.IngestLocal.ReadRoots
	if len(roots) == 0 {
		return db.Library{}, "", "", "", "", "", "", ErrIngestLocalDisabled
	}
	name, mediaType, err := uploadFilename(req.FileName)
	if err != nil {
		return db.Library{}, "", "", "", "", "", "", err
	}
	dir, err := normalizeUploadDir(req.Directory)
	if err != nil {
		return db.Library{}, "", "", "", "", "", "", err
	}
	if req.LibraryID == "" {
		return db.Library{}, "", "", "", "", "", "", fail(InvalidLibrary, "查询库", nil)
	}
	lib, err := s.q.GetLibrary(ctx, req.LibraryID)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Library{}, "", "", "", "", "", "", fail(InvalidLibrary, "查询库", err)
	}
	if err != nil {
		return db.Library{}, "", "", "", "", "", "", fail(InternalFailure, "查询库", err)
	}
	src := filepath.Clean(req.SourcePath)
	matchedRoot, srcRel, ok := resolveWithinAnyRoot(roots, src)
	if !ok {
		return db.Library{}, "", "", "", "", "", "", ErrIngestSourceOutsideRoots
	}
	return lib, name, mediaType, dir, matchedRoot, srcRel, src, nil
}

func (s *Service) placeIngestLocalFile(
	ctx context.Context,
	lib db.Library,
	dir string,
	intent store.FileIntent,
	readRoot *os.Root,
	srcRel, srcAbs string,
	libRoot *os.Root,
	targetRelOS, targetAbs string,
	srcSize int64,
	move bool,
	preDigest filing.Digest,
) (filing.Digest, bool, error) {
	digest := preDigest
	moved := false
	if move {
		// 同分区 rename 是原子零拷贝（未撞大小时 preDigest 为空，交后台低速补算；
		// 撞大小时 preDigest 已由预检算出，此处直接复用不二次读盘）；
		// 跨分区（EXDEV）走下面的双 os.Root 暂存复制+复核+转正分支。
		if err := s.ingestRename(srcAbs, targetAbs); err == nil {
			placedInfo, statErr := libRoot.Lstat(targetRelOS)
			if statErr != nil || placedInfo.Size() != srcSize {
				if rbErr := s.ingestRename(targetAbs, srcAbs); rbErr != nil {
					s.logger.Error("本机入库 rename 后大小漂移且回滚源文件失败", "target", targetRelOS, "expectedSize", srcSize, "statErr", statErr, "rollbackErr", rbErr)
				}
				if statErr == nil {
					return filing.Digest{}, false, filing.ErrSourceBusy
				}
				return filing.Digest{}, false, fail(InternalFailure, "核对落位文件大小", statErr)
			}
			moved = true
		} else if filing.IsFileBusyError(err) {
			return filing.Digest{}, false, filing.ErrSourceBusy
		} else if !filing.IsCrossDeviceError(err) {
			return filing.Digest{}, false, fail(InternalFailure, "移动源文件", err)
		}
	}
	if !moved {
		if err := s.checkUploadStorage(ctx, lib.RootPath, srcSize); err != nil {
			return filing.Digest{}, false, err
		}
		// 先经双 os.Root 复制并校验到同目录隐藏暂存名，校验+Sync 通过后再在库锁内转正，
		// 杜绝复制半途崩溃把残缺文件落在最终路径上并 409 阻塞重试（P1-2）。
		stagingRel := path.Join(dir, UploadTmpPrefix+uuid.NewString()+uploadTmpSuffix)
		stagingRelOS := filepath.FromSlash(stagingRel)
		if err := store.UpdateFileIntentStage(ctx, s.conn, intent.IntentID, stagingRel, intent.PayloadJSON, store.FormatTimestamp(s.now())); err != nil {
			return filing.Digest{}, false, fail(InternalFailure, "登记本机入库暂存路径", err)
		}
		var err error
		digest, err = filing.CopyFileVerifiedBetweenRoots(readRoot, srcRel, libRoot, stagingRelOS)
		if err != nil {
			s.cleanStaging(libRoot, stagingRelOS)()
			if filing.IsFileBusyError(err) {
				return filing.Digest{}, false, filing.ErrSourceBusy
			}
			if curInfo, statErr := readRoot.Lstat(srcRel); statErr == nil && curInfo.Size() != srcSize {
				return filing.Digest{}, false, filing.ErrSourceBusy
			}
			return filing.Digest{}, false, fail(InternalFailure, "复制源文件", err)
		}
		stagingInfo, statErr := libRoot.Lstat(stagingRelOS)
		if statErr != nil || digest.Size != srcSize || stagingInfo.Size() != srcSize {
			s.cleanStaging(libRoot, stagingRelOS)()
			if statErr == nil {
				return filing.Digest{}, false, filing.ErrSourceBusy
			}
			return filing.Digest{}, false, fail(InternalFailure, "核对暂存文件大小", statErr)
		}
		if curSrc, curErr := readRoot.Lstat(srcRel); curErr == nil && curSrc.Size() != srcSize {
			s.cleanStaging(libRoot, stagingRelOS)()
			return filing.Digest{}, false, filing.ErrSourceBusy
		}
		if err := filing.WithLibraryGate(lib.ID, func() error {
			return filing.RenameInRoot(libRoot, stagingRelOS, targetRelOS)
		}); err != nil {
			s.cleanStaging(libRoot, stagingRelOS)()
			if errors.Is(err, filing.ErrMoveTargetExists) {
				return filing.Digest{}, false, ErrIngestTargetExists
			}
			return filing.Digest{}, false, fail(InternalFailure, "发布本机入库文件", err)
		}
	}
	return digest, moved, nil
}

// ingestLocalExisting 目标已存在时的双 os.Root 幂等判定：size 相等且 SHA-256 一致才算
// already_present（源不动）；否则 409。已存在但缺 DB 行时补建索引（自愈）。
func (s *Service) ingestLocalExisting(
	ctx context.Context,
	lib db.Library,
	readRoot *os.Root,
	srcRel string,
	libRoot *os.Root,
	targetRelOS, targetAbs, rel, name, mediaType string,
	srcSize int64,
	targetInfo os.FileInfo,
) (IngestLocalResult, error) {
	if targetInfo.Mode()&os.ModeSymlink != 0 || !targetInfo.Mode().IsRegular() || targetInfo.Size() != srcSize {
		return IngestLocalResult{}, ErrIngestTargetExists
	}
	srcDigest, err := filing.FileSHA256InRoot(readRoot, srcRel)
	if err != nil {
		return IngestLocalResult{}, fail(InternalFailure, "计算源摘要", err)
	}
	dstDigest, err := filing.FileSHA256InRoot(libRoot, targetRelOS)
	if err != nil {
		return IngestLocalResult{}, fail(InternalFailure, "计算目标摘要", err)
	}
	if srcDigest != dstDigest {
		return IngestLocalResult{}, ErrIngestTargetExists
	}
	asset, err := s.ingestPlaced(ctx, lib.ID, targetAbs, rel, name, mediaType, nil, false, dstDigest.SHA256, "", "")
	if err != nil {
		return IngestLocalResult{}, fail(InternalFailure, "入库索引", err)
	}
	return IngestLocalResult{
		Status:     IngestLocalStatusPresent,
		AssetID:    asset.AssetID,
		LibraryID:  lib.ID,
		RelPath:    rel,
		FileName:   name,
		MediaType:  mediaType,
		SizeBytes:  asset.SizeBytes,
		SHA256:     dstDigest.SHA256,
		SourceKept: true,
	}, nil
}

// checkIngestSourceStability 防写入中抢跑：若源文件最近在 freshWindow 内被修改，
// 短暂等待 probeDelay 后复核 Lstat，若 Size/ModTime/inode 变化即判 ErrSourceBusy。
func (s *Service) checkIngestSourceStability(ctx context.Context, readRoot *os.Root, srcRel string) error {
	first, err := readRoot.Lstat(srcRel)
	if errors.Is(err, os.ErrNotExist) {
		return ErrIngestSourceMissing
	}
	if err != nil {
		return fail(InternalFailure, "读取源文件状态", err)
	}
	if first.Mode()&os.ModeSymlink != 0 || !first.Mode().IsRegular() {
		return ErrIngestSourceNotRegular
	}
	if s.ingestStabilityFreshWindow <= 0 || s.now().Sub(first.ModTime()) >= s.ingestStabilityFreshWindow {
		return nil
	}
	if s.ingestStabilityProbeDelay > 0 {
		timer := time.NewTimer(s.ingestStabilityProbeDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fail(InternalFailure, "等待源文件写入稳定", ctx.Err())
		case <-timer.C:
		}
	}
	second, err := readRoot.Lstat(srcRel)
	if errors.Is(err, os.ErrNotExist) {
		return filing.ErrSourceBusy
	}
	if err != nil {
		return fail(InternalFailure, "复核源文件写入稳定性", err)
	}
	if second.Mode()&os.ModeSymlink != 0 || !second.Mode().IsRegular() {
		return ErrIngestSourceNotRegular
	}
	if second.Size() != first.Size() || !second.ModTime().Equal(first.ModTime()) || !os.SameFile(first, second) {
		return filing.ErrSourceBusy
	}
	return nil
}

// sniffIngestSourceInRoot 经读根 os.Root 校验普通文件并读取文件头做扩展名↔魔数比对，
// 同时返回按文件头魔数判定的大类（供库级 allowed_media_types 门禁使用）与规范 MIME 类型。
func sniffIngestSourceInRoot(readRoot *os.Root, srcRel, name, fallbackMediaType string) (os.FileInfo, string, filing.MediaType, error) {
	head, info, err := filing.SniffHeadInRoot(readRoot, srcRel, filing.RecommendedHeadBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", "", ErrIngestSourceMissing
	}
	if errors.Is(err, filing.ErrSourceNotRegular) {
		return nil, "", "", ErrIngestSourceNotRegular
	}
	if filing.IsFileBusyError(err) {
		return nil, "", "", filing.ErrSourceBusy
	}
	if err != nil {
		return nil, "", "", fail(InternalFailure, "读取源文件信息", err)
	}
	if info.Size() <= 0 {
		return nil, "", "", &filing.IncompleteMediaError{Reason: "文件为空（0 字节）"}
	}
	if err := filing.ValidateUpload(name, info.Size(), math.MaxInt64, head); err != nil {
		return nil, "", "", err
	}
	detected := fallbackMediaType
	if cat, ok := filing.SniffMediaCategory(head); ok {
		detected = cat
	}
	sniffedMT, _ := filing.SniffMagic(head)
	return info, detected, sniffedMT, nil
}

// resolveWithinAnyRoot 判定绝对路径是否落在任一授权读根内，并返回命中的读根与相对路径。
func resolveWithinAnyRoot(roots []string, abs string) (string, string, bool) {
	if !filepath.IsAbs(abs) {
		return "", "", false
	}
	for _, root := range roots {
		cleaned := filepath.Clean(root)
		if cleaned == "" || cleaned == "." {
			continue
		}
		if !filing.PathWithinRoot(cleaned, abs) {
			continue
		}
		rel, err := filepath.Rel(cleaned, abs)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		return cleaned, rel, true
	}
	return "", "", false
}
