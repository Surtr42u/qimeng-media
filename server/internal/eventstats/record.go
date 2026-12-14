package eventstats

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// 浏览事件类型字面量（与 DOMAIN_RULES §5 及 OpenAPI ViewEventReport.kind 同源）。
const (
	ViewKindOpen  = "open"
	ViewKindPlay  = "play"
	ViewKindDwell = "dwell"
)

// ViewEventOutcome 表示单条浏览事件的受理结论（ADR-0037）。
type ViewEventOutcome string

const (
	// OutcomeOk 表示事件按原资产 ID 正常计入，或命中幂等/当日会话去重被静默吸收。
	OutcomeOk ViewEventOutcome = "ok"
	// OutcomeRemapped 表示原资产 ID 未命中本库，但按文件名/相对路径唯一重映射到本库资产并计入统计。
	OutcomeRemapped ViewEventOutcome = "remapped"
	// OutcomeUnmatched 表示目标资产不存在或重映射歧义/零命中：孤儿事件写入事件流但跳过日物化统计（ADR-0005）。
	OutcomeUnmatched ViewEventOutcome = "unmatched"
)

// ViewEventInput 是浏览事件写入与物化累加的领域入参（不依赖 HTTP/SDK 类型）。
type ViewEventInput struct {
	AssetID       string
	Kind          string
	SessionID     string
	StartedAt     time.Time
	Seconds       *int64
	ClientEventID string
	FileName      string
	RelPath       string
}

// ViewEventResult 返回受理结果及实际记入的本库资产 ID（供接口层映射响应与日志）。
type ViewEventResult struct {
	Outcome      ViewEventOutcome
	LocalAssetID string
}

// RecordViewEvent 编排单条浏览事件的完整写入流程：
//  1. ADR-0037 跨库兜底重映射（assetId 未命中时按 fileName / relPath 严格唯一解析）；
//  2. open/play 当日同会话快路径去重（dwell 停留秒数不去重）；
//  3. 单事务幂等写入 view_events 并同步累加 asset_daily_stats；
//  4. 外键 787 约束冲突（已删/孤儿资产）提交事件流并跳过统计，返回 OutcomeUnmatched（ADR-0005）。
func RecordViewEvent(ctx context.Context, conn *sql.DB, q *db.Queries, input ViewEventInput) (ViewEventResult, error) {
	if q == nil {
		q = db.New(conn)
	}
	assetID, remapped, err := resolveViewEventTarget(ctx, q, input.AssetID, input.FileName, input.RelPath)
	if err != nil {
		return ViewEventResult{}, fmt.Errorf("解析浏览事件目标资产: %w", err)
	}
	if input.Kind == ViewKindOpen || input.Kind == ViewKindPlay {
		dayStart, dayEnd := localDayBoundsUTC(input.StartedAt)
		exists, err := q.ExistsViewEventOnDay(ctx, db.ExistsViewEventOnDayParams{
			AssetID:     assetID,
			Kind:        input.Kind,
			SessionID:   input.SessionID,
			StartedAt:   dayStart,
			StartedAt_2: dayEnd,
		})
		if err != nil {
			return ViewEventResult{}, fmt.Errorf("查询会话去重: %w", err)
		}
		if exists > 0 {
			return ViewEventResult{Outcome: OutcomeOk, LocalAssetID: assetID}, nil
		}
	}
	return commitViewEventTx(ctx, conn, q, assetID, remapped, input)
}

