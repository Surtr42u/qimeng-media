package mediawrite

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"qimeng-media/server/internal/store"
)

const (
	// MaxDuplicateIgnorePairsInput 限制单次显式 pairs 创建请求上限。
	MaxDuplicateIgnorePairsInput = 100
	// MinDuplicateIgnoreAssetIDs / MaxDuplicateIgnoreAssetIDs 限制整组展开 assetIds 输入范围（2..50）。
	MinDuplicateIgnoreAssetIDs = 2
	MaxDuplicateIgnoreAssetIDs = 50
	// defaultDuplicateIgnoresLimit / maxDuplicateIgnoresLimit 控制已忽略列表查询分页边界。
	defaultDuplicateIgnoresLimit = 50
	maxDuplicateIgnoresLimit     = 200
)

// DuplicateIgnorePairInput 表示单对资产输入（无序，服务端规范化为 assetIdA < assetIdB）。
type DuplicateIgnorePairInput struct {
	AssetIDA string
	AssetIDB string
}

// CreateDuplicateIgnoresRequest 是批量创建或刷新重复/相似忽略记录的业务请求。
type CreateDuplicateIgnoresRequest struct {
	Scope    string
	AssetIDs []string
	Pairs    []DuplicateIgnorePairInput
}

// CreateDuplicateIgnoresResult 是批量创建或刷新忽略记录的结果摘要。
type CreateDuplicateIgnoresResult struct {
	Scope            string
	CreatedOrUpdated int
}

// DuplicateIgnoreListFilter 控制已忽略成对记录的分页筛选。
type DuplicateIgnoreListFilter struct {
	Scope  string
	Limit  int
	Offset int
}

// DuplicateIgnoreAssetSummary 是已忽略记录单侧资产的业务摘要（不含 HTTP 签名 URL，由 httpapi 补齐）。
type DuplicateIgnoreAssetSummary struct {
	AssetID        string
	LibraryID      string
	LibraryName    string
	LibraryKind    string
	RelPath        string
	FileName       string
	MediaType      string
	SizeBytes      int64
	Mtime          string
	ContentVersion int64
}

// DuplicateIgnoreItem 是单条有效的成对忽略记录。
type DuplicateIgnoreItem struct {
	Scope     string
	CreatedAt string
	AssetA    DuplicateIgnoreAssetSummary
	AssetB    DuplicateIgnoreAssetSummary
}

// DuplicateIgnoreListResult 是有效忽略记录分页列表。
type DuplicateIgnoreListResult struct {
	Total int
	Items []DuplicateIgnoreItem
}

func isValidDuplicateIgnoreScope(scope string) bool {
	return scope == store.DuplicateIgnoreScopeExact || scope == store.DuplicateIgnoreScopeSimilar
}

// CreateDuplicateIgnores 将 pairs（≤100）或 assetIds（2..50 展开为全部有序对）核验存在性并锁定当前
// content_version 后在单事务内幂等写入 duplicate_ignores；绝不修改或删除任何真实资产。
func (s *Service) CreateDuplicateIgnores(ctx context.Context, req CreateDuplicateIgnoresRequest) (CreateDuplicateIgnoresResult, error) {
	scope := strings.TrimSpace(req.Scope)
	if !isValidDuplicateIgnoreScope(scope) {
		return CreateDuplicateIgnoresResult{}, fail(InvalidMergeInput, "scope 仅支持 exact 或 similar", nil)
	}
	pairs, uniqueIDs, err := expandAndValidateIgnorePairs(req.AssetIDs, req.Pairs)
	if err != nil {
		return CreateDuplicateIgnoresResult{}, err
	}

	versions, err := store.ListDuplicateIgnoreAssetsMeta(ctx, s.conn, uniqueIDs)
	if err != nil {
		return CreateDuplicateIgnoresResult{}, fail(InternalFailure, "校验忽略资产存在性", err)
	}
	for _, id := range uniqueIDs {
		if _, ok := versions[id]; !ok {
			return CreateDuplicateIgnoresResult{}, fail(AssetMissing, "部分资产不存在或所属媒体库未启用", nil)
		}
	}

	nowStr := store.FormatTimestamp(s.now())
	rows := make([]store.DuplicateIgnoreUpsertRow, 0, len(pairs))
	for _, p := range pairs {
		rows = append(rows, store.DuplicateIgnoreUpsertRow{
			AssetIDA:        p.AssetIDA,
			AssetIDB:        p.AssetIDB,
			Scope:           scope,
			ContentVersionA: versions[p.AssetIDA],
			ContentVersionB: versions[p.AssetIDB],
			CreatedAt:       nowStr,
		})
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return CreateDuplicateIgnoresResult{}, fail(InternalFailure, "开启重复忽略写入事务", err)
	}
	defer s.rollback(tx, "写入重复忽略记录")

	written, err := store.UpsertDuplicateIgnores(ctx, tx, rows)
	if err != nil {
		return CreateDuplicateIgnoresResult{}, fail(InternalFailure, "写入重复忽略记录", err)
	}
	if err := tx.Commit(); err != nil {
		return CreateDuplicateIgnoresResult{}, fail(InternalFailure, "提交重复忽略事务", err)
	}
	return CreateDuplicateIgnoresResult{
		Scope:            scope,
		CreatedOrUpdated: written,
	}, nil
}

