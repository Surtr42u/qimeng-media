// ingest_local_batch.go：本机直接入库初始元数据绑定与批量本机入库编排（Phase 5 D-18）。
//
// 职责：
//   - 单条/批量入库共用初始元数据预检（在触碰磁盘之前拦截 COS 库绑定常规作者/出处、非法标签与无效作者 ID）；
//   - 单条入库落盘并建索引后按需写入显式出处/角色（source_origin='explicit'）、按名创建/绑定标签与常规作者；
//   - 批量入库（上限 100 项）支持共享默认值与逐项覆盖，单条遇白名单拦截/目标冲突/重复拒绝时不中止整批。
package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/authoring"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

const (
	// MaxIngestLocalBatchItems 单次批量本机入库条数上限（与 api/openapi.yaml maxItems: 100 对齐）。
	MaxIngestLocalBatchItems = 100
	maxIngestInitialTags     = 64
	maxIngestTagRunes        = 100
	maxIngestAuthorInputs    = 32
)

// IngestLocalStatusFailed 表示批量本机入库中单条执行或校验失败。
const IngestLocalStatusFailed = "failed"

// IngestInitialMetadata 携带本机入库成功后同步写入的初始元数据（全字段可选）。
type IngestInitialMetadata struct {
	Source           *string
	Characters       []string
	CharacterEntries []CharacterInput
	Tags             []string
	AuthorIDs        []string
	NewAuthorNames   []string
}

func (m *IngestInitialMetadata) hasSourceOrCharacters() bool {
	if m == nil {
		return false
	}
	return (m.Source != nil && strings.TrimSpace(*m.Source) != "") ||
		len(m.Characters) > 0 || len(m.CharacterEntries) > 0
}

func (m *IngestInitialMetadata) hasAuthors() bool {
	if m == nil {
		return false
	}
	return len(m.AuthorIDs) > 0 || len(m.NewAuthorNames) > 0
}

// IngestLocalBatchDefaults 批量本机入库的共享默认值（单项非空时优先覆盖）。
type IngestLocalBatchDefaults struct {
	Directory       string
	Move            *bool
	DuplicatePolicy DuplicatePolicy
	Metadata        *IngestInitialMetadata
}

// IngestLocalBatchItem 是批量本机入库中的单条意图。
type IngestLocalBatchItem struct {
	SourcePath      string
	FileName        string
	Directory       *string
	Move            *bool
	DuplicatePolicy *DuplicatePolicy
	Metadata        *IngestInitialMetadata
}

// IngestLocalBatchRequest 批量本机入库请求。
type IngestLocalBatchRequest struct {
	LibraryID       string
	Move            *bool
	DuplicatePolicy DuplicatePolicy
	Defaults        *IngestLocalBatchDefaults
	Items           []IngestLocalBatchItem
}

// IngestLocalBatchItemResult 批量本机入库单项结果（含错误码与目标库建议）。
type IngestLocalBatchItemResult struct {
	Index              int
	SourcePath         string
	FileName           string
	Status             string
	AssetID            string
	LibraryID          string
	RelPath            string
	MediaType          string
	SizeBytes          int64
	SHA256             string
	SourceKept         bool
	DuplicateSkipped   bool
	DuplicateMatches   []DuplicateAsset
	ErrorCode          string
	ErrorMessage       string
	DetectedMediaType  string
	AllowedMediaTypes  []string
	SuggestedLibraries []SuggestedLibrary
}

// IngestLocalBatchResult 批量本机入库汇总结果。
type IngestLocalBatchResult struct {
	Total            int
	Ingested         int
	AlreadyPresent   int
	DuplicateSkipped int
	Failed           int
	Items            []IngestLocalBatchItemResult
}