func commitViewEventTx(
	ctx context.Context,
	conn *sql.DB,
	q *db.Queries,
	assetID string,
	remapped bool,
	input ViewEventInput,
) (ViewEventResult, error) {
	var seconds sql.NullInt64
	if input.Kind == ViewKindDwell && input.Seconds != nil {
		seconds = sql.NullInt64{Int64: *input.Seconds, Valid: true}
	}
	day := store.FormatDay(input.StartedAt)
	clientEventID := sql.NullString{String: input.ClientEventID, Valid: input.ClientEventID != ""}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return ViewEventResult{}, fmt.Errorf("开启事件事务: %w", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			slog.WarnContext(ctx, "eventstats: 记录浏览事件事务回滚失败", "error", err)
		}
	}()

	qtx := q.WithTx(tx)
	inserted, err := qtx.InsertViewEventIdempotent(ctx, db.InsertViewEventIdempotentParams{
		AssetID:       assetID,
		Kind:          input.Kind,
		SessionID:     input.SessionID,
		StartedAt:     store.FormatTimestamp(input.StartedAt),
		Seconds:       seconds,
		ClientEventID: clientEventID,
		// 与物化表 delta.Day 同源同值；用于 migration 0014 部分唯一索引 TOCTOU 兜底。
		Day: sql.NullString{String: day, Valid: true},
	})
	if err != nil {
		return ViewEventResult{}, fmt.Errorf("写入浏览事件: %w", err)
	}
	if inserted == 0 {
		if err := tx.Commit(); err != nil {
			return ViewEventResult{}, fmt.Errorf("提交浏览事件: %w", err)
		}
		return ViewEventResult{Outcome: OutcomeOk, LocalAssetID: assetID}, nil
	}

	delta := buildDailyStatsDelta(assetID, day, input.Kind, seconds.Int64)
	if err := qtx.UpsertAssetDailyStats(ctx, delta); err != nil {
		if isSQLiteForeignKeyConstraint(err) {
			if err := tx.Commit(); err != nil {
				return ViewEventResult{}, fmt.Errorf("提交浏览事件: %w", err)
			}
			return ViewEventResult{Outcome: OutcomeUnmatched, LocalAssetID: assetID}, nil
		}
		return ViewEventResult{}, fmt.Errorf("累加按天统计: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return ViewEventResult{}, fmt.Errorf("提交浏览事件: %w", err)
	}
	outcome := OutcomeOk
	if remapped {
		outcome = OutcomeRemapped
	}
	return ViewEventResult{Outcome: outcome, LocalAssetID: assetID}, nil
}

// resolveViewEventTarget 解析浏览事件应记入的目标资产 ID（ADR-0037）：
// assetId 命中本库直接返回；未命中且携带 fileName 时，仅在唯一命中或经 relPath
// 精确消歧唯一时才重映射，歧义绝不猜测。
func resolveViewEventTarget(ctx context.Context, q *db.Queries, assetID, fileName, relPath string) (string, bool, error) {
	exists, err := q.AssetExists(ctx, assetID)
	if err != nil {
		return assetID, false, err
	}
	if exists > 0 || fileName == "" {
		return assetID, false, nil
	}
	rows, err := q.ListAssetIDsByFileName(ctx, fileName)
	if err != nil {
		return assetID, false, err
	}
	matched := rows
	if len(matched) > 1 && relPath != "" {
		filtered := make([]db.ListAssetIDsByFileNameRow, 0, len(matched))
		for _, row := range matched {
			if row.RelPath == relPath {
				filtered = append(filtered, row)
			}
		}
		matched = filtered
	}
	if len(matched) == 1 {
		return matched[0].AssetID, true, nil
	}
	return assetID, false, nil
}

func buildDailyStatsDelta(assetID, day, kind string, seconds int64) db.UpsertAssetDailyStatsParams {
	delta := db.UpsertAssetDailyStatsParams{AssetID: assetID, Day: day}
	switch kind {
	case ViewKindOpen:
		delta.ViewCount = 1
	case ViewKindPlay:
		delta.PlayCount = 1
	default:
		delta.BrowseSeconds = seconds
	}
	return delta
}

func localDayBoundsUTC(t time.Time) (string, string) {
	local := t.Local()
	start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
	return store.FormatTimestamp(start), store.FormatTimestamp(start.AddDate(0, 0, 1))
}

func isSQLiteForeignKeyConstraint(err error) bool {
	var serr *sqlite.Error
	return errors.As(err, &serr) && serr.Code() == sqlite3.SQLITE_CONSTRAINT_FOREIGNKEY
}
