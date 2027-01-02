// batch_organize.go：批量移动/重命名/跨库整理的类型定义与预演规划（Phase 5 D-18 / D-19）。
//
// 核心契约：
//   - 单次上限 100 项，dryRun=true 纯预演不落盘、不写库；
//   - 目标库强制按文件头魔数执行 allowed_media_types 校验（返回建议目标库列表）；
//   - 支持 namingPrefix + fillGaps 顺序补号，复用 filing 既有编号解析器；
//   - 实际落盘、字幕随迁、单事务提交与回滚见同包 batch_organize_exec.go。
package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

// MaxBatchOrganizeItems 单次批量整理条数上限（与 api/openapi.yaml maxItems: 100 对齐）。
const MaxBatchOrganizeItems = 100

// 批量整理单项状态常量（与 OpenAPI BatchOrganizeItemStatus 枚举一致）。
const (
	BatchOrganizePlanned   = "planned"
	BatchOrganizeMoved     = "moved"
	BatchOrganizeUnchanged = "unchanged"
	BatchOrganizeFailed    = "failed"
)

// BatchOrganizeItem 是批量整理的单项意图。
type BatchOrganizeItem struct {
	AssetID         string
	TargetLibraryID *string
	TargetDirectory *string
	NewName         *string
	NamingPrefix    string
	FillGaps        bool
}

// BatchOrganizeRequest 批量整理请求。
type BatchOrganizeRequest struct {
	DryRun bool
	Items  []BatchOrganizeItem
}

// BatchOrganizeItemResult 批量整理单项结果。
type BatchOrganizeItemResult struct {
	AssetID            string
	Status             string
	FromLibraryID      string
	ToLibraryID        string
	FromRelPath        string
	ToRelPath          string
	SubtitlesMoved     int
	Warnings           []string
	ErrorCode          string
	ErrorMessage       string
	DetectedMediaType  string
	AllowedMediaTypes  []string
	SuggestedLibraries []SuggestedLibrary
}

// BatchOrganizeResult 批量整理汇总结果。
type BatchOrganizeResult struct {
	DryRun  bool
	Applied int
	Skipped int
	Failed  int
	Items   []BatchOrganizeItemResult
}

type plannedOrganizeMove struct {
	index        int
	row          db.GetAssetWithLibraryRow
	targetLib    db.Library
	targetRel    string
	targetName   string
	sameLibrary  bool
	isCaseRename bool
}

type executedOrganizeMove struct {
	plan     plannedOrganizeMove
	intentID string
	subPairs []subtitle.MigratedPair
	warnings []string
}

type prefixSeqAllocator struct {
	occupied map[string]map[int]bool
	cursors  map[string]int
}

// BatchOrganize 执行批量移动/重命名/跨库整理（支持 dryRun 预演）。
func (s *Service) BatchOrganize(ctx context.Context, req BatchOrganizeRequest) (BatchOrganizeResult, error) {
	if len(req.Items) == 0 || len(req.Items) > MaxBatchOrganizeItems {
		return BatchOrganizeResult{}, fail(InvalidBatchOrganizeInput, fmt.Sprintf("items 数量须在 1..%d 之间", MaxBatchOrganizeItems), nil)
	}
	libs, err := s.q.ListLibraries(ctx)
	if err != nil {
		return BatchOrganizeResult{}, fail(InternalFailure, "查询媒体库列表", err)
	}
	libsByID := make(map[string]db.Library, len(libs))
	for _, l := range libs {
		libsByID[l.ID] = l
	}

	results, plans := s.planBatchOrganize(ctx, req.Items, libsByID)
	out := BatchOrganizeResult{DryRun: req.DryRun, Items: results}
	if req.DryRun || len(plans) == 0 {
		tallyBatchOrganize(&out)
		return out, nil
	}

	if err := s.executeBatchOrganize(ctx, plans, out.Items); err != nil {
		return BatchOrganizeResult{}, err
	}
	tallyBatchOrganize(&out)
	return out, nil
}

func tallyBatchOrganize(out *BatchOrganizeResult) {
	for _, item := range out.Items {
		switch item.Status {
		case BatchOrganizePlanned, BatchOrganizeMoved:
			out.Applied++
		case BatchOrganizeUnchanged:
			out.Skipped++
		case BatchOrganizeFailed:
			out.Failed++
		}
	}
}

