package aiauth

import (
	"context"
	"errors"
	"fmt"

	"qimeng-media/server/internal/store/db"
)

// CleanRetiredScopesInput 是存量已退役 scope 清理的输入选项（OBS-5）。
// DryRun 默认建议 true（调用方显式传 false 才落库），绝不删除任何客户端行。
type CleanRetiredScopesInput struct {
	DryRun            bool
	RevokeRetiredOnly bool
}

// CleanedClient 描述清理了已退役 scope 且保留了有效权限的客户端。
type CleanedClient struct {
	ID              string
	Label           string
	RemovedScopes   []string
	RemainingScopes []Scope
}

// RetiredOnlyClient 描述仅包含已退役 scope、无剩余有效权限的客户端。
type RetiredOnlyClient struct {
	ID            string
	Label         string
	RemovedScopes []string
	Revoked       bool
}

// CleanRetiredScopesResult 是存量退役 scope 清理的预览或执行摘要。
type CleanRetiredScopesResult struct {
	DryRun       bool
	ScannedCount int
	Cleaned      []CleanedClient
	RetiredOnly  []RetiredOnlyClient
}

// CleanRetiredScopes 幂等扫描全部存量 AI 客户端行并清理已退役 scope（OBS-5）：
//   - 同时包含 retiredScopes 与有效 knownScopes：剥离 retiredScopes、保留有效权限并刷新缓存；
//   - 仅包含 retiredScopes：清晰汇报，仅在 !DryRun && RevokeRetiredOnly 时执行撤销，绝不删除行；
//   - 包含未知 scope 或损坏 JSON：保持 fail-closed 不修改，记录错误日志后跳过。
func (s *Service) CleanRetiredScopes(ctx context.Context, in CleanRetiredScopesInput) (CleanRetiredScopesResult, error) {
	rows, err := s.q.ListAiClients(ctx)
	if err != nil {
		return CleanRetiredScopesResult{}, fmt.Errorf("aiauth: 扫描 AI 客户端列表: %w", err)
	}
	res := CleanRetiredScopesResult{
		DryRun:       in.DryRun,
		ScannedCount: len(rows),
		Cleaned:      []CleanedClient{},
		RetiredOnly:  []RetiredOnlyClient{},
	}
	mutated := false
	for i := range rows {
		row := rows[i]
		scopesRaw, decErr := decodeStringArray(row.ScopesJson)
		if decErr != nil {
			s.logger.Error("清理退役 scope 跳过损坏行（fail-closed）", "clientId", row.ID, "error", decErr)
			continue
		}
		scopes, retired, scopeErr := parseStoredScopes(scopesRaw)
		if len(retired) == 0 {
			if scopeErr != nil {
				s.logger.Error("清理退役 scope 跳过非法 scope 行（fail-closed）", "clientId", row.ID, "error", scopeErr)
			}
			continue
		}
		if errors.Is(scopeErr, ErrNoScopes) {
			revoked := row.RevokedAt.Valid
			if !in.DryRun && in.RevokeRetiredOnly && !revoked {
				if err := s.RevokeClient(ctx, row.ID); err != nil {
					return CleanRetiredScopesResult{}, err
				}
				revoked = true
				mutated = true
			}
			res.RetiredOnly = append(res.RetiredOnly, RetiredOnlyClient{
				ID:            row.ID,
				Label:         row.Label,
				RemovedScopes: retired,
				Revoked:       revoked,
			})
			continue
		}
		if scopeErr != nil {
			s.logger.Error("清理退役 scope 跳过未知 scope 行（fail-closed）", "clientId", row.ID, "error", scopeErr)
			continue
		}
		if !in.DryRun {
			encoded, encErr := encodeStringArray(scopeStrings(scopes))
			if encErr != nil {
				return CleanRetiredScopesResult{}, fmt.Errorf("aiauth: 编码清理后 scopes: %w", encErr)
			}
			if _, updErr := s.q.UpdateAiClientScopes(ctx, db.UpdateAiClientScopesParams{
				ScopesJson: encoded,
				ID:         row.ID,
			}); updErr != nil {
				return CleanRetiredScopesResult{}, fmt.Errorf("aiauth: 更新客户端 %s scopes: %w", row.ID, updErr)
			}
			mutated = true
		}
		res.Cleaned = append(res.Cleaned, CleanedClient{
			ID:              row.ID,
			Label:           row.Label,
			RemovedScopes:   retired,
			RemainingScopes: scopes,
		})
	}
	if mutated {
		if err := s.Reload(ctx); err != nil {
			return CleanRetiredScopesResult{}, err
		}
	}
	return res, nil
}