// IngestLocalBatch 顺序执行一批本机入库请求：前置校验批次大小、读根配置与目标库存在性，
// 逐项复用 IngestLocal（完整保留 D-09 零读盘 rename 快路径与魔数白名单门禁），单项失败不中断整批。
func (s *Service) IngestLocalBatch(ctx context.Context, req IngestLocalBatchRequest) (IngestLocalBatchResult, error) {
	if len(req.Items) == 0 || len(req.Items) > MaxIngestLocalBatchItems {
		return IngestLocalBatchResult{}, fail(InvalidIngestMetadata, fmt.Sprintf("items 数量须在 1..%d 之间", MaxIngestLocalBatchItems), nil)
	}
	if len(s.cfg.IngestLocal.ReadRoots) == 0 {
		return IngestLocalBatchResult{}, ErrIngestLocalDisabled
	}
	if req.LibraryID == "" {
		return IngestLocalBatchResult{}, fail(InvalidLibrary, "查询库", nil)
	}
	if _, err := s.q.GetLibrary(ctx, req.LibraryID); errors.Is(err, sql.ErrNoRows) {
		return IngestLocalBatchResult{}, fail(InvalidLibrary, "查询库", err)
	} else if err != nil {
		return IngestLocalBatchResult{}, fail(InternalFailure, "查询库", err)
	}

	out := IngestLocalBatchResult{
		Total: len(req.Items),
		Items: make([]IngestLocalBatchItemResult, 0, len(req.Items)),
	}
	for i, item := range req.Items {
		itemReq := mergeIngestBatchItem(req, item)
		res, err := s.IngestLocal(ctx, itemReq)
		if err != nil {
			out.Failed++
			out.Items = append(out.Items, failedIngestBatchItem(i, item.SourcePath, item.FileName, res, err))
			continue
		}
		switch res.Status {
		case IngestLocalStatusIngested:
			out.Ingested++
		case IngestLocalStatusPresent:
			out.AlreadyPresent++
		case IngestLocalStatusDuplicateSkipped:
			out.DuplicateSkipped++
		}
		out.Items = append(out.Items, IngestLocalBatchItemResult{
			Index:            i,
			SourcePath:       item.SourcePath,
			FileName:         res.FileName,
			Status:           res.Status,
			AssetID:          res.AssetID,
			LibraryID:        res.LibraryID,
			RelPath:          res.RelPath,
			MediaType:        res.MediaType,
			SizeBytes:        res.SizeBytes,
			SHA256:           res.SHA256,
			SourceKept:       res.SourceKept,
			DuplicateSkipped: res.DuplicateSkipped,
			DuplicateMatches: res.DuplicateMatches,
		})
	}
	return out, nil
}

func mergeIngestBatchItem(req IngestLocalBatchRequest, item IngestLocalBatchItem) IngestLocalRequest {
	move := true
	if req.Move != nil {
		move = *req.Move
	}
	dir := ""
	dupPolicy := req.DuplicatePolicy
	var baseMeta *IngestInitialMetadata
	if req.Defaults != nil {
		if req.Defaults.Move != nil {
			move = *req.Defaults.Move
		}
		dir = req.Defaults.Directory
		if req.Defaults.DuplicatePolicy != "" {
			dupPolicy = req.Defaults.DuplicatePolicy
		}
		baseMeta = req.Defaults.Metadata
	}
	if item.Directory != nil {
		dir = *item.Directory
	}
	if item.Move != nil {
		move = *item.Move
	}
	if item.DuplicatePolicy != nil {
		dupPolicy = *item.DuplicatePolicy
	}
	return IngestLocalRequest{
		LibraryID:       req.LibraryID,
		SourcePath:      item.SourcePath,
		FileName:        item.FileName,
		Directory:       dir,
		Move:            move,
		DuplicatePolicy: dupPolicy,
		InitialMetadata: mergeInitialMetadata(baseMeta, item.Metadata),
	}
}

func mergeInitialMetadata(base, over *IngestInitialMetadata) *IngestInitialMetadata {
	if base == nil && over == nil {
		return nil
	}
	merged := &IngestInitialMetadata{}
	if base != nil {
		*merged = *base
	}
	if over != nil {
		if over.Source != nil {
			merged.Source = over.Source
		}
		if len(over.Characters) > 0 {
			merged.Characters = over.Characters
		}
		if len(over.CharacterEntries) > 0 {
			merged.CharacterEntries = over.CharacterEntries
		}
		if len(over.Tags) > 0 {
			merged.Tags = over.Tags
		}
		if len(over.AuthorIDs) > 0 {
			merged.AuthorIDs = over.AuthorIDs
		}
		if len(over.NewAuthorNames) > 0 {
			merged.NewAuthorNames = over.NewAuthorNames
		}
	}
	return merged
}

