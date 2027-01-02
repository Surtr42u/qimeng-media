package recommendfeed

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"qimeng-media/server/internal/store/db"
)

const (
	// dailyShownFlushInterval 合并连续翻页/并发推荐请求的展示计数写入窗口，
	// 避免每页同步开启写事务并触发 synchronous=FULL fsync。
	dailyShownFlushInterval = 50 * time.Millisecond
	// dailyShownWriteTimeout 单次批量 upsert 写库上限，避免异常锁争用拖死后台协程。
	dailyShownWriteTimeout = 5 * time.Second
	// dailyShownMaxPendingKeys 内存待写计数条目上限（day × assetID）：
	// daily_shown 属缓存性质可丢弃重建（migrations/0001），超限时有界丢弃防内存膨胀。
	dailyShownMaxPendingKeys = 4096
)

// RecordDailyShown 在单条原子 SQL 内批量累加推荐流当日展示计数（每个返回项 +1）。
// 计数属于缓存性质可丢弃重建（migrations/0001 表注释）：任一条违反外键或写入失败时
// SQLite 单语句原子回滚并记 Warn，不阻塞推荐响应。
func RecordDailyShown(ctx context.Context, conn *sql.DB, _ *db.Queries, logger *slog.Logger, assetIDs []string, day string) {
	if len(assetIDs) == 0 || conn == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	payload, err := json.Marshal(assetIDs)
	if err != nil {
		logger.Warn("推荐展示计数序列化失败（忽略，可丢弃重建）", "err", err)
		return
	}
	if _, err := conn.ExecContext(ctx, `
INSERT INTO daily_shown (asset_id, day, count)
SELECT value, ?, COUNT(*)
FROM json_each(?)
GROUP BY value
ON CONFLICT(asset_id, day) DO UPDATE SET count = daily_shown.count + excluded.count`,
		day, string(payload),
	); err != nil {
		logger.Warn("推荐展示计数批量写入失败（忽略，可丢弃重建）", "err", err, "count", len(assetIDs))
	}
}

// DailyShownWriter 是有界异步合并写入器：推荐接口响应前仅 O(len(ids)) 累加到内存缓冲，
// 由单后台协程按短窗口合并后以单条 json_each 语句批量 upsert，彻底移出前台响应热路径；
// 停机时由 Close 排空全部待写缓冲后再关闭数据库连接。
type DailyShownWriter struct {
	conn   *sql.DB
	logger *slog.Logger

	mu           sync.Mutex
	pending      map[string]map[string]int // day -> assetID -> delta
	pendingCount int
	started      bool
	closed       bool
	notify       chan struct{}
	flushCh      chan chan struct{}
	stop         chan struct{}
	done         chan struct{}
}

// NewDailyShownWriter 构造异步合并展示计数写入器（懒启动单后台协程）。
func NewDailyShownWriter(conn *sql.DB, logger *slog.Logger) *DailyShownWriter {
	if logger == nil {
		logger = slog.Default()
	}
	return &DailyShownWriter{
		conn:    conn,
		logger:  logger,
		pending: make(map[string]map[string]int),
		notify:  make(chan struct{}, 1),
		flushCh: make(chan chan struct{}, 1),
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
}

// Enqueue 将本次推荐响应返回的资产 ID 合并进待写缓冲（非阻塞、不接触数据库）。
func (w *DailyShownWriter) Enqueue(assetIDs []string, day string) {
	if w == nil || w.conn == nil || len(assetIDs) == 0 || day == "" {
		return
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	if !w.started {
		w.started = true
		go w.run()
	}
	dayMap := w.pending[day]
	if dayMap == nil {
		dayMap = make(map[string]int, len(assetIDs))
		w.pending[day] = dayMap
	}
	dropped := 0
	for _, id := range assetIDs {
		if id == "" {
			continue
		}
		if _, exists := dayMap[id]; exists {
			dayMap[id]++
			continue
		}
		if w.pendingCount >= dailyShownMaxPendingKeys {
			dropped++
			continue
		}
		dayMap[id] = 1
		w.pendingCount++
	}
	w.mu.Unlock()

	if dropped > 0 {
		w.logger.Warn("推荐展示计数缓冲达到上限，已丢弃溢出条目（可重建）", "dropped", dropped, "limit", dailyShownMaxPendingKeys)
	}
	select {
	case w.notify <- struct{}{}:
	default:
	}
}

// Flush 同步排空当前已入队的全部展示计数（供确定性测试与排空核验使用）。
func (w *DailyShownWriter) Flush() {
	if w == nil {
		return
	}
	w.mu.Lock()
	started := w.started
	closed := w.closed
	w.mu.Unlock()
	if !started {
		return
	}
	if closed {
		<-w.done
		return
	}
	ack := make(chan struct{})
	select {
	case w.flushCh <- ack:
		select {
		case <-ack:
		case <-w.done:
		}
	case <-w.done:
	}
}

// Close 停止接收新入队并排空全部剩余展示计数后返回（幂等，应在 conn.Close 前调用）。
func (w *DailyShownWriter) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.closed {
		started := w.started
		w.mu.Unlock()
		if started {
			<-w.done
		}
		return
	}
	w.closed = true
	started := w.started
	close(w.stop)
	w.mu.Unlock()
	if started {
		<-w.done
	}
}

func (w *DailyShownWriter) run() {
	defer func() {
		if p := recover(); p != nil {
			w.logger.Error("推荐展示计数后台写入 panic", "panic", p, "stack", string(debug.Stack()))
		}
		close(w.done)
	}()

	for {
		select {
		case <-w.stop:
			w.drainAndWrite()
			return
		case ack := <-w.flushCh:
			w.drainAndWrite()
			close(ack)
		case <-w.notify:
			timer := time.NewTimer(dailyShownFlushInterval)
			select {
			case <-w.stop:
				timer.Stop()
				w.drainAndWrite()
				return
			case ack := <-w.flushCh:
				timer.Stop()
				w.drainAndWrite()
				close(ack)
			case <-timer.C:
				w.drainAndWrite()
			}
		}
	}
}

func (w *DailyShownWriter) takePending() map[string]map[string]int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.pendingCount == 0 {
		return nil
	}
	batch := w.pending
	w.pending = make(map[string]map[string]int)
	w.pendingCount = 0
	return batch
}

func (w *DailyShownWriter) drainAndWrite() {
	batch := w.takePending()
	if len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), dailyShownWriteTimeout)
	defer cancel()
	for day, counts := range batch {
		if len(counts) == 0 {
			continue
		}
		payload, err := json.Marshal(counts)
		if err != nil {
			w.logger.Warn("推荐展示计数合并批次序列化失败（忽略）", "err", err, "day", day)
			continue
		}
		// 关联 assets 过滤并发已删资产，避免单条过期 ID 触发外键失败拖累整批合并计数。
		if _, err := w.conn.ExecContext(ctx, `
INSERT INTO daily_shown (asset_id, day, count)
SELECT j.key, ?, CAST(j.value AS INTEGER)
FROM json_each(?) j
JOIN assets a ON a.asset_id = j.key
WHERE CAST(j.value AS INTEGER) > 0
ON CONFLICT(asset_id, day) DO UPDATE SET count = daily_shown.count + excluded.count`,
			day, string(payload),
		); err != nil && !errors.Is(err, sql.ErrConnDone) {
			w.logger.Warn("推荐展示计数异步批量写入失败（忽略，可丢弃重建）", "err", err, "day", day, "assets", len(counts))
		}
	}
}
