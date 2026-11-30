// restore.go：离线恢复命令（restore-snapshot）所需的 SQLite 只读核验与根路径
// 事务重映射原语。
//
// 分层边界（ARCHITECTURE §5）：全部 SQL 留在 store 包，不碰 CLI 参数或标准输出；
// cmd/qimeng/restore.go 负责参数解析、文件保护性备份与原子替换编排。
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sort"
)

// remapTempRootPrefix 是两阶段重映射时用于规避 libraries.root_path UNIQUE 约束
// 冲突的事务内临时前缀（例如两库互换根路径 A↔B 时先写临时唯一值再写终值）。
const remapTempRootPrefix = "__qimeng_remap_tmp__"

// walCheckpointTruncateSQL 在重映射事务提交后主动把 WAL 刷回主库文件并截断，
// 确保离线恢复退出后目标数据目录不遗留未归档 WAL 帧。
const walCheckpointTruncateSQL = "PRAGMA wal_checkpoint(TRUNCATE)"

// LibrarySummary 是恢复预览与恢复后核验输出的单个媒体库信息。
type LibrarySummary struct {
	ID       string
	Name     string
	RootPath string
}

// SnapshotSummary 是快照或已恢复数据库的核心实体核验摘要。
type SnapshotSummary struct {
	Libraries      []LibrarySummary
	AssetCount     int64
	AuthorCount    int64
	ViewEventCount int64
}

// InspectSnapshotSummary 以只读连接打开快照或未启用 WAL 的数据库文件，读取
// 库列表与资产/作者/事件计数，供 --dry-run 预览与无重映射恢复后的只读核验。
func InspectSnapshotSummary(ctx context.Context, snapshotPath string) (summary SnapshotSummary, err error) {
	conn, openErr := sql.Open(driverName, sqliteReadOnlyURI(snapshotPath))
	if openErr != nil {
		return SnapshotSummary{}, fmt.Errorf("store: 只读打开快照 %s: %w", snapshotPath, openErr)
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			slog.Warn("store: 关闭快照核验连接失败", "path", snapshotPath, "error", closeErr)
			if err == nil {
				err = fmt.Errorf("store: 关闭快照核验连接 %s: %w", snapshotPath, closeErr)
			}
		}
	}()
	return querySnapshotSummary(ctx, conn)
}

// RemapLibraryRoots 在单事务内把 targetRoots（library_id -> newRootPath）写入
// 已恢复的 SQLite 数据库，随后在同一连接上读取恢复后核验摘要并做 WAL
// checkpoint，关闭前释放全部文件句柄。
func RemapLibraryRoots(ctx context.Context, dbPath string, targetRoots map[string]string) (summary SnapshotSummary, err error) {
	conn, openErr := Open(dbPath)
	if openErr != nil {
		return SnapshotSummary{}, openErr
	}
	defer func() {
		if closeErr := conn.Close(); closeErr != nil {
			slog.Warn("store: 关闭已恢复数据库连接失败", "path", dbPath, "error", closeErr)
			if err == nil {
				err = fmt.Errorf("store: 关闭已恢复数据库 %s: %w", dbPath, closeErr)
			}
		}
	}()
	if len(targetRoots) > 0 {
		if remapErr := applyLibraryRootRemap(ctx, conn, targetRoots); remapErr != nil {
			return SnapshotSummary{}, remapErr
		}
	}
	summary, err = querySnapshotSummary(ctx, conn)
	if err != nil {
		return SnapshotSummary{}, err
	}
	if cpErr := checkpointWAL(ctx, conn); cpErr != nil {
		return SnapshotSummary{}, cpErr
	}
	return summary, nil
}

// applyLibraryRootRemap 单事务两阶段更新 libraries.root_path：先写临时唯一占位，
// 再写目标根路径，从而支持多库互换路径而不触发中间态 UNIQUE 冲突。
func applyLibraryRootRemap(ctx context.Context, conn *sql.DB, targetRoots map[string]string) error {
	ids := make([]string, 0, len(targetRoots))
	for id := range targetRoots {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: 开启库根路径重映射事务失败: %w", err)
	}
	defer rollbackTx(tx)

	for _, id := range ids {
		if err := updateLibraryRootPath(ctx, tx, id, remapTempRootPrefix+id); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if err := updateLibraryRootPath(ctx, tx, id, targetRoots[id]); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: 提交库根路径重映射事务失败: %w", err)
	}
	return nil
}

// updateLibraryRootPath 更新单个库的 root_path 并断言恰命中 1 行。
func updateLibraryRootPath(ctx context.Context, tx *sql.Tx, libID, rootPath string) error {
	res, err := tx.ExecContext(ctx, "UPDATE libraries SET root_path = ? WHERE id = ?", rootPath, libID)
	if err != nil {
		return fmt.Errorf("store: 更新库 %s 的 root_path 失败: %w", libID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: 读取库 %s 更新行数失败: %w", libID, err)
	}
	if affected != 1 {
		return fmt.Errorf("store: 更新库 %s 的 root_path 影响 %d 行，期望 1 行", libID, affected)
	}
	return nil
}

// querySnapshotSummary 查询库列表及核心业务计数（资产/作者/浏览事件）。
func querySnapshotSummary(ctx context.Context, conn *sql.DB) (SnapshotSummary, error) {
	rows, err := conn.QueryContext(ctx, "SELECT id, name, root_path FROM libraries ORDER BY created_at ASC, id ASC")
	if err != nil {
		return SnapshotSummary{}, fmt.Errorf("store: 查询媒体库列表失败: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Warn("store: 关闭媒体库列表结果集失败", "error", closeErr)
		}
	}()

	var summary SnapshotSummary
	for rows.Next() {
		var lib LibrarySummary
		if err := rows.Scan(&lib.ID, &lib.Name, &lib.RootPath); err != nil {
			return SnapshotSummary{}, fmt.Errorf("store: 扫描媒体库行失败: %w", err)
		}
		summary.Libraries = append(summary.Libraries, lib)
	}
	if err := rows.Err(); err != nil {
		return SnapshotSummary{}, fmt.Errorf("store: 遍历媒体库列表失败: %w", err)
	}

	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM assets").Scan(&summary.AssetCount); err != nil {
		return SnapshotSummary{}, fmt.Errorf("store: 查询资产总数失败: %w", err)
	}
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM authors").Scan(&summary.AuthorCount); err != nil {
		return SnapshotSummary{}, fmt.Errorf("store: 查询作者总数失败: %w", err)
	}
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM view_events").Scan(&summary.ViewEventCount); err != nil {
		return SnapshotSummary{}, fmt.Errorf("store: 查询浏览事件总数失败: %w", err)
	}
	return summary, nil
}

// checkpointWAL 把重映射写入的 WAL 帧刷入主库文件，避免离线工具退出后遗留 WAL。
func checkpointWAL(ctx context.Context, conn *sql.DB) error {
	var busy, logFrames, checkpointed int
	if err := conn.QueryRowContext(ctx, walCheckpointTruncateSQL).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return fmt.Errorf("store: 执行 WAL checkpoint 失败: %w", err)
	}
	if busy != 0 {
		return fmt.Errorf("store: WAL checkpoint 受阻（busy=%d, log=%d, checkpointed=%d）", busy, logFrames, checkpointed)
	}
	return nil
}

// rollbackTx 回滚未提交事务；已提交后的 sql.ErrTxDone 为预期状态不记告警。
func rollbackTx(tx *sql.Tx) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		slog.Warn("store: 回滚重映射事务失败", "error", err)
	}
}
