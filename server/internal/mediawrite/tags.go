package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// ErrAssetNotFound 目标资产不存在，供接口层映射为 404「资产不存在」。
var ErrAssetNotFound = errors.New("mediawrite: 资产不存在")

// TagNotFoundError 标识待挂载列表中首个不存在于标签池的标签 ID，
// 供接口层映射为 400 并指出具体无效或过期的选择项。
type TagNotFoundError struct {
	TagID string
}

func (e *TagNotFoundError) Error() string {
	return "mediawrite: 标签不存在: " + e.TagID
}

// ReplaceAssetTags 在单事务内整体替换资产标签集合：
// 校验资产存在（缺失返回 ErrAssetNotFound）→ 去重并校验全部标签存在（首个缺失返回
// *TagNotFoundError）→ 清空旧绑定 → 按序写入新绑定（OriginClient）→ 更新 tag_set_updated_at。
// 中途任意失败均整体回滚，不留半截标签状态；事件广播由调用方在提交成功后处理。
func (s *Service) ReplaceAssetTags(ctx context.Context, assetID string, tagIDs []string) error {
	if _, err := s.q.GetAsset(ctx, assetID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAssetNotFound
		}
		return fmt.Errorf("查询资产: %w", err)
	}

	ids := dedupeNonEmptyTagIDs(tagIDs)
	for _, id := range ids {
		if _, err := s.q.GetTag(ctx, id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return &TagNotFoundError{TagID: id}
			}
			return fmt.Errorf("查询标签: %w", err)
		}
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启事务: %w", err)
	}
	defer s.rollback(tx, "替换资产标签")

	qtx := s.q.WithTx(tx)
	if err := qtx.DeleteAssetTags(ctx, assetID); err != nil {
		return fmt.Errorf("清空资产标签: %w", err)
	}
	for _, id := range ids {
		if err := qtx.AddAssetTag(ctx, db.AddAssetTagParams{
			AssetID: assetID,
			TagID:   id,
			// 关联时间 = 本次替换时刻（LEGACY_REQUIREMENTS §A：重添加即置顶）。
			CreatedAt: store.FormatTimestamp(s.now()),
			// 溯源章（ADR-0032）：客户端替换端点统一盖 client。
			Origin: store.OriginClient,
		}); err != nil {
			return fmt.Errorf("挂载资产标签: %w", err)
		}
	}
	// 标签组改动时间随动（DOMAIN_RULES §10）：与清空/挂载同事务提交。
	if err := qtx.TouchAssetTagSet(ctx, db.TouchAssetTagSetParams{
		AssetID:         assetID,
		TagSetUpdatedAt: store.FormatTimestamp(s.now()),
	}); err != nil {
		return fmt.Errorf("更新标签组改动时间: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交标签替换: %w", err)
	}
	return nil
}

func dedupeNonEmptyTagIDs(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	ids := make([]string, 0, len(raw))
	for _, id := range raw {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids
}
