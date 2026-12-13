package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// DuplicateGroupFilter 控制同指纹重复体检分组查询的过滤与有界分页。
type DuplicateGroupFilter struct {
	LibraryID string
	Kind      string
	Limit     int
	Offset    int
}

// DuplicateItemRow 是单个重复组内的一条启用库资产明细及其关联/统计汇总。
type DuplicateItemRow struct {
	AssetID        string
	LibraryID      string
	LibraryName    string
	LibraryKind    string
	RootPath       string
	RelPath        string
	FileName       string
	MediaType      string
	Width          sql.NullInt64
	Height         sql.NullInt64
	SizeBytes      int64
	Mtime          string
	ContentSHA256  string
	ContentVersion int64
	TagCount       int
	AuthorNames    []string
	LikeCount      int
	Favorited      bool
	ViewCount      int
	PlayCount      int
	BrowseSeconds  int64
}

// DuplicateGroupRow 是同一非空 content_sha256 的重复资产分组。
type DuplicateGroupRow struct {
	ContentSHA256    string
	SizeBytes        int64
	ReclaimableBytes int64
	Items            []DuplicateItemRow
}

// DuplicateGroupPage 是分页后的同指纹重复分组列表及汇总统计。
type DuplicateGroupPage struct {
	TotalGroups      int
	ReclaimableBytes int64
	Groups           []DuplicateGroupRow
}

// AssetMergeRecord 对应 asset_merges 不可篡改审计与幂等回执行（migration 0027）。
type AssetMergeRecord struct {
	MergeID            string
	IdempotencyKey     string
	KeepAssetID        string
	MergedAssetIDsJSON string
	ContentSHA256      string
	LibraryKind        string
	ResultJSON         string
	CreatedAt          string
}

// MergeAssetMeta 是合并事务前置与锁内复核读取的资产与所属库核心元数据。
type MergeAssetMeta struct {
	AssetID        string
	LibraryID      string
	LibraryEnabled bool
	LibraryKind    string
	RootPath       string
	RelPath        string
	FileName       string
	MediaType      string
	SizeBytes      int64
	ContentSHA256  string
}

// ListDuplicateGroups 分页查询启用库中非空 content_sha256 重复资产分组（每组 ≥ 2 条），
// 按可释放空间降序排列，并批量回填标签/作者/点赞/收藏/事件计数（零 N+1）。
func ListDuplicateGroups(ctx context.Context, exec SQLExecutor, filter DuplicateGroupFilter) (DuplicateGroupPage, error) {
	if exec == nil {
		return DuplicateGroupPage{}, errors.New("store: ListDuplicateGroups 需要非空数据库连接")
	}
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	whereClause, args := buildDuplicateGroupHaving(filter)
	var page DuplicateGroupPage
	summarySQL := `
WITH dup_groups AS (
    SELECT a.content_sha256 AS sha,
           MAX(a.size_bytes) AS size_bytes,
           (COUNT(*) - 1) * MAX(a.size_bytes) AS reclaimable
    FROM assets a
    JOIN libraries l ON l.id = a.library_id
    WHERE l.enabled = 1
      AND a.content_sha256 IS NOT NULL
      AND a.content_sha256 <> ''
    GROUP BY a.content_sha256
    HAVING COUNT(*) >= 2` + whereClause + `
)
SELECT CAST(COUNT(*) AS INTEGER), COALESCE(CAST(SUM(reclaimable) AS INTEGER), 0)
FROM dup_groups`
	if err := exec.QueryRowContext(ctx, summarySQL, args...).Scan(&page.TotalGroups, &page.ReclaimableBytes); err != nil {
		return DuplicateGroupPage{}, fmt.Errorf("store: 统计重复分组总数: %w", err)
	}
	if page.TotalGroups == 0 {
		return page, nil
	}

	pageArgs := append(append([]any{}, args...), filter.Limit, filter.Offset)
	pageSQL := `
SELECT a.content_sha256,
       MAX(a.size_bytes) AS size_bytes,
       (COUNT(*) - 1) * MAX(a.size_bytes) AS reclaimable
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.content_sha256 IS NOT NULL
  AND a.content_sha256 <> ''
GROUP BY a.content_sha256
HAVING COUNT(*) >= 2` + whereClause + `
ORDER BY reclaimable DESC, a.content_sha256 ASC
LIMIT ? OFFSET ?`
	rows, err := exec.QueryContext(ctx, pageSQL, pageArgs...)
	if err != nil {
		return DuplicateGroupPage{}, fmt.Errorf("store: 分页查询重复分组: %w", err)
	}
	defer func() { _ = rows.Close() }()

	groups := make([]DuplicateGroupRow, 0, filter.Limit)
	hashes := make([]string, 0, filter.Limit)
	groupIndex := make(map[string]int, filter.Limit)
	for rows.Next() {
		var g DuplicateGroupRow
		if err := rows.Scan(&g.ContentSHA256, &g.SizeBytes, &g.ReclaimableBytes); err != nil {
			return DuplicateGroupPage{}, fmt.Errorf("store: 扫描重复分组行: %w", err)
		}
		groupIndex[g.ContentSHA256] = len(groups)
		hashes = append(hashes, g.ContentSHA256)
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return DuplicateGroupPage{}, fmt.Errorf("store: 遍历重复分组: %w", err)
	}
	if len(hashes) == 0 {
		return page, nil
	}

	items, err := listDuplicateItemsByHashes(ctx, exec, hashes)
	if err != nil {
		return DuplicateGroupPage{}, err
	}
	if err := hydrateDuplicateItemStats(ctx, exec, items); err != nil {
		return DuplicateGroupPage{}, err
	}
	for _, item := range items {
		if idx, ok := groupIndex[item.ContentSHA256]; ok {
			groups[idx].Items = append(groups[idx].Items, item)
		}
	}
	page.Groups = groups
	return page, nil
}

