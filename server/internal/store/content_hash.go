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

// DuplicateAssetRow 表示命中同内容指纹（size_bytes + content_sha256）的已有启用库资产摘要。
type DuplicateAssetRow struct {
	AssetID       string
	LibraryID     string
	LibraryKind   string
	RelPath       string
	FileName      string
	MediaType     string
	SizeBytes     int64
	ContentSHA256 string
}

// ListDuplicateAssetsByHash 查询启用库中与给定 (size_bytes, content_sha256) 完全一致的已有资产。
func ListDuplicateAssetsByHash(ctx context.Context, exec SQLExecutor, sizeBytes int64, contentSHA256 string) ([]DuplicateAssetRow, error) {
	if exec == nil {
		return nil, errors.New("store: ListDuplicateAssetsByHash 需要非空数据库连接")
	}
	if contentSHA256 == "" {
		return nil, nil
	}
	rows, err := exec.QueryContext(ctx, `
SELECT a.asset_id, a.library_id, l.kind, a.rel_path, a.file_name, a.media_type, a.size_bytes, a.content_sha256
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.size_bytes = ?
  AND a.content_sha256 = ?
ORDER BY a.created_at ASC, a.asset_id ASC`, sizeBytes, contentSHA256)
	if err != nil {
		return nil, fmt.Errorf("store: 按内容指纹查询重复资产: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []DuplicateAssetRow
	for rows.Next() {
		var (
			item DuplicateAssetRow
			hash sql.NullString
		)
		if err := rows.Scan(
			&item.AssetID, &item.LibraryID, &item.LibraryKind, &item.RelPath,
			&item.FileName, &item.MediaType, &item.SizeBytes, &hash,
		); err != nil {
			return nil, fmt.Errorf("store: 扫描重复资产行: %w", err)
		}
		item.ContentSHA256 = hash.String
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历重复资产结果: %w", err)
	}
	return out, nil
}

// UpdateAssetMtime 在按哈希续接搬家身份后同步更新 mtime，确保下次扫描命中 size+mtime 快路径且不清空哈希。
func UpdateAssetMtime(ctx context.Context, exec SQLExecutor, assetID, mtime, updatedAt string) error {
	if exec == nil {
		return errors.New("store: UpdateAssetMtime 需要非空数据库连接")
	}
	if _, err := exec.ExecContext(ctx,
		`UPDATE assets SET mtime = ?, updated_at = ? WHERE asset_id = ?`,
		mtime, updatedAt, assetID,
	); err != nil {
		return fmt.Errorf("store: 更新资产 mtime: %w", err)
	}
	return nil
}

// GetAssetContentMeta 读取资产的 content_sha256 与乐观锁 content_version。
func GetAssetContentMeta(ctx context.Context, exec SQLExecutor, assetID string) (string, bool, int64, error) {
	if exec == nil {
		return "", false, 0, errors.New("store: GetAssetContentMeta 需要非空数据库连接")
	}
	var (
		raw sql.NullString
		ver int64
	)
	err := exec.QueryRowContext(ctx,
		`SELECT content_sha256, content_version FROM assets WHERE asset_id = ?`,
		assetID,
	).Scan(&raw, &ver)
	if err != nil {
		return "", false, 0, err
	}
	return raw.String, raw.Valid && raw.String != "", ver, nil
}

// ReplaceAssetContentParams 是原件无损替换事务的条件更新参数（Phase 4 P4-3c）。
type ReplaceAssetContentParams struct {
	AssetID                string
	ExpectedContentVersion int64
	RelPath                string
	FileName               string
	MediaType              string
	SizeBytes              int64
	Mtime                  string
	DurationMs             sql.NullInt64
	Width                  sql.NullInt64
	Height                 sql.NullInt64
	VideoCodec             sql.NullString
	AudioCodec             sql.NullString
	ContentSHA256          string
	UpdatedAt              string
}

// ReplaceAssetContentIfVersion 在 content_version 匹配时更新原件元数据与哈希并递增版本号；
// 返回影响行数（0 表示并发版本冲突或资产已删除）。
func ReplaceAssetContentIfVersion(ctx context.Context, exec SQLExecutor, p ReplaceAssetContentParams) (int64, error) {
	if exec == nil {
		return 0, errors.New("store: ReplaceAssetContentIfVersion 需要非空数据库连接")
	}
	res, err := exec.ExecContext(ctx, `
UPDATE assets
SET rel_path = ?,
    file_name = ?,
    media_type = ?,
    size_bytes = ?,
    mtime = ?,
    duration_ms = ?,
    width = ?,
    height = ?,
    video_codec = ?,
    audio_codec = ?,
    content_sha256 = ?,
    content_version = content_version + 1,
    updated_at = ?
WHERE asset_id = ?
  AND content_version = ?`,
		p.RelPath, p.FileName, p.MediaType, p.SizeBytes, p.Mtime,
		p.DurationMs, p.Width, p.Height, p.VideoCodec, p.AudioCodec,
		p.ContentSHA256, p.UpdatedAt, p.AssetID, p.ExpectedContentVersion,
	)
	if err != nil {
		return 0, fmt.Errorf("store: 乐观锁更新替换资产: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("store: 读取替换资产影响行数: %w", err)
	}
	return affected, nil
}

// ContentHashCounts 汇总启用媒体库的内容指纹补算计数（Phase 5 P5-3）。
type ContentHashCounts struct {
	TotalAssets   int64
	HashedAssets  int64
	PendingAssets int64
}

// CountContentHashProgress 统计启用库资产总量与已完成 content_sha256 计算的资产数；
// 口径与 ListAssetsMissingContentHashPage 保持一致（仅统计 l.enabled = 1）。
func CountContentHashProgress(ctx context.Context, exec SQLExecutor) (ContentHashCounts, error) {
	if exec == nil {
		return ContentHashCounts{}, errors.New("store: CountContentHashProgress 需要非空数据库连接")
	}
	var out ContentHashCounts
	err := exec.QueryRowContext(ctx, `
SELECT COUNT(*),
       COALESCE(SUM(CASE WHEN a.content_sha256 IS NOT NULL AND a.content_sha256 <> '' THEN 1 ELSE 0 END), 0)
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1`).Scan(&out.TotalAssets, &out.HashedAssets)
	if err != nil {
		return ContentHashCounts{}, fmt.Errorf("store: 统计内容指纹补算进度: %w", err)
	}
	out.PendingAssets = out.TotalAssets - out.HashedAssets
	if out.PendingAssets < 0 {
		out.PendingAssets = 0
	}
	return out, nil
}
