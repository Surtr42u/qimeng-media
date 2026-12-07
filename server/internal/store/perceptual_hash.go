package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// PerceptualHashBackfillRow 是感知哈希后台补算游标分页返回的单条启用库资产快照。
type PerceptualHashBackfillRow struct {
	AssetID      string
	LibraryID    string
	SizeBytes    int64
	Mtime        string
	UpdatedAt    string
	ThumbRelPath string
	AlgoVersion  string
}

// PerceptualHashUpsertParams 是条件写入 asset_perceptual_hashes 的匹配与结果参数。
type PerceptualHashUpsertParams struct {
	AssetID      string
	LibraryID    string
	SizeBytes    int64
	Mtime        string
	UpdatedAt    string
	ThumbRelPath string
	DHash64      int64
	PHash64      int64
	AlgoVersion  string
	ComputedAt   string
}

// PerceptualHashRecord 对应 asset_perceptual_hashes 单条记录（测试与只读核查用）。
type PerceptualHashRecord struct {
	AssetID      string
	ThumbRelPath string
	DHash64      int64
	PHash64      int64
	AlgoVersion  string
	ComputedAt   string
}

// SimilarHashCandidateFilter 控制视觉相似聚类候选的只读加载条件。
type SimilarHashCandidateFilter struct {
	AlgoVersion string
	MediaType   string
	Limit       int
}

// SimilarHashCandidateRow 是视觉相似聚类阶段的窄候选行，仅取聚类与锚点筛选所需字段。
type SimilarHashCandidateRow struct {
	AssetID       string
	LibraryID     string
	LibraryKind   string
	MediaType     string
	Width         sql.NullInt64
	Height        sql.NullInt64
	SizeBytes     int64
	Mtime         string
	ContentSHA256 string
	ThumbRelPath  string
	DHash64       int64
	PHash64       int64
}

