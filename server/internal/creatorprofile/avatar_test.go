package creatorprofile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const avatarPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII="
const avatarGIF = "R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"

func TestOfflineAvatarPersistsWithoutExposingImageInProfile(t *testing.T) {
	s, q := testService(t)
	p := Empty("synthetic")
	p.AvatarURL = "https://example.org/avatar.png"
	p.Status = "candidate"
	var err error
	p.AvatarData, err = DecodeAvatar(avatarPNG)
	if err != nil {
		t.Fatal(err)
	}
	if err = Persist(t.Context(), q, p, s.now()); err != nil {
		t.Fatal(err)
	}
	data, kind, err := s.Avatar(t.Context(), p.AuthorID)
	if err != nil || kind != "image/png" || !bytes.Equal(data, p.AvatarData) {
		t.Fatalf("offline avatar failed: %s %v", kind, err)
	}
	loaded, err := s.Get(t.Context(), p.AuthorID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(loaded)
	if err != nil || strings.Contains(string(raw), "avatarData") {
		t.Fatal("profile response exposed image", err)
	}
	w := loaded.Write
	w.Biography = "edit preserves offline image"
	saved, err := s.Save(t.Context(), p.AuthorID, w)
	if err != nil || !bytes.Equal(saved.AvatarData, data) {
		t.Fatal("editing biography lost image", err)
	}
	w = saved.Write
	w.AvatarURL = "https://example.org/new.png"
	saved, err = s.Save(t.Context(), p.AuthorID, w)
	if err != nil || len(saved.AvatarData) != 0 {
		t.Fatal("changed source retained stale image", err)
	}
}

func TestDecodeAvatarRejectsInvalidInput(t *testing.T) {
	oversized := make([]byte, maxAvatarBytes+1)
	copy(oversized, []byte("\x89PNG\r\n\x1a\n"))
	for _, encoded := range []string{
		"",
		"%%%",
		"PGh0bWw+",
		"data:image/png;base64," + avatarPNG,
		avatarPNG[:10] + "\n" + avatarPNG[10:],
		strings.Repeat("A", 2796205),
		base64.StdEncoding.EncodeToString(oversized),
	} {
		if _, err := DecodeAvatar(encoded); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for %q (len=%d), got %v", encoded[:min(len(encoded), 24)], len(encoded), err)
		}
	}
	// 精确 2 MiB 合法 PNG 头处于允许边界。
	exact := make([]byte, maxAvatarBytes)
	copy(exact, []byte("\x89PNG\r\n\x1a\n"))
	decoded, err := DecodeAvatar(base64.StdEncoding.EncodeToString(exact))
	if err != nil || len(decoded) != maxAvatarBytes {
		t.Fatalf("exact 2 MiB avatar rejected: len=%d err=%v", len(decoded), err)
	}
}