// DeleteDuplicateIgnore 按作用域与任意顺序的一对资产 ID 幂等撤销忽略记录。
func (s *Service) DeleteDuplicateIgnore(ctx context.Context, scope, assetIDA, assetIDB string) error {
	scope = strings.TrimSpace(scope)
	if !isValidDuplicateIgnoreScope(scope) {
		return fail(InvalidMergeInput, "scope 仅支持 exact 或 similar", nil)
	}
	if _, ok := store.NormalizeDuplicateIgnorePair(assetIDA, assetIDB); !ok {
		return fail(InvalidMergeInput, "assetIdA 与 assetIdB 须为两个不同的非空资产 ID", nil)
	}
	if _, err := store.DeleteDuplicateIgnore(ctx, s.conn, scope, assetIDA, assetIDB); err != nil {
		return fail(InternalFailure, "删除重复忽略记录", err)
	}
	return nil
}

// ListDuplicateIgnores 分页查询当前仍有效的成对忽略记录（已自动过滤 content_version 变化或停用库条目）。
func (s *Service) ListDuplicateIgnores(ctx context.Context, filter DuplicateIgnoreListFilter) (DuplicateIgnoreListResult, error) {
	scope := strings.TrimSpace(filter.Scope)
	if scope != "" && !isValidDuplicateIgnoreScope(scope) {
		return DuplicateIgnoreListResult{}, fail(InvalidMergeInput, "scope 仅支持 exact 或 similar", nil)
	}
	limit := filter.Limit
	if limit == 0 {
		limit = defaultDuplicateIgnoresLimit
	}
	if limit < 1 || limit > maxDuplicateIgnoresLimit {
		return DuplicateIgnoreListResult{}, fail(InvalidMergeInput, "limit 须在 1–200 之间", nil)
	}
	if filter.Offset < 0 {
		return DuplicateIgnoreListResult{}, fail(InvalidMergeInput, "offset 不能为负", nil)
	}

	page, err := store.ListDuplicateIgnores(ctx, s.conn, store.DuplicateIgnoreListFilter{
		Scope:  scope,
		Limit:  limit,
		Offset: filter.Offset,
	})
	if err != nil {
		return DuplicateIgnoreListResult{}, fail(InternalFailure, "查询有效重复忽略列表", err)
	}
	items := make([]DuplicateIgnoreItem, 0, len(page.Items))
	for _, rec := range page.Items {
		items = append(items, DuplicateIgnoreItem{
			Scope:     rec.Scope,
			CreatedAt: rec.CreatedAt,
			AssetA:    duplicateIgnoreAssetSummaryFromStore(rec.AssetA),
			AssetB:    duplicateIgnoreAssetSummaryFromStore(rec.AssetB),
		})
	}
	return DuplicateIgnoreListResult{
		Total: page.Total,
		Items: items,
	}, nil
}

func duplicateIgnoreAssetSummaryFromStore(src store.DuplicateIgnoreAssetRow) DuplicateIgnoreAssetSummary {
	return DuplicateIgnoreAssetSummary{
		AssetID:        src.AssetID,
		LibraryID:      src.LibraryID,
		LibraryName:    src.LibraryName,
		LibraryKind:    src.LibraryKind,
		RelPath:        src.RelPath,
		FileName:       src.FileName,
		MediaType:      src.MediaType,
		SizeBytes:      src.SizeBytes,
		Mtime:          src.Mtime,
		ContentVersion: src.ContentVersion,
	}
}