// validateIngestInitialMetadata 在移动或复制源文件之前校验初始元数据合法性，
// 避免文件已搬入库内后因元数据不合法导致半成品状态。
func (s *Service) validateIngestInitialMetadata(ctx context.Context, lib db.Library, meta *IngestInitialMetadata) error {
	if meta == nil {
		return nil
	}
	if meta.hasAuthors() && !scanner.SupportsAuthorAttach(lib.Kind) {
		return fail(UnsupportedLibraryKind, "COS 库不支持绑定常规作者", nil)
	}
	if meta.hasSourceOrCharacters() && lib.Kind != scanner.LibraryKindNormal {
		return fail(UnsupportedLibraryKind, "COS 库不支持常规出处与角色标注", nil)
	}
	if meta.hasSourceOrCharacters() {
		src := ""
		if meta.Source != nil {
			src = *meta.Source
		}
		if err := validateSourceCharactersInput(UpdateSourceCharactersRequest{
			Source:           src,
			Characters:       meta.Characters,
			CharacterEntries: meta.CharacterEntries,
		}); err != nil {
			return fail(InvalidIngestMetadata, err.Error(), err)
		}
	}
	if err := validateIngestTags(meta.Tags); err != nil {
		return err
	}
	if len(meta.AuthorIDs) > maxIngestAuthorInputs || len(meta.NewAuthorNames) > maxIngestAuthorInputs {
		return fail(InvalidIngestMetadata, fmt.Sprintf("作者输入上限为 %d 项", maxIngestAuthorInputs), nil)
	}
	if len(meta.AuthorIDs) > 0 {
		attach := &authorattach.Service{Logger: s.logger}
		if _, err := attach.ResolveRegularAuthors(ctx, s.q, meta.AuthorIDs); err != nil {
			return fail(InvalidIngestMetadata, "作者 ID 无效或指向非常规作者", err)
		}
	}
	if len(meta.NewAuthorNames) > 0 {
		if err := s.validateIngestNewAuthorNames(ctx, meta.NewAuthorNames); err != nil {
			return err
		}
	}
	if meta.hasAuthors() && s.attachAuthors == nil {
		return fail(InternalFailure, "作者绑定服务未装配", errors.New("nil attachAuthors"))
	}
	return nil
}

