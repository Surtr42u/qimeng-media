package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	// DuplicateIgnoreScopeExact 表示同指纹重复（SHA-256）维度的成对忽略。
	DuplicateIgnoreScopeExact = "exact"
	// DuplicateIgnoreScopeSimilar 表示视觉相似候选（dHash/pHash）维度的成对忽略。
	DuplicateIgnoreScopeSimilar = "similar"
)

// DuplicateIgnorePair 表示规范有序的资产 ID 对（始终满足 AssetIDA < AssetIDB）。
type DuplicateIgnorePair struct {
	AssetIDA string
	AssetIDB string
}

// NormalizeDuplicateIgnorePair 规范化一对资产 ID 为有序对 (min, max)；空串或同资产返回 false。
func NormalizeDuplicateIgnorePair(a, b string) (DuplicateIgnorePair, bool) {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" || a == b {
		return DuplicateIgnorePair{}, false
	}
	if a > b {
		return DuplicateIgnorePair{AssetIDA: b, AssetIDB: a}, true
	}
	return DuplicateIgnorePair{AssetIDA: a, AssetIDB: b}, true
}

// DuplicateIgnoreUpsertRow 是写入或刷新 duplicate_ignores 的单条记录。
type DuplicateIgnoreUpsertRow struct {
	AssetIDA        string
	AssetIDB        string
	Scope           string
	ContentVersionA int64
	ContentVersionB int64
	CreatedAt       string
}

// DuplicateIgnoreListFilter 控制已忽略成对记录的只读分页查询。
type DuplicateIgnoreListFilter struct {
	Scope  string
	Limit  int
	Offset int
}

// DuplicateIgnoreAssetRow 是忽略记录单侧资产及其所属库元数据。
type DuplicateIgnoreAssetRow struct {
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

// DuplicateIgnoreRecord 是当前仍有效的单条成对忽略记录。
type DuplicateIgnoreRecord struct {
	Scope     string
	CreatedAt string
	AssetA    DuplicateIgnoreAssetRow
	AssetB    DuplicateIgnoreAssetRow
}

// DuplicateIgnoreListPage 是有效忽略记录的分页响应。
type DuplicateIgnoreListPage struct {
	Total int
	Items []DuplicateIgnoreRecord
}

// ExactDuplicateCandidateRow 是同指纹重复成员的窄查询行，供应用成对忽略过滤与精准分页前重算汇总使用。
type ExactDuplicateCandidateRow struct {
	ContentSHA256 string
	AssetID       string
	LibraryID     string
	LibraryKind   string
	SizeBytes     int64
}

// UpsertDuplicateIgnores 批量幂等写入或刷新规范有序资产对忽略记录（调用方可传入事务句柄）。
func UpsertDuplicateIgnores(ctx context.Context, exec SQLExecutor, rows []DuplicateIgnoreUpsertRow) (int, error) {
	if exec == nil {
		return 0, errors.New("store: UpsertDuplicateIgnores 需要非空数据库连接")
	}
	if len(rows) == 0 {
		return 0, nil
	}
	const query = `
INSERT INTO duplicate_ignores (
    asset_id_a, asset_id_b, scope, content_version_a, content_version_b, created_at
) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(asset_id_a, asset_id_b, scope) DO UPDATE SET
    content_version_a = excluded.content_version_a,
    content_version_b = excluded.content_version_b,
    created_at        = excluded.created_at`

	written := 0
	for _, r := range rows {
		a, b := strings.TrimSpace(r.AssetIDA), strings.TrimSpace(r.AssetIDB)
		verA, verB := r.ContentVersionA, r.ContentVersionB
		if a == "" || b == "" || a == b {
			return written, errors.New("store: 忽略记录资产对必须为两个不同的非空资产 ID")
		}
		if a > b {
			a, b = b, a
			verA, verB = verB, verA
		}
		if _, err := exec.ExecContext(ctx, query, a, b, r.Scope, verA, verB, r.CreatedAt); err != nil {
			return written, fmt.Errorf("store: 写入重复忽略记录: %w", err)
		}
		written++
	}
	return written, nil
}

// DeleteDuplicateIgnore 删除指定作用域下的规范有序资产对忽略记录（幂等）。
func DeleteDuplicateIgnore(ctx context.Context, exec SQLExecutor, scope, assetIDA, assetIDB string) (int64, error) {
	if exec == nil {
		return 0, errors.New("store: DeleteDuplicateIgnore 需要非空数据库连接")
	}
	pair, ok := NormalizeDuplicateIgnorePair(assetIDA, assetIDB)
	if !ok {
		return 0, errors.New("store: 删除忽略记录需要两个不同的非空资产 ID")
	}
	res, err := exec.ExecContext(ctx, `
DELETE FROM duplicate_ignores
WHERE asset_id_a = ? AND asset_id_b = ? AND scope = ?`,
		pair.AssetIDA, pair.AssetIDB, scope,
	)
	if err != nil {
		return 0, fmt.Errorf("store: 删除重复忽略记录: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: 读取删除重复忽略行数: %w", err)
	}
	return affected, nil
}

// ListDuplicateIgnoreAssetsMeta 批量查询启用库内资产当前 content_version，供创建忽略记录核验存在性与锁定版本。
func ListDuplicateIgnoreAssetsMeta(ctx context.Context, exec SQLExecutor, assetIDs []string) (map[string]int64, error) {
	if exec == nil {
		return nil, errors.New("store: ListDuplicateIgnoreAssetsMeta 需要非空数据库连接")
	}
	if len(assetIDs) == 0 {
		return map[string]int64{}, nil
	}
	const chunkSize = 500
	versions := make(map[string]int64, len(assetIDs))
	for start := 0; start < len(assetIDs); start += chunkSize {
		end := min(start+chunkSize, len(assetIDs))
		ph, args := sqlPlaceholders(assetIDs[start:end])
		query := `
SELECT a.asset_id, a.content_version
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.asset_id IN (` + ph + `)`
		rows, err := exec.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("store: 批量查询资产版本号: %w", err)
		}
		for rows.Next() {
			var (
				id  string
				ver int64
			)
			if err := rows.Scan(&id, &ver); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("store: 扫描资产版本号: %w", err)
			}
			versions[id] = ver
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, fmt.Errorf("store: 遍历资产版本号: %w", err)
		}
	}
	return versions, nil
}

