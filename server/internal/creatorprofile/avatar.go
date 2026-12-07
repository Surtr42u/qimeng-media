package creatorprofile

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
)

// AvatarWrite 是受控离线头像缓存写入参数（PUT /api/v1/authors/{authorId}/profile/avatar）。
type AvatarWrite struct {
	DataBase64        string
	ExpectedAvatarURL *string
	ExpectedRevision  *int64
}

// AvatarWriteResult 是受控离线头像缓存写入结果（绝不含图片正文）。
type AvatarWriteResult struct {
	AuthorID    string `json:"authorId"`
	Revision    int64  `json:"revision"`
	AvatarURL   string `json:"avatarUrl"`
	ContentType string `json:"contentType"`
	SizeBytes   int64  `json:"sizeBytes"`
	Updated     bool   `json:"updated"`
}

func decodeAvatarWithType(encoded string) ([]byte, string, error) {
	if encoded == "" || len(encoded) > base64.StdEncoding.EncodedLen(maxAvatarBytes) || strings.ContainsAny(encoded, "\r\n \t") {
		return nil, "", fmt.Errorf("%w: 头像数据为空、含非法空白或超过 2 MiB 上限", ErrInvalid)
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, "", fmt.Errorf("%w: 头像数据不是合法标准 Base64", ErrInvalid)
	}
	kind, err := AvatarType(data)
	if err != nil {
		return nil, "", err
	}
	return data, kind, nil
}

// DecodeAvatar 校验标准 Base64 与解码后图片预算及魔数头类型。
func DecodeAvatar(encoded string) ([]byte, error) {
	data, _, err := decodeAvatarWithType(encoded)
	return data, err
}

// SaveAvatar 将已校验的离线头像字节写入作者附属档案缓存（storedProfile.AvatarData）。
// 要求作者存在且当前档案已配置非空 avatarUrl；可选校验 expectedRevision / expectedAvatarUrl。
// 重复写入完全相同字节时幂等返回（不写库、不递增 revision）。
func (s *Service) SaveAvatar(ctx context.Context, id string, w AvatarWrite) (AvatarWriteResult, error) {
	if w.ExpectedRevision != nil && *w.ExpectedRevision < 0 {
		return AvatarWriteResult{}, fmt.Errorf("%w: expectedRevision 不能为负数", ErrInvalid)
	}
	if w.ExpectedAvatarURL != nil {
		if *w.ExpectedAvatarURL == "" {
			return AvatarWriteResult{}, fmt.Errorf("%w: expectedAvatarUrl 不能为空", ErrInvalid)
		}
		if _, err := publicURL(*w.ExpectedAvatarURL); err != nil {
			return AvatarWriteResult{}, fmt.Errorf("%w: expectedAvatarUrl 不是安全公网 HTTPS 地址", ErrInvalid)
		}
	}
	data, kind, err := decodeAvatarWithType(w.DataBase64)
	if err != nil {
		return AvatarWriteResult{}, err
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return AvatarWriteResult{}, err
	}
	defer s.rollback(tx)
	q := s.q.WithTx(tx)
	if err = exists(ctx, q, id); err != nil {
		return AvatarWriteResult{}, err
	}
	p, err := Load(ctx, q, id)
	if err != nil {
		return AvatarWriteResult{}, err
	}
	if w.ExpectedRevision != nil && p.Revision != *w.ExpectedRevision {
		return AvatarWriteResult{}, ErrConflict
	}
	if p.AvatarURL == "" {
		return AvatarWriteResult{}, fmt.Errorf("%w: 请先在作者档案中保存 avatarUrl 后再写入离线头像缓存", ErrInvalid)
	}
	if w.ExpectedAvatarURL != nil && p.AvatarURL != *w.ExpectedAvatarURL {
		return AvatarWriteResult{}, fmt.Errorf("%w: 档案 avatarUrl 已变更，请重新读取", ErrConflict)
	}
	if bytes.Equal(p.AvatarData, data) {
		return AvatarWriteResult{
			AuthorID:    p.AuthorID,
			Revision:    p.Revision,
			AvatarURL:   p.AvatarURL,
			ContentType: kind,
			SizeBytes:   int64(len(data)),
			Updated:     false,
		}, nil
	}
	p.AvatarData = data
	p.Revision++
	if err = Persist(ctx, q, p, s.now()); err != nil {
		return AvatarWriteResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return AvatarWriteResult{}, err
	}
	if s.AfterSave != nil {
		s.AfterSave(ctx)
	}
	return AvatarWriteResult{
		AuthorID:    p.AuthorID,
		Revision:    p.Revision,
		AvatarURL:   p.AvatarURL,
		ContentType: kind,
		SizeBytes:   int64(len(data)),
		Updated:     true,
	}, nil
}