func (s *Service) validateIngestNewAuthorNames(ctx context.Context, names []string) error {
	ids := make([]string, 0, len(names))
	for i, name := range names {
		if reason := authoring.NewAuthorNameRejectReason(name); reason != "" {
			return fail(InvalidIngestMetadata, fmt.Sprintf("newAuthorNames 第 %d 项非法：%s", i+1, reason), nil)
		}
		canonical := authoring.CanonicalAuthorNames(name)
		if len(canonical) == 0 {
			return fail(InvalidIngestMetadata, fmt.Sprintf("newAuthorNames 第 %d 项规范化后无有效别名", i+1), nil)
		}
		ids = append(ids, authoring.GenerateAuthorID(canonical[0]))
	}
	rows, err := s.q.ListAuthors(ctx)
	if err != nil {
		return fail(InternalFailure, "校验新建作者名冲突", err)
	}
	byID := make(map[string]db.ListAuthorsRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	for i, id := range ids {
		if row, ok := byID[id]; ok && row.Type != authoring.AuthorTypeRegular {
			return fail(InvalidIngestMetadata, fmt.Sprintf("newAuthorNames 第 %d 项与非 regular 类型作者冲突", i+1), authorattach.ErrAuthorIDConflict)
		}
	}
	return nil
}

func validateIngestTags(tags []string) error {
	if len(tags) > maxIngestInitialTags {
		return fail(InvalidIngestMetadata, fmt.Sprintf("标签数量超过上限 %d", maxIngestInitialTags), nil)
	}
	for _, raw := range tags {
		name := strings.TrimSpace(raw)
		if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxIngestTagRunes {
			return fail(InvalidIngestMetadata, "标签名不能为空或超过 100 字符", nil)
		}
		for _, r := range name {
			if unicode.IsControl(r) {
				return fail(InvalidIngestMetadata, "标签名不能包含控制字符", nil)
			}
		}
	}
	return nil
}

func (s *Service) applyIngestInitialMetadata(ctx context.Context, assetID string, meta *IngestInitialMetadata) error {
	if meta == nil {
		return nil
	}
	if meta.hasSourceOrCharacters() {
		src := ""
		if meta.Source != nil {
			src = *meta.Source
		}
		if err := s.UpdateSourceCharacters(ctx, assetID, UpdateSourceCharactersRequest{
			Source:           src,
			Characters:       meta.Characters,
			CharacterEntries: meta.CharacterEntries,
		}); err != nil {
			return err
		}
	}
	if len(meta.Tags) > 0 {
		if err := s.attachIngestTags(ctx, assetID, meta.Tags); err != nil {
			return err
		}
	}
	if meta.hasAuthors() {
		if s.attachAuthors == nil {
			return fail(InternalFailure, "作者绑定服务未装配", errors.New("nil attachAuthors"))
		}
		if err := s.attachAuthors(ctx, assetID, meta.AuthorIDs, meta.NewAuthorNames); err != nil {
			return fail(InvalidIngestMetadata, "绑定初始作者失败", err)
		}
	}
	return nil
}

func (s *Service) attachIngestTags(ctx context.Context, assetID string, rawTags []string) error {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fail(InternalFailure, "开启初始标签事务", err)
	}
	defer s.rollback(tx, "写入初始标签")
	qtx := s.q.WithTx(tx)

	asset, err := qtx.GetAsset(ctx, assetID)
	if err != nil {
		return fail(InternalFailure, "读取入库资产作用域", err)
	}
	assetScope := TagScopeForMediaType(asset.MediaType)
	if !IsValidTagScope(assetScope) {
		return fail(InvalidIngestMetadata, "资产媒体类型不支持标签作用域", nil)
	}
	allTags, err := qtx.ListAllTags(ctx)
	if err != nil {
		return fail(InternalFailure, "读取标签树", err)
	}
	tree := NewTagTree(allTags)
	nowStr := store.FormatTimestamp(s.now())

	resolvedIDs := make([]string, 0, len(rawTags))
	seenInput := make(map[string]struct{}, len(rawTags))
	for _, raw := range rawTags {
		token := strings.TrimSpace(raw)
		if token == "" {
			continue
		}
		if _, dup := seenInput[token]; dup {
			continue
		}
		seenInput[token] = struct{}{}

		tag, ok := tree.byID[token]
		if ok {
			if tag.Scope != assetScope {
				return fail(InvalidIngestMetadata,
					fmt.Sprintf("标签 %s 属于 %s 标签池，不能挂载到 %s 资产", tag.Name, tag.Scope, assetScope), nil)
			}
			resolvedIDs = append(resolvedIDs, tag.ID)
			continue
		}

		byName, gerr := qtx.GetTagByScopeAndName(ctx, db.GetTagByScopeAndNameParams{
			Scope: assetScope,
			Name:  token,
		})
		if errors.Is(gerr, sql.ErrNoRows) {
			byName, gerr = qtx.CreateScopedTag(ctx, db.CreateScopedTagParams{
				ID:        uuid.NewString(),
				Scope:     assetScope,
				Name:      token,
				CreatedAt: nowStr,
			})
			if gerr == nil {
				tree.byID[byName.ID] = byName
			}
		}
		if gerr != nil {
			return fail(InternalFailure, "解析或创建初始标签", gerr)
		}
		resolvedIDs = append(resolvedIDs, byName.ID)
	}

	seenExpanded := make(map[string]struct{}, len(resolvedIDs)*2)
	for _, id := range resolvedIDs {
		for _, ancID := range tree.AncestorsAndSelf(id) {
			ancTag, exists := tree.byID[ancID]
			if !exists || ancTag.Scope != assetScope {
				continue
			}
			if _, dup := seenExpanded[ancID]; dup {
				continue
			}
			seenExpanded[ancID] = struct{}{}
			if err := qtx.AddAssetTagIgnore(ctx, db.AddAssetTagIgnoreParams{
				AssetID:   assetID,
				TagID:     ancID,
				CreatedAt: nowStr,
				Origin:    store.OriginClient,
			}); err != nil {
				return fail(InternalFailure, "绑定初始标签", err)
			}
		}
	}
	if err := qtx.TouchAssetTagSet(ctx, db.TouchAssetTagSetParams{
		TagSetUpdatedAt: nowStr,
		AssetID:         assetID,
	}); err != nil {
		return fail(InternalFailure, "更新标签组时间", err)
	}
	if err := tx.Commit(); err != nil {
		return fail(InternalFailure, "提交初始标签事务", err)
	}
	return nil
}