func TestSaveAvatarLifecycleValidationAndIdempotency(t *testing.T) {
	s, _ := testService(t)
	ctx := t.Context()

	// 1) 未配置 avatarUrl 与不存在作者拒绝。
	if _, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{DataBase64: avatarPNG}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty avatarUrl = %v, want ErrInvalid", err)
	}
	if _, err := s.SaveAvatar(ctx, "no_such_author", AvatarWrite{DataBase64: avatarPNG}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing author = %v, want ErrNotFound", err)
	}
	negRev := int64(-1)
	if _, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{DataBase64: avatarPNG, ExpectedRevision: &negRev}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("negative expectedRevision = %v, want ErrInvalid", err)
	}
	badURL := "http://127.0.0.1/avatar.png"
	if _, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{DataBase64: avatarPNG, ExpectedAvatarURL: &badURL}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe expectedAvatarUrl = %v, want ErrInvalid", err)
	}

	// 2) 配置不可达 .invalid 头像 URL（模拟 fake-IP/禁外网环境）。
	avatarURL := "https://example.invalid/avatar.png"
	w := Empty("synthetic").Write
	w.Status = "candidate"
	w.AvatarURL = avatarURL
	saved, err := s.Save(ctx, "synthetic", w)
	if err != nil {
		t.Fatal(err)
	}

	// expectedAvatarUrl / expectedRevision 不匹配返回 ErrConflict。
	otherURL := "https://example.invalid/other.png"
	if _, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{DataBase64: avatarPNG, ExpectedAvatarURL: &otherURL}); !errors.Is(err, ErrConflict) {
		t.Fatalf("mismatched expectedAvatarUrl = %v, want ErrConflict", err)
	}
	staleRev := saved.Revision + 99
	if _, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{DataBase64: avatarPNG, ExpectedRevision: &staleRev}); !errors.Is(err, ErrConflict) {
		t.Fatalf("mismatched expectedRevision = %v, want ErrConflict", err)
	}

	// 3) 首次写入成功：递增 revision，且离线读取直接命中缓存不拨公网。
	rev := saved.Revision
	res, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{
		DataBase64:        avatarPNG,
		ExpectedAvatarURL: &avatarURL,
		ExpectedRevision:  &rev,
	})
	if err != nil {
		t.Fatalf("SaveAvatar failed: %v", err)
	}
	pngBytes, err := DecodeAvatar(avatarPNG)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Revision != saved.Revision+1 || res.AvatarURL != avatarURL ||
		res.ContentType != "image/png" || res.SizeBytes != int64(len(pngBytes)) || res.AuthorID != "synthetic" {
		t.Fatalf("unexpected SaveAvatar result: %+v", res)
	}
	data, kind, err := s.Avatar(ctx, "synthetic")
	if err != nil || kind != "image/png" || !bytes.Equal(data, pngBytes) {
		t.Fatalf("Avatar did not serve offline cache: kind=%q err=%v", kind, err)
	}

	// 4) 重复写入完全相同字节保持幂等（updated=false、revision 不变）。
	revAfterFirst := res.Revision
	dup, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{
		DataBase64:        avatarPNG,
		ExpectedAvatarURL: &avatarURL,
		ExpectedRevision:  &revAfterFirst,
	})
	if err != nil {
		t.Fatalf("idempotent SaveAvatar failed: %v", err)
	}
	if dup.Updated || dup.Revision != revAfterFirst || dup.ContentType != "image/png" || dup.SizeBytes != int64(len(pngBytes)) {
		t.Fatalf("unexpected idempotent result: %+v", dup)
	}

	// 5) 写入不同合法图片（GIF）应覆盖缓存并递增 revision。
	replaced, err := s.SaveAvatar(ctx, "synthetic", AvatarWrite{DataBase64: avatarGIF})
	if err != nil {
		t.Fatalf("replace avatar failed: %v", err)
	}
	if !replaced.Updated || replaced.Revision != revAfterFirst+1 || replaced.ContentType != "image/gif" {
		t.Fatalf("unexpected replace result: %+v", replaced)
	}
	data, kind, err = s.Avatar(ctx, "synthetic")
	if err != nil {
		t.Fatalf("read replaced avatar failed: %v", err)
	}
	gifBytes, err := DecodeAvatar(avatarGIF)
	if err != nil {
		t.Fatal(err)
	}
	if kind != "image/gif" || !bytes.Equal(data, gifBytes) {
		t.Fatalf("replaced avatar mismatch: kind=%q", kind)
	}

	// 6) 清空 avatarUrl 必然清除旧缓存。
	loaded, err := s.Get(ctx, "synthetic")
	if err != nil {
		t.Fatal(err)
	}
	clearWrite := loaded.Write
	clearWrite.AvatarURL = ""
	cleared, err := s.Save(ctx, "synthetic", clearWrite)
	if err != nil || len(cleared.AvatarData) != 0 {
		t.Fatalf("clearing avatarUrl retained stale cache: len=%d err=%v", len(cleared.AvatarData), err)
	}
	if _, _, err := s.Avatar(ctx, "synthetic"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Avatar after clear = %v, want ErrNotFound", err)
	}
}