// ListActiveDuplicateIgnorePairs 批量加载指定作用域下当前有效的忽略资产对集合
// （两端资产均属启用库且 content_version 均未变化）。
func ListActiveDuplicateIgnorePairs(ctx context.Context, exec SQLExecutor, scope string) (map[DuplicateIgnorePair]struct{}, error) {
	if exec == nil {
		return nil, errors.New("store: ListActiveDuplicateIgnorePairs 需要非空数据库连接")
	}
	rows, err := exec.QueryContext(ctx, `
SELECT di.asset_id_a, di.asset_id_b
FROM duplicate_ignores di
JOIN assets a ON a.asset_id = di.asset_id_a
JOIN libraries la ON la.id = a.library_id
JOIN assets b ON b.asset_id = di.asset_id_b
JOIN libraries lb ON lb.id = b.library_id
WHERE di.scope = ?
  AND la.enabled = 1
  AND lb.enabled = 1
  AND di.content_version_a = a.content_version
  AND di.content_version_b = b.content_version`, scope)
	if err != nil {
		return nil, fmt.Errorf("store: 加载有效重复忽略集合: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make(map[DuplicateIgnorePair]struct{})
	for rows.Next() {
		var pair DuplicateIgnorePair
		if err := rows.Scan(&pair.AssetIDA, &pair.AssetIDB); err != nil {
			return nil, fmt.Errorf("store: 扫描有效重复忽略对: %w", err)
		}
		out[pair] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历有效重复忽略集合: %w", err)
	}
	return out, nil
}

// ListDuplicateIgnores 分页查询当前仍有效的成对忽略记录（自动过滤任一侧 content_version 已失效或所属库已停用的条目）。
func ListDuplicateIgnores(ctx context.Context, exec SQLExecutor, filter DuplicateIgnoreListFilter) (DuplicateIgnoreListPage, error) {
	if exec == nil {
		return DuplicateIgnoreListPage{}, errors.New("store: ListDuplicateIgnores 需要非空数据库连接")
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	whereClause := `
WHERE la.enabled = 1
  AND lb.enabled = 1
  AND di.content_version_a = a.content_version
  AND di.content_version_b = b.content_version`
	var args []any
	if filter.Scope != "" {
		whereClause += ` AND di.scope = ?`
		args = append(args, filter.Scope)
	}

	countSQL := `
SELECT CAST(COUNT(*) AS INTEGER)
FROM duplicate_ignores di
JOIN assets a ON a.asset_id = di.asset_id_a
JOIN libraries la ON la.id = a.library_id
JOIN assets b ON b.asset_id = di.asset_id_b
JOIN libraries lb ON lb.id = b.library_id` + whereClause

	page := DuplicateIgnoreListPage{Items: []DuplicateIgnoreRecord{}}
	if err := exec.QueryRowContext(ctx, countSQL, args...).Scan(&page.Total); err != nil {
		return DuplicateIgnoreListPage{}, fmt.Errorf("store: 统计有效重复忽略总数: %w", err)
	}
	if page.Total == 0 || filter.Offset >= page.Total {
		return page, nil
	}

	pageSQL := `
SELECT di.scope, di.created_at,
       a.asset_id, a.library_id, la.name, la.kind, a.rel_path, a.file_name,
       a.media_type, a.size_bytes, a.mtime, a.content_version,
       b.asset_id, b.library_id, lb.name, lb.kind, b.rel_path, b.file_name,
       b.media_type, b.size_bytes, b.mtime, b.content_version
FROM duplicate_ignores di
JOIN assets a ON a.asset_id = di.asset_id_a
JOIN libraries la ON la.id = a.library_id
JOIN assets b ON b.asset_id = di.asset_id_b
JOIN libraries lb ON lb.id = b.library_id` + whereClause + `
ORDER BY di.created_at DESC, di.asset_id_a ASC, di.asset_id_b ASC, di.scope ASC
LIMIT ? OFFSET ?`
	pageArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)
	rows, err := exec.QueryContext(ctx, pageSQL, pageArgs...)
	if err != nil {
		return DuplicateIgnoreListPage{}, fmt.Errorf("store: 分页查询有效重复忽略列表: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]DuplicateIgnoreRecord, 0, filter.Limit)
	for rows.Next() {
		var rec DuplicateIgnoreRecord
		if err := rows.Scan(
			&rec.Scope, &rec.CreatedAt,
			&rec.AssetA.AssetID, &rec.AssetA.LibraryID, &rec.AssetA.LibraryName, &rec.AssetA.LibraryKind,
			&rec.AssetA.RelPath, &rec.AssetA.FileName, &rec.AssetA.MediaType, &rec.AssetA.SizeBytes,
			&rec.AssetA.Mtime, &rec.AssetA.ContentVersion,
			&rec.AssetB.AssetID, &rec.AssetB.LibraryID, &rec.AssetB.LibraryName, &rec.AssetB.LibraryKind,
			&rec.AssetB.RelPath, &rec.AssetB.FileName, &rec.AssetB.MediaType, &rec.AssetB.SizeBytes,
			&rec.AssetB.Mtime, &rec.AssetB.ContentVersion,
		); err != nil {
			return DuplicateIgnoreListPage{}, fmt.Errorf("store: 扫描有效重复忽略记录: %w", err)
		}
		items = append(items, rec)
	}
	if err := rows.Err(); err != nil {
		return DuplicateIgnoreListPage{}, fmt.Errorf("store: 遍历有效重复忽略列表: %w", err)
	}
	page.Items = items
	return page, nil
}

// ListAllExactDuplicateCandidates 查询启用库内所有命中同指纹（COUNT>=2）的窄成员列表，
// 供存在有效 exact 忽略对时精确剪枝、重算可释放字节数并分页后再按页回填详情。
func ListAllExactDuplicateCandidates(ctx context.Context, exec SQLExecutor) ([]ExactDuplicateCandidateRow, error) {
	if exec == nil {
		return nil, errors.New("store: ListAllExactDuplicateCandidates 需要非空数据库连接")
	}
	rows, err := exec.QueryContext(ctx, `
SELECT a.content_sha256, a.asset_id, a.library_id, l.kind, a.size_bytes
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.content_sha256 IS NOT NULL
  AND a.content_sha256 <> ''
  AND a.content_sha256 IN (
      SELECT a2.content_sha256
      FROM assets a2
      JOIN libraries l2 ON l2.id = a2.library_id
      WHERE l2.enabled = 1
        AND a2.content_sha256 IS NOT NULL
        AND a2.content_sha256 <> ''
      GROUP BY a2.content_sha256
      HAVING COUNT(*) >= 2
  )
ORDER BY a.content_sha256 ASC, a.created_at ASC, a.asset_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: 查询同指纹重复候选成员: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []ExactDuplicateCandidateRow
	for rows.Next() {
		var row ExactDuplicateCandidateRow
		if err := rows.Scan(&row.ContentSHA256, &row.AssetID, &row.LibraryID, &row.LibraryKind, &row.SizeBytes); err != nil {
			return nil, fmt.Errorf("store: 扫描同指纹重复候选成员: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历同指纹重复候选成员: %w", err)
	}
	return out, nil
}
