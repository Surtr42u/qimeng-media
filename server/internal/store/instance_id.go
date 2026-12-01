package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// InstanceIDSettingKey 是服务端实例身份标识在 kv_settings 中的键名
// （复用 0003_settings_kv，零新 migration）。服务首次初始化时生成不可预测
// 的 UUID v4 并持久落库，此后重启恒定不变，供 GET /api/v1/instance 返回。
const InstanceIDSettingKey = "instance_id"

// EnsureInstanceID 返回持久化在 kv_settings.instance_id 中的实例标识；
// 首次缺失时以原子事务（INSERT OR IGNORE + 同事务回读）初始化一个不可预测的
// UUID v4，保证多协程并发调用与进程重启后恒返回同一值。
func EnsureInstanceID(ctx context.Context, conn *sql.DB) (string, error) {
	if conn == nil {
		return "", errors.New("store: EnsureInstanceID 需要非空数据库连接")
	}
	var existing string
	err := conn.QueryRowContext(ctx,
		`SELECT value FROM kv_settings WHERE key = ?`, InstanceIDSettingKey,
	).Scan(&existing)
	if err == nil {
		if trimmed := strings.TrimSpace(existing); trimmed != "" {
			return trimmed, nil
		}
		return "", errors.New("store: kv_settings.instance_id 为空")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("store: 读取 instance_id: %w", err)
	}

	candidate := uuid.NewString()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("store: 开启 instance_id 初始化事务: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO kv_settings (key, value, updated_at) VALUES (?, ?, ?)`,
		InstanceIDSettingKey, candidate, FormatTimestamp(time.Now()),
	); err != nil {
		return "", fmt.Errorf("store: 写入 instance_id: %w", err)
	}

	var persisted string
	if err := tx.QueryRowContext(ctx,
		`SELECT value FROM kv_settings WHERE key = ?`, InstanceIDSettingKey,
	).Scan(&persisted); err != nil {
		return "", fmt.Errorf("store: 回读 instance_id: %w", err)
	}
	persisted = strings.TrimSpace(persisted)
	if persisted == "" {
		return "", errors.New("store: kv_settings.instance_id 为空")
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("store: 提交 instance_id 事务: %w", err)
	}
	committed = true
	return persisted, nil
}