func (s *Service) planBatchOrganize(
	ctx context.Context,
	items []BatchOrganizeItem,
	libsByID map[string]db.Library,
) ([]BatchOrganizeItemResult, []plannedOrganizeMove) {
	results := make([]BatchOrganizeItemResult, len(items))
	plans := make([]plannedOrganizeMove, 0, len(items))
	seenAsset := make(map[string]bool, len(items))
	claimedTargets := make(map[string]bool, len(items))
	alloc := &prefixSeqAllocator{
		occupied: make(map[string]map[int]bool),
		cursors:  make(map[string]int),
	}

	for i, item := range items {
		res, plan, ok := s.planSingleOrganizeItem(ctx, i, item, libsByID, seenAsset, claimedTargets, alloc)
		results[i] = res
		if ok {
			plans = append(plans, plan)
		}
	}
	return results, plans
}

func (s *Service) planSingleOrganizeItem(
	ctx context.Context,
	idx int,
	item BatchOrganizeItem,
	libsByID map[string]db.Library,
	seenAsset, claimedTargets map[string]bool,
	alloc *prefixSeqAllocator,
) (BatchOrganizeItemResult, plannedOrganizeMove, bool) {
	res := BatchOrganizeItemResult{AssetID: item.AssetID, Status: BatchOrganizeFailed}
	if seenAsset[item.AssetID] {
		res.ErrorCode, res.ErrorMessage = "CONFLICT", "同一批次包含重复的 assetId"
		return res, plannedOrganizeMove{}, false
	}
	seenAsset[item.AssetID] = true

	row, err := s.q.GetAssetWithLibrary(ctx, item.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		res.ErrorCode, res.ErrorMessage = "NOT_FOUND", "资产不存在"
		return res, plannedOrganizeMove{}, false
	}
	if err != nil {
		res.ErrorCode, res.ErrorMessage = "INTERNAL", "查询资产失败"
		return res, plannedOrganizeMove{}, false
	}
	res.FromLibraryID, res.FromRelPath = row.LibraryID, row.RelPath

	srcLib, srcOK := libsByID[row.LibraryID]
	if !srcOK {
		res.ErrorCode, res.ErrorMessage = "LIBRARY_NOT_FOUND", "源媒体库不存在"
		return res, plannedOrganizeMove{}, false
	}

	targetLibID := row.LibraryID
	if item.TargetLibraryID != nil && strings.TrimSpace(*item.TargetLibraryID) != "" {
		targetLibID = strings.TrimSpace(*item.TargetLibraryID)
	}
	targetLib, ok := libsByID[targetLibID]
	if !ok {
		res.ToLibraryID = targetLibID
		res.ErrorCode, res.ErrorMessage = "LIBRARY_NOT_FOUND", "目标媒体库不存在"
		return res, plannedOrganizeMove{}, false
	}
	res.ToLibraryID = targetLib.ID
	if targetLib.Enabled != 1 {
		res.ErrorCode, res.ErrorMessage = "LIBRARY_DISABLED", "目标媒体库已禁用"
		return res, plannedOrganizeMove{}, false
	}
	if targetLib.Kind != srcLib.Kind {
		res.ErrorCode, res.ErrorMessage = "CROSS_LIBRARY_KIND_FORBIDDEN", "不允许跨媒体库类型（normal 与 cos）迁移资产"
		return res, plannedOrganizeMove{}, false
	}

	targetDir, err := resolveBatchTargetDir(row.RelPath, item.TargetDirectory)
	if err != nil {
		res.ErrorCode, res.ErrorMessage = "INVALID_PARAM", "目标目录不合法"
		return res, plannedOrganizeMove{}, false
	}
	targetName, errCode, errMsg := s.resolveBatchTargetName(ctx, row, targetLib.ID, targetDir, item, alloc)
	if errCode != "" {
		res.ErrorCode, res.ErrorMessage = errCode, errMsg
		return res, plannedOrganizeMove{}, false
	}
	targetRel := path.Join(targetDir, targetName)
	res.ToRelPath = targetRel

	sameLib := targetLib.ID == row.LibraryID
	if sameLib && targetRel == row.RelPath {
		res.Status = BatchOrganizeUnchanged
		return res, plannedOrganizeMove{}, false
	}

	if !s.validateBatchPlanEndpoints(ctx, row, targetLib, targetRel, &res) {
		return res, plannedOrganizeMove{}, false
	}
	claimKey := targetLib.ID + "\x00" + strings.ToLower(targetRel)
	if claimedTargets[claimKey] {
		res.ErrorCode, res.ErrorMessage = "TARGET_EXISTS", "批次内存在相同目标路径冲突"
		return res, plannedOrganizeMove{}, false
	}
	claimedTargets[claimKey] = true

	res.Status = BatchOrganizePlanned
	isCaseOnly := sameLib && strings.EqualFold(row.RelPath, targetRel) && row.RelPath != targetRel
	return res, plannedOrganizeMove{
		index: idx, row: row, targetLib: targetLib,
		targetRel: targetRel, targetName: targetName,
		sameLibrary: sameLib, isCaseRename: isCaseOnly,
	}, true
}