func buildDuplicateGroupHaving(filter DuplicateGroupFilter) (string, []any) {
	var (
		clauses []string
		args    []any
	)
	if filter.LibraryID != "" {
		clauses = append(clauses, `SUM(CASE WHEN a.library_id = ? THEN 1 ELSE 0 END) > 0`)
		args = append(args, filter.LibraryID)
	}
	if filter.Kind != "" {
		clauses = append(clauses, `SUM(CASE WHEN l.kind = ? THEN 1 ELSE 0 END) > 0`)
		args = append(args, filter.Kind)
	}
	if len(clauses) == 0 {
		return "", nil
	}
	return " AND " + strings.Join(clauses, " AND "), args
}

func listDuplicateItemsByHashes(ctx context.Context, exec SQLExecutor, hashes []string) ([]DuplicateItemRow, error) {
	ph, args := sqlPlaceholders(hashes)
	query := `
SELECT a.asset_id, a.library_id, l.name, l.kind, l.root_path, a.rel_path, a.file_name,
       a.media_type, a.size_bytes, a.mtime, a.content_sha256, a.content_version
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE l.enabled = 1
  AND a.content_sha256 IN (` + ph + `)
ORDER BY a.content_sha256 ASC, a.created_at ASC, a.asset_id ASC`
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: 批量查询重复组成员: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []DuplicateItemRow
	for rows.Next() {
		var (
			item DuplicateItemRow
			sha  sql.NullString
		)
		if err := rows.Scan(
			&item.AssetID, &item.LibraryID, &item.LibraryName, &item.LibraryKind, &item.RootPath,
			&item.RelPath, &item.FileName, &item.MediaType, &item.SizeBytes, &item.Mtime,
			&sha, &item.ContentVersion,
		); err != nil {
			return nil, fmt.Errorf("store: 扫描重复组成员: %w", err)
		}
		item.ContentSHA256 = sha.String
		item.AuthorNames = []string{}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历重复组成员: %w", err)
	}
	return out, nil
}