// ListPerceptualHashBackfillPage 按 asset_id 游标分页枚举启用库资产及其已有感知哈希元信息。
func ListPerceptualHashBackfillPage(ctx context.Context, exec SQLExecutor, afterID string, pageSize int) ([]PerceptualHashBackfillRow, error) {
	if exec == nil {
		return nil, errors.New("store: ListPerceptualHashBackfillPage 需要非空数据库连接")
	}
	if pageSize <= 0 {
		return nil, errors.New("store: pageSize 须大于 0")
	}
	rows, err := exec.QueryContext(ctx, `
SELECT a.asset_id, a.library_id, a.size_bytes, a.mtime, a.updated_at,
       COALESCE(p.thumb_rel_path, ''), COALESCE(p.algo_version, '')
FROM assets a
JOIN libraries l ON l.id = a.library_id
LEFT JOIN asset_perceptual_hashes p ON p.asset_id = a.asset_id
WHERE l.enabled = 1
  AND a.asset_id > ?
ORDER BY a.asset_id ASC
LIMIT ?`, afterID, pageSize)
	if err != nil {
		return nil, fmt.Errorf("store: 查询感知哈希补算分页: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]PerceptualHashBackfillRow, 0, pageSize)
	for rows.Next() {
		var item PerceptualHashBackfillRow
		if err := rows.Scan(
			&item.AssetID, &item.LibraryID, &item.SizeBytes, &item.Mtime, &item.UpdatedAt,
			&item.ThumbRelPath, &item.AlgoVersion,
		); err != nil {
			return nil, fmt.Errorf("store: 扫描感知哈希补算行: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历感知哈希补算分页: %w", err)
	}
	return out, nil
}

// UpsertAssetPerceptualHashIfMatch 在启用库与资产 size_bytes/mtime/updated_at 未漂移时
// 原子写入或刷新感知哈希记录；返回影响行数（0 表示资产已删、库已停用或元数据已变化）。
func UpsertAssetPerceptualHashIfMatch(ctx context.Context, exec SQLExecutor, p PerceptualHashUpsertParams) (int64, error) {
	if exec == nil {
		return 0, errors.New("store: UpsertAssetPerceptualHashIfMatch 需要非空数据库连接")
	}
	res, err := exec.ExecContext(ctx, `
INSERT INTO asset_perceptual_hashes (
    asset_id, thumb_rel_path, dhash64, phash64, algo_version, computed_at
)
SELECT a.asset_id, ?, ?, ?, ?, ?
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE a.asset_id = ?
  AND a.library_id = ?
  AND l.enabled = 1
  AND a.size_bytes = ?
  AND a.mtime = ?
  AND a.updated_at = ?
ON CONFLICT(asset_id) DO UPDATE SET
    thumb_rel_path = excluded.thumb_rel_path,
    dhash64        = excluded.dhash64,
    phash64        = excluded.phash64,
    algo_version   = excluded.algo_version,
    computed_at    = excluded.computed_at`,
		p.ThumbRelPath, p.DHash64, p.PHash64, p.AlgoVersion, p.ComputedAt,
		p.AssetID, p.LibraryID, p.SizeBytes, p.Mtime, p.UpdatedAt,
	)
	if err != nil {
		return 0, fmt.Errorf("store: 条件写入感知哈希: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: 读取感知哈希写入行数: %w", err)
	}
	return affected, nil
}

// GetAssetPerceptualHash 按 asset_id 读取单条感知哈希记录。
func GetAssetPerceptualHash(ctx context.Context, exec SQLExecutor, assetID string) (PerceptualHashRecord, bool, error) {
	if exec == nil {
		return PerceptualHashRecord{}, false, errors.New("store: GetAssetPerceptualHash 需要非空数据库连接")
	}
	var rec PerceptualHashRecord
	err := exec.QueryRowContext(ctx, `
SELECT asset_id, thumb_rel_path, dhash64, phash64, algo_version, computed_at
FROM asset_perceptual_hashes
WHERE asset_id = ?`, assetID).Scan(
		&rec.AssetID, &rec.ThumbRelPath, &rec.DHash64, &rec.PHash64, &rec.AlgoVersion, &rec.ComputedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return PerceptualHashRecord{}, false, nil
	}
	if err != nil {
		return PerceptualHashRecord{}, false, fmt.Errorf("store: 读取感知哈希记录: %w", err)
	}
	return rec, true, nil
}

// ListSimilarHashCandidates 按 asset_id 升序有界加载启用库中已算完指定算法版本感知哈希的候选。
func ListSimilarHashCandidates(ctx context.Context, exec SQLExecutor, filter SimilarHashCandidateFilter) ([]SimilarHashCandidateRow, error) {
	if exec == nil {
		return nil, errors.New("store: ListSimilarHashCandidates 需要非空数据库连接")
	}
	if filter.Limit <= 0 {
		return nil, errors.New("store: Limit 须大于 0")
	}
	var (
		sb   strings.Builder
		args []any
	)
	sb.WriteString(`
SELECT a.asset_id, a.library_id, l.kind, a.media_type,
       a.width, a.height, a.size_bytes, a.mtime, a.content_sha256,
       p.thumb_rel_path, p.dhash64, p.phash64
FROM asset_perceptual_hashes p
JOIN assets a ON a.asset_id = p.asset_id
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND p.algo_version = ?`)
	args = append(args, filter.AlgoVersion)
	if filter.MediaType != "" {
		sb.WriteString(` AND a.media_type = ?`)
		args = append(args, filter.MediaType)
	}
	sb.WriteString(` ORDER BY a.asset_id ASC LIMIT ?`)
	args = append(args, filter.Limit)

	rows, err := exec.QueryContext(ctx, sb.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("store: 查询视觉相似候选: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]SimilarHashCandidateRow, 0, min(filter.Limit, 1024))
	for rows.Next() {
		var (
			item SimilarHashCandidateRow
			sha  sql.NullString
		)
		if err := rows.Scan(
			&item.AssetID, &item.LibraryID, &item.LibraryKind, &item.MediaType,
			&item.Width, &item.Height, &item.SizeBytes, &item.Mtime, &sha,
			&item.ThumbRelPath, &item.DHash64, &item.PHash64,
		); err != nil {
			return nil, fmt.Errorf("store: 扫描视觉相似候选: %w", err)
		}
		item.ContentSHA256 = sha.String
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历视觉相似候选: %w", err)
	}
	return out, nil
}

// ListDuplicateItemsByIDs 按资产 ID 集合批量回填启用库资产详情与关联/统计汇总（零 N+1），
// 供视觉相似聚类分页后仅为命中页成员装配展示字段。
func ListDuplicateItemsByIDs(ctx context.Context, exec SQLExecutor, assetIDs []string) (map[string]DuplicateItemRow, error) {
	if exec == nil {
		return nil, errors.New("store: ListDuplicateItemsByIDs 需要非空数据库连接")
	}
	if len(assetIDs) == 0 {
		return map[string]DuplicateItemRow{}, nil
	}
	// SQLite 参数上限保护：按 500 条分批查询，确保大页不触发 SQLITE_MAX_VARIABLE_NUMBER。
	const chunkSize = 500
	items := make([]DuplicateItemRow, 0, len(assetIDs))
	for start := 0; start < len(assetIDs); start += chunkSize {
		end := min(start+chunkSize, len(assetIDs))
		chunk, err := listDuplicateItemsChunk(ctx, exec, assetIDs[start:end])
		if err != nil {
			return nil, err
		}
		if err := hydrateDuplicateItemStats(ctx, exec, chunk); err != nil {
			return nil, err
		}
		items = append(items, chunk...)
	}
	byID := make(map[string]DuplicateItemRow, len(items))
	for _, it := range items {
		byID[it.AssetID] = it
	}
	return byID, nil
}

func listDuplicateItemsChunk(ctx context.Context, exec SQLExecutor, assetIDs []string) ([]DuplicateItemRow, error) {
	ph, args := sqlPlaceholders(assetIDs)
	query := `
SELECT a.asset_id, a.library_id, l.name, l.kind, l.root_path, a.rel_path, a.file_name,
       a.media_type, a.width, a.height, a.size_bytes, a.mtime, a.content_sha256, a.content_version
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.asset_id IN (` + ph + `)
ORDER BY a.asset_id ASC`
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: 按 ID 批量查询资产详情: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]DuplicateItemRow, 0, len(assetIDs))
	for rows.Next() {
		var (
			item DuplicateItemRow
			sha  sql.NullString
		)
		if err := rows.Scan(
			&item.AssetID, &item.LibraryID, &item.LibraryName, &item.LibraryKind, &item.RootPath,
			&item.RelPath, &item.FileName, &item.MediaType, &item.Width, &item.Height,
			&item.SizeBytes, &item.Mtime, &sha, &item.ContentVersion,
		); err != nil {
			return nil, fmt.Errorf("store: 扫描资产详情行: %w", err)
		}
		item.ContentSHA256 = sha.String
		item.AuthorNames = []string{}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历资产详情行: %w", err)
	}
	return out, nil
}
