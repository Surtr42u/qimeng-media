package recommendfeed

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"qimeng-media/server/internal/store/db"
)

// RecordDailyShown 在单事务内批量累加推荐流当日展示计数（每个返回项 +1）。
// 计数属于缓存性质可丢弃重建（migrations/0001 表注释）：任一条写入或提交失败时
// 整批回滚并记 Warn，不阻塞推荐响应。
func RecordDailyShown(ctx context.Context, conn *sql.DB, q *db.Queries, logger *slog.Logger, assetIDs []string, day string) {
	if len(assetIDs) == 0 {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	if q == nil {
		q = db.New(conn)
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		logger.Warn("展示计数事务开启失败（忽略，可丢弃重建）", "err", err)
		return
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			logger.WarnContext(ctx, "推荐展示计数: 事务回滚失败", "error", err)
		}
	}()

	qtx := q.WithTx(tx)
	for _, id := range assetIDs {
		if err := qtx.IncrementDailyShown(ctx, db.IncrementDailyShownParams{AssetID: id, Day: day}); err != nil {
			logger.Warn("推荐展示计数写入失败（忽略，可丢弃重建）", "err", err, "asset_id", id)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		logger.Warn("展示计数事务提交失败（忽略，可丢弃重建）", "err", err)
	}
}