func failedIngestBatchItem(index int, sourcePath, fileName string, partial IngestLocalResult, err error) IngestLocalBatchItemResult {
	item := IngestLocalBatchItemResult{
		Index:      index,
		SourcePath: sourcePath,
		FileName:   fileName,
		Status:     IngestLocalStatusFailed,
		SourceKept: true,
	}
	if partial.AssetID != "" || partial.LibraryID != "" {
		if partial.FileName != "" {
			item.FileName = partial.FileName
		}
		item.AssetID = partial.AssetID
		item.LibraryID = partial.LibraryID
		item.RelPath = partial.RelPath
		item.MediaType = partial.MediaType
		item.SizeBytes = partial.SizeBytes
		item.SHA256 = partial.SHA256
		item.SourceKept = partial.SourceKept
		item.DuplicateMatches = partial.DuplicateMatches
	}
	var disallowed *LibraryMediaTypeDisallowedError
	if errors.As(err, &disallowed) {
		item.ErrorCode = "LIBRARY_MEDIA_TYPE_DISALLOWED"
		item.ErrorMessage = "目标媒体库不允许此文件类型"
		item.DetectedMediaType = disallowed.DetectedMediaType
		item.AllowedMediaTypes = disallowed.AllowedMediaTypes
		item.SuggestedLibraries = disallowed.SuggestedLibraries
		return item
	}
	var dupErr *DuplicateAssetError
	if errors.As(err, &dupErr) {
		item.ErrorCode = "DUPLICATE_ASSET"
		item.ErrorMessage = "库内已存在同内容指纹资产"
		item.DuplicateMatches = dupErr.Duplicates
		return item
	}
	item.ErrorCode, item.ErrorMessage = classifyIngestItemError(err)
	return item
}

func classifyIngestItemError(err error) (string, string) {
	switch {
	case errors.Is(err, ErrIngestSourceOutsideRoots):
		return "PATH_ESCAPE", "源路径不在授权读根内"
	case errors.Is(err, ErrIngestSourceMissing):
		return "FILE_MISSING", "源文件不存在"
	case errors.Is(err, ErrIngestSourceNotRegular):
		return "INVALID_PARAM", "源必须是普通文件"
	case errors.Is(err, ErrIngestTargetExists), errors.Is(err, filing.ErrMoveTargetExists):
		return "CONFLICT", "目标已存在且内容不同"
	case errors.Is(err, ErrTargetEscape):
		return "PATH_ESCAPE", "目标路径不合法"
	case errors.Is(err, filing.ErrSourceBusy):
		return "SOURCE_BUSY", "源文件正在写入中或尚未释放，请等待下载完成后重试"
	case errors.Is(err, filing.ErrVideoProbeTimeout):
		return "VIDEO_PROBE_TIMEOUT", "视频容器探测超时（磁盘或系统繁忙，文件本身未必损坏，请稍后重试，勿删除或重新下载）"
	case errors.Is(err, filing.ErrIncompleteMedia):
		var inc *filing.IncompleteMediaError
		if errors.As(err, &inc) && inc.Reason != "" {
			return "INCOMPLETE_MEDIA", fmt.Sprintf("媒体文件不完整或已截断：%s；请等待下载完成后重试", inc.Reason)
		}
		return "INCOMPLETE_MEDIA", "媒体文件不完整或已截断；请等待下载完成后重试"
	case errors.Is(err, filing.ErrUploadExtension):
		return "INVALID_EXTENSION", "扩展名不在白名单"
	case errors.Is(err, filing.ErrUploadMimeMismatch):
		return "MIME_MISMATCH", "文件内容与扩展名不符"
	case errors.Is(err, filing.ErrUploadFilename):
		return "INVALID_FILENAME", "文件名不合法"
	case errors.Is(err, ErrInvalidDuplicatePolicy):
		return "INVALID_PARAM", "duplicatePolicy 不合法"
	}
	var failure *Failure
	if errors.As(err, &failure) {
		switch failure.Kind {
		case InvalidDirectory, InvalidIngestMetadata, UnsupportedLibraryKind:
			return "INVALID_PARAM", failure.Op
		case StorageUnavailable:
			return "STORAGE_UNAVAILABLE", "存储目录不可用或剩余空间不足"
		}
	}
	return "INTERNAL", "内部错误"
}