func hydrateDuplicateItemStats(ctx context.Context, exec SQLExecutor, items []DuplicateItemRow) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, len(items))
	byID := make(map[string]*DuplicateItemRow, len(items))
	for i := range items {
		ids[i] = items[i].AssetID
		byID[items[i].AssetID] = &items[i]
	}
	ph, args := sqlPlaceholders(ids)

	if err := fillCountMap(ctx, exec, `SELECT asset_id, CAST(COUNT(*) AS INTEGER) FROM asset_tags WHERE asset_id IN (`+ph+`) GROUP BY asset_id`, args, func(id string, n int) {
		if it := byID[id]; it != nil {
			it.TagCount = n
		}
	}); err != nil {
		return fmt.Errorf("store: 聚合重复成员标签数: %w", err)
	}
	if err := fillCountMap(ctx, exec, `SELECT asset_id, CAST(COUNT(*) AS INTEGER) FROM likes WHERE asset_id IN (`+ph+`) GROUP BY asset_id`, args, func(id string, n int) {
		if it := byID[id]; it != nil {
			it.LikeCount = n
		}
	}); err != nil {
		return fmt.Errorf("store: 聚合重复成员点赞数: %w", err)
	}
	if err := fillCountMap(ctx, exec, `SELECT asset_id, 1 FROM favorites WHERE asset_id IN (`+ph+`)`, args, func(id string, _ int) {
		if it := byID[id]; it != nil {
			it.Favorited = true
		}
	}); err != nil {
		return fmt.Errorf("store: 查询重复成员收藏态: %w", err)
	}
	if err := fillAuthorNames(ctx, exec, ph, args, byID); err != nil {
		return err
	}
	return fillEventCounts(ctx, exec, ph, args, byID)
}

func fillCountMap(ctx context.Context, exec SQLExecutor, query string, args []any, apply func(string, int)) error {
	rows, err := exec.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id string
			n  int
		)
		if err := rows.Scan(&id, &n); err != nil {
			return err
		}
		apply(id, n)
	}
	return rows.Err()
}

func fillAuthorNames(ctx context.Context, exec SQLExecutor, ph string, args []any, byID map[string]*DuplicateItemRow) error {
	rows, err := exec.QueryContext(ctx, `
SELECT aa.asset_id, au.display_name
FROM asset_authors aa
JOIN authors au ON au.id = aa.author_id
WHERE aa.asset_id IN (`+ph+`)
ORDER BY aa.asset_id ASC, au.display_name ASC`, args...)
	if err != nil {
		return fmt.Errorf("store: 查询重复成员作者: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		if it := byID[id]; it != nil {
			it.AuthorNames = append(it.AuthorNames, name)
		}
	}
	return rows.Err()
}

func fillEventCounts(ctx context.Context, exec SQLExecutor, ph string, args []any, byID map[string]*DuplicateItemRow) error {
	rows, err := exec.QueryContext(ctx, `
SELECT asset_id,
       CAST(SUM(CASE WHEN kind = 'open' THEN 1 ELSE 0 END) AS INTEGER),
       CAST(SUM(CASE WHEN kind = 'play' THEN 1 ELSE 0 END) AS INTEGER),
       CAST(COALESCE(SUM(CASE WHEN kind = 'dwell' THEN COALESCE(seconds, 0) ELSE 0 END), 0) AS INTEGER)
FROM view_events
WHERE asset_id IN (`+ph+`)
GROUP BY asset_id`, args...)
	if err != nil {
		return fmt.Errorf("store: 聚合重复成员事件计数: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			id              string
			views, plays    int
			browseSeconds64 int64
		)
		if err := rows.Scan(&id, &views, &plays, &browseSeconds64); err != nil {
			return err
		}
		if it := byID[id]; it != nil {
			it.ViewCount = views
			it.PlayCount = plays
			it.BrowseSeconds = browseSeconds64
		}
	}
	return rows.Err()
}

// GetMergeAssetMeta 读取待合并资产的库启用态、库类型、路径与内容哈希。
func GetMergeAssetMeta(ctx context.Context, exec SQLExecutor, assetID string) (MergeAssetMeta, error) {
	if exec == nil {
		return MergeAssetMeta{}, errors.New("store: GetMergeAssetMeta 需要非空数据库连接")
	}
	var (
		out     MergeAssetMeta
		enabled int
		sha     sql.NullString
	)
	err := exec.QueryRowContext(ctx, `
SELECT a.asset_id, a.library_id, l.enabled, l.kind, l.root_path,
       a.rel_path, a.file_name, a.media_type, a.size_bytes, a.content_sha256
FROM assets a
JOIN libraries l ON l.id = a.library_id
WHERE a.asset_id = ?`, assetID).Scan(
		&out.AssetID, &out.LibraryID, &enabled, &out.LibraryKind, &out.RootPath,
		&out.RelPath, &out.FileName, &out.MediaType, &out.SizeBytes, &sha,
	)
	if err != nil {
		return MergeAssetMeta{}, err
	}
	out.LibraryEnabled = enabled == 1
	out.ContentSHA256 = sha.String
	return out, nil
}

