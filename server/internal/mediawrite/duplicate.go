package mediawrite

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// DuplicatePolicy 控制上传与本机入库命中同内容指纹（size_bytes + content_sha256）时的行为。
// 缺省为 DuplicatePolicyAllow，保持与旧客户端及既有单测 100% 向后兼容。
type DuplicatePolicy string

const (
	DuplicatePolicyAllow  DuplicatePolicy = "allow"
	DuplicatePolicySkip   DuplicatePolicy = "skip"
	DuplicatePolicyReject DuplicatePolicy = "reject"
)

var (
	// ErrInvalidDuplicatePolicy 表示客户端传入了未知的 duplicatePolicy 枚举值。
	ErrInvalidDuplicatePolicy = errors.New("mediawrite: 非法的 duplicatePolicy")
	// ErrDuplicateAsset 表示 duplicatePolicy=reject 且库内已存在同内容指纹资产。
	ErrDuplicateAsset = errors.New("mediawrite: 存在同内容指纹重复资产")
)

// DuplicateAsset 是命中同内容指纹的已有启用库资产摘要（供结构化防重响应与 409 details 使用）。
type DuplicateAsset struct {
	AssetID       string
	LibraryID     string
	LibraryKind   string
	Path          string
	FileName      string
	MediaType     string
	SizeBytes     int64
	ContentSHA256 string
}

// DuplicateAssetError 在 duplicatePolicy=reject 时携带全部命中摘要返回，供 httpapi 映射 409 DUPLICATE_ASSET。
type DuplicateAssetError struct {
	Duplicates []DuplicateAsset
}

func (e *DuplicateAssetError) Error() string {
	return fmt.Sprintf("%v（命中 %d 条）", ErrDuplicateAsset, len(e.Duplicates))
}

func (e *DuplicateAssetError) Unwrap() error { return ErrDuplicateAsset }

// UploadResult 承载直传与分片完成的结构化结果（含防重跳过标记与已有同指纹摘要）。
type UploadResult struct {
	Asset            db.Asset
	DuplicateSkipped bool
	DuplicateMatches []DuplicateAsset
}

// ParseDuplicatePolicy 解析并校验重复处置策略；空串缺省为 allow。
func ParseDuplicatePolicy(raw string) (DuplicatePolicy, error) {
	switch DuplicatePolicy(strings.TrimSpace(raw)) {
	case "", DuplicatePolicyAllow:
		return DuplicatePolicyAllow, nil
	case DuplicatePolicySkip:
		return DuplicatePolicySkip, nil
	case DuplicatePolicyReject:
		return DuplicatePolicyReject, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidDuplicatePolicy, raw)
	}
}

func effectiveDuplicatePolicy(override, fallback DuplicatePolicy) (DuplicatePolicy, error) {
	if strings.TrimSpace(string(override)) != "" {
		return ParseDuplicatePolicy(string(override))
	}
	return ParseDuplicatePolicy(string(fallback))
}

func (s *Service) findDuplicates(ctx context.Context, sizeBytes int64, contentSHA256 string) ([]DuplicateAsset, error) {
	if s.conn == nil || contentSHA256 == "" {
		return nil, nil
	}
	rows, err := store.ListDuplicateAssetsByHash(ctx, s.conn, sizeBytes, contentSHA256)
	if err != nil {
		return nil, fail(InternalFailure, "按内容指纹查询重复资产", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	out := make([]DuplicateAsset, 0, len(rows))
	for _, r := range rows {
		out = append(out, DuplicateAsset{
			AssetID:       r.AssetID,
			LibraryID:     r.LibraryID,
			LibraryKind:   r.LibraryKind,
			Path:          r.RelPath,
			FileName:      r.FileName,
			MediaType:     r.MediaType,
			SizeBytes:     r.SizeBytes,
			ContentSHA256: r.ContentSHA256,
		})
	}
	return out, nil
}