func resolveBatchTargetDir(currentRel string, targetDir *string) (string, error) {
	if targetDir == nil {
		d := path.Dir(currentRel)
		if d == "." {
			return "", nil
		}
		return d, nil
	}
	if *targetDir == "" {
		return "", nil
	}
	return filing.NormalizeRelPath(*targetDir)
}

func mediaSequenceBucket(mediaType string) string {
	if mediaType == scanner.MediaTypeVideo {
		return scanner.MediaTypeVideo
	}
	return scanner.MediaTypeImage
}

func (s *Service) resolveBatchTargetName(
	ctx context.Context,
	row db.GetAssetWithLibraryRow,
	targetLibID, targetDir string,
	item BatchOrganizeItem,
	alloc *prefixSeqAllocator,
) (string, string, string) {
	if item.NewName != nil && *item.NewName != "" {
		if !utf8.ValidString(*item.NewName) || strings.ContainsRune(*item.NewName, utf8.RuneError) {
			return "", "INVALID_FILENAME", "新文件名包含编码替换符"
		}
		name, err := filing.SanitizeFilename(*item.NewName)
		if err != nil {
			return "", "INVALID_FILENAME", "新文件名不合法"
		}
		if _, ok := scanner.ClassifyMedia(name); !ok {
			return "", "INVALID_EXTENSION", "扩展名不在白名单"
		}
		return name, "", ""
	}
	prefix := strings.TrimSpace(item.NamingPrefix)
	if prefix != "" {
		if !utf8.ValidString(prefix) || strings.ContainsRune(prefix, utf8.RuneError) {
			return "", "INVALID_FILENAME", "命名前缀包含非法字符"
		}
		num, keepOriginal, err := s.nextPrefixSequenceNumber(ctx, row, targetLibID, targetDir, prefix, alloc)
		if err != nil {
			return "", "INTERNAL", "计算补号序列失败"
		}
		if keepOriginal {
			return path.Base(row.RelPath), "", ""
		}
		ext := path.Ext(row.FileName)
		candidate := fmt.Sprintf("%s %s%s", prefix, strconv.Itoa(num), ext)
		name, err := filing.SanitizeFilename(candidate)
		if err != nil {
			return "", "INVALID_FILENAME", "生成的补号文件名不合法"
		}
		return name, "", ""
	}
	return path.Base(row.RelPath), "", ""
}

func (s *Service) nextPrefixSequenceNumber(
	ctx context.Context,
	row db.GetAssetWithLibraryRow,
	libID, targetDir, prefix string,
	alloc *prefixSeqAllocator,
) (int, bool, error) {
	normPrefix := filing.NormalizeNamingPrefix(prefix)
	targetBucket := mediaSequenceBucket(row.MediaType)
	key := libID + "\x00" + targetBucket + "\x00" + normPrefix

	occ, exists := alloc.occupied[key]
	if !exists {
		names, err := s.q.ListFileNamesForSuggestions(ctx, libID)
		if err != nil {
			return 0, false, err
		}
		occ = make(map[int]bool)
		maxNum := 0
		for _, fn := range names {
			mt, ok := scanner.ClassifyMedia(fn)
			if !ok || mediaSequenceBucket(mt) != targetBucket {
				continue
			}
			fnPrefix, seq, ok := filing.ParseFamilySequence(fn)
			if !ok || fnPrefix != normPrefix || seq < 1 || seq > filing.MaxSequenceNumberForGaps {
				continue
			}
			occ[seq] = true
			if seq > maxNum {
				maxNum = seq
			}
		}
		alloc.occupied[key] = occ
		alloc.cursors[key] = maxNum + 1
	}

	currentDir := path.Dir(row.RelPath)
	if currentDir == "." {
		currentDir = ""
	}
	rowPrefix, curSeq, hasCurSeq := filing.ParseFamilySequence(row.FileName)
	inSameFamily := libID == row.LibraryID &&
		hasCurSeq &&
		rowPrefix == normPrefix &&
		curSeq >= 1 && curSeq <= filing.MaxSequenceNumberForGaps

	if inSameFamily {
		// 资产已归属同一目标库前缀家族：仅当存在严格更小的未占用空号时回填（如 8→1），
		// 且在单批规划期间不释放磁盘尚存的 curSeq，防止同批后续项撞盘误报 TARGET_EXISTS；
		// 无更小空号时同目录保持 unchanged、跨目录保留原号迁入新目录（绝不误升号）。
		minGap := 0
		for n := 1; n < curSeq; n++ {
			if !occ[n] {
				minGap = n
				break
			}
		}
		if minGap > 0 {
			occ[minGap] = true
			return minGap, false, nil
		}
		return curSeq, targetDir == currentDir, nil
	}

	cursor := alloc.cursors[key]
	// 强制启用最小空号优先（fillGaps=true），杜绝调用方漏传或传 false 导致跳号。
	n := filing.NextGapOrIncrement(occ, true, &cursor)
	alloc.cursors[key] = cursor
	return n, false, nil
}