func expandAndValidateIgnorePairs(rawAssetIDs []string, rawPairs []DuplicateIgnorePairInput) ([]store.DuplicateIgnorePair, []string, error) {
	if len(rawAssetIDs) == 0 && len(rawPairs) == 0 {
		return nil, nil, fail(InvalidMergeInput, "assetIds 与 pairs 至少提供一个", nil)
	}
	if len(rawPairs) > MaxDuplicateIgnorePairsInput {
		return nil, nil, fail(InvalidMergeInput, fmt.Sprintf("pairs 单次最多 %d 对", MaxDuplicateIgnorePairsInput), nil)
	}

	pairSet := make(map[store.DuplicateIgnorePair]struct{})
	if len(rawAssetIDs) > 0 {
		dedupIDs := make([]string, 0, len(rawAssetIDs))
		seenID := make(map[string]struct{}, len(rawAssetIDs))
		for _, raw := range rawAssetIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				return nil, nil, fail(InvalidMergeInput, "assetIds 不能包含空字符串", nil)
			}
			if _, ok := seenID[id]; ok {
				continue
			}
			seenID[id] = struct{}{}
			dedupIDs = append(dedupIDs, id)
		}
		if len(dedupIDs) < MinDuplicateIgnoreAssetIDs || len(dedupIDs) > MaxDuplicateIgnoreAssetIDs {
			return nil, nil, fail(InvalidMergeInput, fmt.Sprintf("assetIds 去重后数量须在 %d–%d 之间", MinDuplicateIgnoreAssetIDs, MaxDuplicateIgnoreAssetIDs), nil)
		}
		for i := 0; i < len(dedupIDs); i++ {
			for j := i + 1; j < len(dedupIDs); j++ {
				if pair, ok := store.NormalizeDuplicateIgnorePair(dedupIDs[i], dedupIDs[j]); ok {
					pairSet[pair] = struct{}{}
				}
			}
		}
	}

	for _, p := range rawPairs {
		pair, ok := store.NormalizeDuplicateIgnorePair(p.AssetIDA, p.AssetIDB)
		if !ok {
			return nil, nil, fail(InvalidMergeInput, "pairs 每项须包含两个不同的非空资产 ID", nil)
		}
		pairSet[pair] = struct{}{}
	}
	if len(pairSet) == 0 {
		return nil, nil, fail(InvalidMergeInput, "未产生任何有效资产对", nil)
	}

	pairs := make([]store.DuplicateIgnorePair, 0, len(pairSet))
	idSet := make(map[string]struct{}, len(pairSet)*2)
	for pair := range pairSet {
		pairs = append(pairs, pair)
		idSet[pair.AssetIDA] = struct{}{}
		idSet[pair.AssetIDB] = struct{}{}
	}
	slices.SortFunc(pairs, func(a, b store.DuplicateIgnorePair) int {
		if c := cmp.Compare(a.AssetIDA, b.AssetIDA); c != 0 {
			return c
		}
		return cmp.Compare(a.AssetIDB, b.AssetIDB)
	})
	uniqueIDs := make([]string, 0, len(idSet))
	for id := range idSet {
		uniqueIDs = append(uniqueIDs, id)
	}
	slices.Sort(uniqueIDs)
	return pairs, uniqueIDs, nil
}

// isPairIgnoredInSet 按规范有序对查询忽略集合（空集合 O(1) 返回 false）。
func isPairIgnoredInSet(ignored map[store.DuplicateIgnorePair]struct{}, assetIDA, assetIDB string) bool {
	if len(ignored) == 0 {
		return false
	}
	pair, ok := store.NormalizeDuplicateIgnorePair(assetIDA, assetIDB)
	if !ok {
		return false
	}
	_, exists := ignored[pair]
	return exists
}

type prunedExactDuplicateGroup struct {
	contentSHA256    string
	sizeBytes        int64
	reclaimableBytes int64
	assetIDs         []string
}

// pruneExactDuplicateGroup 对同一 content_sha256 下的资产按有效忽略集合剪枝：
// 仅保留参与至少一条未忽略边的资产；若剩余 <2 项或不符合 libraryId/kind 筛选则丢弃该组。
func pruneExactDuplicateGroup(
	sha string,
	members []store.ExactDuplicateCandidateRow,
	ignored map[store.DuplicateIgnorePair]struct{},
	filter DuplicateGroupFilter,
) (prunedExactDuplicateGroup, bool) {
	if len(members) < 2 {
		return prunedExactDuplicateGroup{}, false
	}
	active := make([]bool, len(members))
	activeCount := 0
	for i := 0; i < len(members); i++ {
		for j := i + 1; j < len(members); j++ {
			if isPairIgnoredInSet(ignored, members[i].AssetID, members[j].AssetID) {
				continue
			}
			if !active[i] {
				active[i] = true
				activeCount++
			}
			if !active[j] {
				active[j] = true
				activeCount++
			}
		}
	}
	if activeCount < 2 {
		return prunedExactDuplicateGroup{}, false
	}

	hasLib := filter.LibraryID == ""
	hasKind := filter.Kind == ""
	var maxSize int64
	ids := make([]string, 0, activeCount)
	for i, m := range members {
		if !active[i] {
			continue
		}
		if m.SizeBytes > maxSize {
			maxSize = m.SizeBytes
		}
		if !hasLib && m.LibraryID == filter.LibraryID {
			hasLib = true
		}
		if !hasKind && m.LibraryKind == filter.Kind {
			hasKind = true
		}
		ids = append(ids, m.AssetID)
	}
	if !hasLib || !hasKind {
		return prunedExactDuplicateGroup{}, false
	}
	return prunedExactDuplicateGroup{
		contentSHA256:    sha,
		sizeBytes:        maxSize,
		reclaimableBytes: int64(len(ids)-1) * maxSize,
		assetIDs:         ids,
	}, true
}
