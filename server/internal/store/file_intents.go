package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// 进行中物理文件操作意图类型（Phase 4 D-10）：
// file_intents 只记录 in-flight 操作，成功提交时同事务 DELETE，常态为空表；
// 绝不替代 upload_receipts（已完成态 7 天回执）或 TrashMeta.RestorePath（回收站恢复）。
const (
	FileIntentUploadPublish = "upload_publish"
	FileIntentMove          = "move"
	FileIntentReplace       = "replace"
	FileIntentIngestLocal   = "ingest_local"
	FileIntentDedupMerge    = "dedup_merge"
)

// FileIntent 描述一条尚未提交完成的物理文件操作意图，供进程崩溃重启后幂等恢复。
type FileIntent struct {
	IntentID    string
	Kind        string
	LibraryID   string
	AssetID     string
	SourcePath  string
	TargetPath  string
	StagingPath string
	PayloadJSON string
	CreatedAt   string
	UpdatedAt   string
}

// CreateFileIntent 在物理文件变更前写入一条 in-flight 意图记录。
func CreateFileIntent(ctx context.Context, exec SQLExecutor, intent FileIntent) error {
	if exec == nil {
		return errors.New("store: CreateFileIntent 需要非空数据库连接")
	}
	if intent.IntentID == "" || intent.Kind == "" || intent.LibraryID == "" || intent.TargetPath == "" {
		return errors.New("store: FileIntent 缺少必填字段")
	}
	if _, err := exec.ExecContext(ctx, `
INSERT INTO file_intents (
    intent_id, kind, library_id, asset_id, source_path,
    target_path, staging_path, payload_json, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		intent.IntentID,
		intent.Kind,
		intent.LibraryID,
		nullableText(intent.AssetID),
		nullableText(intent.SourcePath),
		intent.TargetPath,
		nullableText(intent.StagingPath),
		nullableText(intent.PayloadJSON),
		intent.CreatedAt,
		intent.UpdatedAt,
	); err != nil {
		return fmt.Errorf("store: 创建 file_intent(%s): %w", intent.IntentID, err)
	}
	return nil
}

// GetFileIntent 按主键读取单条意图记录。
func GetFileIntent(ctx context.Context, exec SQLExecutor, intentID string) (FileIntent, error) {
	if exec == nil {
		return FileIntent{}, errors.New("store: GetFileIntent 需要非空数据库连接")
	}
	var (
		out         FileIntent
		assetID     sql.NullString
		sourcePath  sql.NullString
		stagingPath sql.NullString
		payloadJSON sql.NullString
	)
	err := exec.QueryRowContext(ctx, `
SELECT intent_id, kind, library_id, asset_id, source_path,
       target_path, staging_path, payload_json, created_at, updated_at
FROM file_intents
WHERE intent_id = ?`, intentID).Scan(
		&out.IntentID, &out.Kind, &out.LibraryID, &assetID, &sourcePath,
		&out.TargetPath, &stagingPath, &payloadJSON, &out.CreatedAt, &out.UpdatedAt,
	)
	if err != nil {
		return FileIntent{}, err
	}
	out.AssetID = assetID.String
	out.SourcePath = sourcePath.String
	out.StagingPath = stagingPath.String
	out.PayloadJSON = payloadJSON.String
	return out, nil
}

// ListFileIntents 按创建时间升序枚举全部残留的 in-flight 文件意图。
func ListFileIntents(ctx context.Context, exec SQLExecutor) ([]FileIntent, error) {
	if exec == nil {
		return nil, errors.New("store: ListFileIntents 需要非空数据库连接")
	}
	rows, err := exec.QueryContext(ctx, `
SELECT intent_id, kind, library_id, asset_id, source_path,
       target_path, staging_path, payload_json, created_at, updated_at
FROM file_intents
ORDER BY created_at ASC, intent_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: 查询 file_intents: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []FileIntent
	for rows.Next() {
		var (
			item        FileIntent
			assetID     sql.NullString
			sourcePath  sql.NullString
			stagingPath sql.NullString
			payloadJSON sql.NullString
		)
		if err := rows.Scan(
			&item.IntentID, &item.Kind, &item.LibraryID, &assetID, &sourcePath,
			&item.TargetPath, &stagingPath, &payloadJSON, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("store: 扫描 file_intent: %w", err)
		}
		item.AssetID = assetID.String
		item.SourcePath = sourcePath.String
		item.StagingPath = stagingPath.String
		item.PayloadJSON = payloadJSON.String
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历 file_intents: %w", err)
	}
	return out, nil
}

// UpdateFileIntentStage 更新进行中意图的暂存路径与附加元数据（如跨盘复制转正前登记暂存文件）。
func UpdateFileIntentStage(ctx context.Context, exec SQLExecutor, intentID, stagingPath, payloadJSON, updatedAt string) error {
	if exec == nil {
		return errors.New("store: UpdateFileIntentStage 需要非空数据库连接")
	}
	if _, err := exec.ExecContext(ctx,
		`UPDATE file_intents SET staging_path = ?, payload_json = ?, updated_at = ? WHERE intent_id = ?`,
		nullableText(stagingPath), nullableText(payloadJSON), updatedAt, intentID,
	); err != nil {
		return fmt.Errorf("store: 更新 file_intent(%s): %w", intentID, err)
	}
	return nil
}

// DeleteFileIntent 删除指定意图记录（成功提交同事务调用或失败/恢复清理时调用）。
func DeleteFileIntent(ctx context.Context, exec SQLExecutor, intentID string) error {
	if exec == nil {
		return errors.New("store: DeleteFileIntent 需要非空数据库连接")
	}
	if intentID == "" {
		return nil
	}
	if _, err := exec.ExecContext(ctx, `DELETE FROM file_intents WHERE intent_id = ?`, intentID); err != nil {
		return fmt.Errorf("store: 删除 file_intent(%s): %w", intentID, err)
	}
	return nil
}

// DeleteFileIntentsByTarget 按类型、库与目标相对路径删除意图（供分片完成重试等幂等收尾）。
func DeleteFileIntentsByTarget(ctx context.Context, exec SQLExecutor, kind, libraryID, targetPath string) error {
	if exec == nil {
		return errors.New("store: DeleteFileIntentsByTarget 需要非空数据库连接")
	}
	if _, err := exec.ExecContext(ctx,
		`DELETE FROM file_intents WHERE kind = ? AND library_id = ? AND target_path = ?`,
		kind, libraryID, targetPath,
	); err != nil {
		return fmt.Errorf("store: 按目标删除 file_intent: %w", err)
	}
	return nil
}

// CountFileIntents 返回当前残留的 in-flight 意图数量（常态应为 0）。
func CountFileIntents(ctx context.Context, exec SQLExecutor) (int, error) {
	if exec == nil {
		return 0, errors.New("store: CountFileIntents 需要非空数据库连接")
	}
	var n int
	if err := exec.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_intents`).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: 统计 file_intents: %w", err)
	}
	return n, nil
}

func nullableText(v string) sql.NullString {
	if v == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: v, Valid: true}
}