func (s *Service) validateBatchPlanEndpoints(
	ctx context.Context,
	row db.GetAssetWithLibraryRow,
	targetLib db.Library,
	targetRel string,
	res *BatchOrganizeItemResult,
) bool {
	srcAbs := filepath.Join(row.RootPath, filepath.FromSlash(row.RelPath))
	dstAbs := filepath.Join(targetLib.RootPath, filepath.FromSlash(targetRel))
	if !filing.PathWithinRoot(row.RootPath, srcAbs) || !filing.PathWithinRoot(targetLib.RootPath, dstAbs) {
		res.ErrorCode, res.ErrorMessage = "PATH_ESCAPE", "源或目标路径越界"
		return false
	}
	srcRoot, err := os.OpenRoot(row.RootPath)
	if err != nil {
		res.ErrorCode, res.ErrorMessage = "INTERNAL", "打开源媒体库失败"
		return false
	}
	defer filing.CloseRoot(srcRoot)

	head, _, err := filing.SniffHeadInRoot(srcRoot, filepath.FromSlash(row.RelPath), filing.RecommendedHeadBytes)
	if errors.Is(err, os.ErrNotExist) {
		res.ErrorCode, res.ErrorMessage = "FILE_MISSING", "源文件不存在"
		return false
	}
	if err != nil {
		res.ErrorCode, res.ErrorMessage = "INTERNAL", "读取源文件头失败"
		return false
	}
	detected := row.MediaType
	if cat, ok := filing.SniffMediaCategory(head); ok {
		detected = cat
	}
	if err := s.checkLibraryAllowedMediaType(ctx, targetLib, detected); err != nil {
		var disallowed *LibraryMediaTypeDisallowedError
		if errors.As(err, &disallowed) {
			res.ErrorCode = "LIBRARY_MEDIA_TYPE_DISALLOWED"
			res.ErrorMessage = "目标媒体库不允许此文件类型"
			res.DetectedMediaType = disallowed.DetectedMediaType
			res.AllowedMediaTypes = disallowed.AllowedMediaTypes
			res.SuggestedLibraries = disallowed.SuggestedLibraries
			return false
		}
		res.ErrorCode, res.ErrorMessage = "INTERNAL", "校验目标库媒体类型白名单失败"
		return false
	}

	dstRoot, err := os.OpenRoot(targetLib.RootPath)
	if err != nil {
		res.ErrorCode, res.ErrorMessage = "INTERNAL", "打开目标媒体库失败"
		return false
	}
	defer filing.CloseRoot(dstRoot)

	sameLib := targetLib.ID == row.LibraryID
	if err := checkBatchTargetConflict(ctx, s.q, dstRoot, targetLib.ID, row.AssetID, row.RelPath, targetRel, sameLib); err != nil {
		res.ErrorCode, res.ErrorMessage = "TARGET_EXISTS", "目标位置已被占用"
		return false
	}
	return true
}

func checkBatchTargetConflict(
	ctx context.Context,
	q *db.Queries,
	dstRoot *os.Root,
	targetLibID, assetID, srcRel, targetRel string,
	sameLib bool,
) error {
	targetOS := filepath.FromSlash(targetRel)
	if _, err := dstRoot.Lstat(targetOS); err == nil {
		if sameLib {
			sameFile, caseErr := filing.IsCaseOnlySameFileInRoot(dstRoot, filepath.FromSlash(srcRel), targetOS)
			if caseErr != nil || !sameFile {
				return filing.ErrMoveTargetExists
			}
		} else {
			return filing.ErrMoveTargetExists
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if existing, err := q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: targetLibID, RelPath: targetRel}); err == nil {
		if existing.AssetID != assetID {
			return filing.ErrMoveTargetExists
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}
