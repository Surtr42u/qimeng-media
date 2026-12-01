package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// SQLExecutor 兼容 *sql.DB 与 *sql.Tx 的最小 SQL 执行接口，便于在单写事务或独立连接中复用仓储方法。
type SQLExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ContentHashCandidate 是后台 SHA-256 补算分页返回的单条资产快照。
type ContentHashCandidate struct {
	AssetID   string
	LibraryID string
	RootPath  string
	RelPath   string
	SizeBytes int64
	Mtime     string
	UpdatedAt string
}

// ContentHashUpdateParams 是条件写回 content_sha256 的匹配参数。
type ContentHashUpdateParams struct {
	AssetID       string
	LibraryID     string
	RootPath      string
	RelPath       string
	SizeBytes     int64
	Mtime         string
	UpdatedAt     string
	ContentSHA256 string
}

// SetAssetContentSHA256 写入已计算出的内容 SHA-256（64 位小写 hex）。
func SetAssetContentSHA256(ctx context.Context, exec SQLExecutor, assetID, contentSHA256 string) error {
	if exec == nil {
		return errors.New("store: SetAssetContentSHA256 需要非空数据库连接")
	}
	if _, err := exec.ExecContext(ctx,
		`UPDATE assets SET content_sha256 = ? WHERE asset_id = ?`,
		contentSHA256, assetID,
	); err != nil {
		return fmt.Errorf("store: 写入 content_sha256: %w", err)
	}
	return nil
}

// ClearAssetContentSHA256 将资产内容哈希置为 NULL，触发后续后台补算。
func ClearAssetContentSHA256(ctx context.Context, exec SQLExecutor, assetID string) error {
	if exec == nil {
		return errors.New("store: ClearAssetContentSHA256 需要非空数据库连接")
	}
	if _, err := exec.ExecContext(ctx,
		`UPDATE assets SET content_sha256 = NULL WHERE asset_id = ?`,
		assetID,
	); err != nil {
		return fmt.Errorf("store: 清空 content_sha256: %w", err)
	}
	return nil
}

// GetAssetContentSHA256 读取资产当前的 content_sha256；返回 (hash, valid, err)。
func GetAssetContentSHA256(ctx context.Context, exec SQLExecutor, assetID string) (string, bool, error) {
	if exec == nil {
		return "", false, errors.New("store: GetAssetContentSHA256 需要非空数据库连接")
	}
	var raw sql.NullString
	err := exec.QueryRowContext(ctx,
		`SELECT content_sha256 FROM assets WHERE asset_id = ?`,
		assetID,
	).Scan(&raw)
	if err != nil {
		return "", false, err
	}
	return raw.String, raw.Valid && raw.String != "", nil
}

// HasEnabledAssetBySize 检查启用媒体库中是否存在指定字节大小的资产（D-09 同盘快路径预检）。
func HasEnabledAssetBySize(ctx context.Context, exec SQLExecutor, sizeBytes int64) (bool, error) {
	if exec == nil {
		return false, errors.New("store: HasEnabledAssetBySize 需要非空数据库连接")
	}
	var count int
	err := exec.QueryRowContext(ctx, `
SELECT CAST(COUNT(*) AS INTEGER) FROM (
    SELECT 1
    FROM assets a
    JOIN libraries l ON l.id = a.library_id
    WHERE l.enabled = 1 AND a.size_bytes = ?
    LIMIT 1
)`, sizeBytes).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("store: 按大小预检资产: %w", err)
	}
	return count > 0, nil
}

// ListAssetsMissingContentHashPage 按 asset_id 游标分页枚举启用库中缺失 content_sha256 的资产。
func ListAssetsMissingContentHashPage(ctx context.Context, exec SQLExecutor, afterID string, pageSize int) ([]ContentHashCandidate, error) {
	if exec == nil {
		return nil, errors.New("store: ListAssetsMissingContentHashPage 需要非空数据库连接")
	}
	if pageSize <= 0 {
		return nil, errors.New("store: pageSize 须大于 0")
	}
	rows, err := exec.QueryContext(ctx, `
SELECT a.asset_id, a.library_id, l.root_path, a.rel_path, a.size_bytes, a.mtime, a.updated_at
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND (a.content_sha256 IS NULL OR a.content_sha256 = '')
  AND a.asset_id > ?
ORDER BY a.asset_id ASC
LIMIT ?`, afterID, pageSize)
	if err != nil {
		return nil, fmt.Errorf("store: 查询缺哈希资产分页: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]ContentHashCandidate, 0, pageSize)
	for rows.Next() {
		var item ContentHashCandidate
		if err := rows.Scan(
			&item.AssetID, &item.LibraryID, &item.RootPath, &item.RelPath,
			&item.SizeBytes, &item.Mtime, &item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: 扫描缺哈希资产行: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历缺哈希资产分页: %w", err)
	}
	return out, nil
}

// UpdateAssetContentSHA256IfMatch 条件写回 content_sha256：仅当启用库根路径、相对路径、
// 大小、mtime、updated_at 均与读盘前快照一致且当前哈希仍为空时才落库，严防覆盖并发修改。
func UpdateAssetContentSHA256IfMatch(ctx context.Context, exec SQLExecutor, p ContentHashUpdateParams) (int64, error) {
	if exec == nil {
		return 0, errors.New("store: UpdateAssetContentSHA256IfMatch 需要非空数据库连接")
	}
	res, err := exec.ExecContext(ctx, `
UPDATE assets
SET content_sha256 = ?
WHERE asset_id = ?
  AND library_id = ?
  AND rel_path = ?
  AND size_bytes = ?
  AND mtime = ?
  AND updated_at = ?
  AND (content_sha256 IS NULL OR content_sha256 = '')
  AND EXISTS (
      SELECT 1 FROM libraries l
      WHERE l.id = assets.library_id
        AND l.enabled = 1
        AND l.root_path = ?
  )`,
		p.ContentSHA256, p.AssetID, p.LibraryID, p.RelPath,
		p.SizeBytes, p.Mtime, p.UpdatedAt, p.RootPath,
	)
	if err != nil {
		return 0, fmt.Errorf("store: 条件写回 content_sha256: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: 读取条件写回影响行数: %w", err)
	}
	return affected, nil
}