// GetAssetMergeByIdempotencyKey 按幂等键查询既有合并审计回执。
func GetAssetMergeByIdempotencyKey(ctx context.Context, exec SQLExecutor, key string) (AssetMergeRecord, error) {
	if exec == nil {
		return AssetMergeRecord{}, errors.New("store: GetAssetMergeByIdempotencyKey 需要非空数据库连接")
	}
	var (
		rec    AssetMergeRecord
		rawKey sql.NullString
	)
	err := exec.QueryRowContext(ctx, `
SELECT merge_id, idempotency_key, keep_asset_id, merged_asset_ids_json,
       content_sha256, library_kind, result_json, created_at
FROM asset_merges
WHERE idempotency_key = ?`, key).Scan(
		&rec.MergeID, &rawKey, &rec.KeepAssetID, &rec.MergedAssetIDsJSON,
		&rec.ContentSHA256, &rec.LibraryKind, &rec.ResultJSON, &rec.CreatedAt,
	)
	if err != nil {
		return AssetMergeRecord{}, err
	}
	rec.IdempotencyKey = rawKey.String
	return rec, nil
}

// InsertAssetMerge 持久化不可篡改的同指纹合并审计记录。
func InsertAssetMerge(ctx context.Context, exec SQLExecutor, rec AssetMergeRecord) error {
	if exec == nil {
		return errors.New("store: InsertAssetMerge 需要非空数据库连接")
	}
	_, err := exec.ExecContext(ctx, `
INSERT INTO asset_merges (
    merge_id, idempotency_key, keep_asset_id, merged_asset_ids_json,
    content_sha256, library_kind, result_json, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.MergeID, nullableText(rec.IdempotencyKey), rec.KeepAssetID,
		rec.MergedAssetIDsJSON, rec.ContentSHA256, rec.LibraryKind,
		rec.ResultJSON, rec.CreatedAt,
	)
	return err
}

// MergeViewEventsForAsset 按 ADR-0059 在单写事务内将 dupAssetID 的浏览事件归并至 keepAssetID：
// 先清碰撞 open/play 的 portable_event_identity（0019 无 CASCADE）再删该碰撞行，
// 最后将其余全部事件（含所有 dwell 与 day IS NULL 历史事件）原样改归 keepAssetID。
func MergeViewEventsForAsset(ctx context.Context, exec SQLExecutor, keepAssetID, dupAssetID string) error {
	if exec == nil {
		return errors.New("store: MergeViewEventsForAsset 需要非空事务连接")
	}
	if _, err := exec.ExecContext(ctx, `
DELETE FROM portable_event_identity
WHERE event_id IN (
    SELECT d.id
    FROM view_events d
    WHERE d.asset_id = ?
      AND d.kind IN ('open', 'play')
      AND d.session_id IS NOT NULL
      AND d.day IS NOT NULL
      AND EXISTS (
          SELECT 1 FROM view_events k
          WHERE k.asset_id = ?
            AND k.kind = d.kind
            AND k.session_id = d.session_id
            AND k.day = d.day
      )
)`, dupAssetID, keepAssetID); err != nil {
		return fmt.Errorf("store: 清理碰撞事件便携身份: %w", err)
	}
	if _, err := exec.ExecContext(ctx, `
DELETE FROM view_events
WHERE asset_id = ?
  AND kind IN ('open', 'play')
  AND session_id IS NOT NULL
  AND day IS NOT NULL
  AND EXISTS (
      SELECT 1 FROM view_events k
      WHERE k.asset_id = ?
        AND k.kind = view_events.kind
        AND k.session_id = view_events.session_id
        AND k.day = view_events.day
  )`, dupAssetID, keepAssetID); err != nil {
		return fmt.Errorf("store: 折叠同会话同日重复事件: %w", err)
	}
	if _, err := exec.ExecContext(ctx, `
UPDATE view_events
SET asset_id = ?
WHERE asset_id = ?`, keepAssetID, dupAssetID); err != nil {
		return fmt.Errorf("store: 迁移浏览事件归属: %w", err)
	}
	return nil
}

// MergeAssetAssociations 在单写事务内将 dupAssetID 的全部关联、点赞、收藏、时间轴标签、
// 每日展示计数与播放进度守恒并入 keepAssetID。
func MergeAssetAssociations(ctx context.Context, exec SQLExecutor, keepAssetID, dupAssetID, nowStr string) error {
	if exec == nil {
		return errors.New("store: MergeAssetAssociations 需要非空事务连接")
	}
	stmts := []struct {
		name string
		sql  string
		args []any
	}{
		{
			name: "asset_tags",
			sql:  `INSERT OR IGNORE INTO asset_tags (asset_id, tag_id, created_at, origin) SELECT ?, tag_id, created_at, origin FROM asset_tags WHERE asset_id = ?`,
			args: []any{keepAssetID, dupAssetID},
		},
		{
			name: "asset_authors",
			sql:  `INSERT OR IGNORE INTO asset_authors (asset_id, author_id, created_at, origin) SELECT ?, author_id, created_at, origin FROM asset_authors WHERE asset_id = ?`,
			args: []any{keepAssetID, dupAssetID},
		},
		{
			name: "asset_characters",
			sql:  `INSERT OR IGNORE INTO asset_characters (asset_id, source_name, character_name, created_at, origin) SELECT ?, source_name, character_name, created_at, origin FROM asset_characters WHERE asset_id = ?`,
			args: []any{keepAssetID, dupAssetID},
		},
		{
			name: "likes",
			sql:  `INSERT OR IGNORE INTO likes (asset_id, day, created_at) SELECT ?, day, created_at FROM likes WHERE asset_id = ?`,
			args: []any{keepAssetID, dupAssetID},
		},
		{
			name: "favorites_insert",
			sql:  `INSERT OR IGNORE INTO favorites (asset_id, created_at) SELECT ?, created_at FROM favorites WHERE asset_id = ?`,
			args: []any{keepAssetID, dupAssetID},
		},
		{
			name: "favorites_earliest",
			sql: `UPDATE favorites
SET created_at = (SELECT MIN(created_at) FROM favorites WHERE asset_id IN (?, ?))
WHERE asset_id = ?
  AND EXISTS (SELECT 1 FROM favorites WHERE asset_id = ?)`,
			args: []any{keepAssetID, dupAssetID, keepAssetID, dupAssetID},
		},
		{
			name: "timeline_tags",
			sql: `UPDATE timeline_tags
SET asset_id = ?
WHERE asset_id = ?
  AND NOT EXISTS (
      SELECT 1 FROM timeline_tags k
      WHERE k.asset_id = ?
        AND k.time_millis = timeline_tags.time_millis
        AND k.name = timeline_tags.name
  )`,
			args: []any{keepAssetID, dupAssetID, keepAssetID},
		},
		{
			name: "daily_shown",
			sql: `INSERT INTO daily_shown (asset_id, day, count)
SELECT ?, day, count FROM daily_shown WHERE asset_id = ?
ON CONFLICT(asset_id, day) DO UPDATE SET count = daily_shown.count + excluded.count`,
			args: []any{keepAssetID, dupAssetID},
		},
		{
			name: "last_position_seconds",
			sql: `UPDATE assets
SET last_position_seconds = CASE
        WHEN last_position_seconds IS NULL THEN (SELECT last_position_seconds FROM assets WHERE asset_id = ?)
        WHEN (SELECT last_position_seconds FROM assets WHERE asset_id = ?) IS NULL THEN last_position_seconds
        WHEN (SELECT last_position_seconds FROM assets WHERE asset_id = ?) > last_position_seconds THEN (SELECT last_position_seconds FROM assets WHERE asset_id = ?)
        ELSE last_position_seconds
    END,
    tag_set_updated_at = ?
WHERE asset_id = ?`,
			args: []any{dupAssetID, dupAssetID, dupAssetID, dupAssetID, nowStr, keepAssetID},
		},
	}
	for _, stmt := range stmts {
		if _, err := exec.ExecContext(ctx, stmt.sql, stmt.args...); err != nil {
			return fmt.Errorf("store: 合并关联 %s: %w", stmt.name, err)
		}
	}
	return nil
}

func sqlPlaceholders(values []string) (string, []any) {
	placeholders := make([]string, len(values))
	args := make([]any, len(values))
	for i, v := range values {
		placeholders[i] = "?"
		args[i] = v
	}
	return strings.Join(placeholders, ","), args
}
