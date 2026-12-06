package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"qimeng-media/server/internal/creatorprofile"
)

func readCreatorProfile(t *testing.T, env *testEnv, path string) creatorprofile.Profile {
	t.Helper()
	response := env.do(t, http.MethodGet, path, "")
	defer closeBody(response)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("read profile: status %d", response.StatusCode)
	}
	var profile creatorprofile.Profile
	if err := decodeBody(response, &profile); err != nil {
		t.Fatal(err)
	}
	return profile
}

func TestCreatorAvatarProxyIsNotCachedAcrossProfileChanges(t *testing.T) {
	env := newTestEnv(t)
	code, author := env.createAuthor(t, "profile_avatar_cache")
	if code != http.StatusOK || author.Id == nil {
		t.Fatalf("create author: status %d", code)
	}
	// 空头像只走本地合成数据，不访问外站；成功与失败均使用相同代理缓存策略。
	response := env.do(t, http.MethodGet, "/api/v1/authors/"+*author.Id+"/profile/avatar", "")
	defer closeBody(response)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("empty avatar: status %d", response.StatusCode)
	}
	if got := response.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("mutable avatar must bypass HTTP cache: got %q", got)
	}
}

func TestCreatorProfileRequiredFieldsDoNotEraseStoredData(t *testing.T) {
	env := newTestEnv(t)
	code, author := env.createAuthor(t, "profile_presence")
	if code != http.StatusOK || author.Id == nil {
		t.Fatalf("create author: status %d", code)
	}
	path := "/api/v1/authors/" + *author.Id + "/profile"
	empty := readCreatorProfile(t, env, path)
	body := map[string]any{
		"revision": empty.Revision, "nickname": "人工昵称", "biography": "保留人工简介",
		"avatarUrl": "https://example.org/avatar.png", "homepageUrl": "https://example.org/creator",
		"evidenceUrls": []string{"https://example.org/about"}, "status": "candidate",
		"autoRefresh": false, "feedUrl": "", "trackUpdates": false,
	}
	put := func(t *testing.T, payload map[string]any, expected int) {
		t.Helper()
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		response := env.do(t, http.MethodPut, path, string(encoded))
		defer closeBody(response)
		if response.StatusCode != expected {
			t.Fatalf("put profile: status %d, want %d", response.StatusCode, expected)
		}
	}
	put(t, body, http.StatusOK)
	saved := readCreatorProfile(t, env, path)
	body["revision"] = saved.Revision
	for _, field := range []string{"revision", "nickname", "biography", "avatarUrl", "homepageUrl", "evidenceUrls", "status", "autoRefresh", "feedUrl", "trackUpdates"} {
		for _, mode := range []string{"missing", "null"} {
			t.Run(field+"/"+mode, func(t *testing.T) {
				bad := make(map[string]any, len(body))
				for key, value := range body {
					bad[key] = value
				}
				if mode == "missing" {
					delete(bad, field)
				} else {
					bad[field] = nil
				}
				put(t, bad, http.StatusBadRequest)
				if got := readCreatorProfile(t, env, path); !reflect.DeepEqual(got, saved) {
					t.Fatalf("invalid request modified profile: got %+v, want %+v", got, saved)
				}
			})
		}
	}
	// 显式提供空字符串、false、[] 才是用户要求清空，不能被 presence 校验误拒。
	put(t, map[string]any{
		"revision": saved.Revision, "nickname": "", "biography": "", "avatarUrl": "", "homepageUrl": "",
		"evidenceUrls": []string{}, "status": "empty", "autoRefresh": false, "feedUrl": "", "trackUpdates": false,
	}, http.StatusOK)
	cleared := readCreatorProfile(t, env, path)
	if cleared.Nickname != "" || cleared.Biography != "" || cleared.AvatarURL != "" || cleared.HomepageURL != "" ||
		len(cleared.EvidenceURLs) != 0 || cleared.Status != "empty" || cleared.AutoRefresh || cleared.TrackUpdates || cleared.FeedURL != "" {
		t.Fatalf("explicit clear did not apply: %+v", cleared)
	}
}

func TestCreatorProfileRemarkRoundTripAndLimit(t *testing.T) {
	env := newTestEnv(t)
	code, author := env.createAuthor(t, "profile_remark")
	if code != http.StatusOK || author.Id == nil {
		t.Fatalf("create author: status %d", code)
	}
	path := "/api/v1/authors/" + *author.Id + "/profile"
	empty := readCreatorProfile(t, env, path)
	base := map[string]any{
		"nickname": "", "biography": "", "avatarUrl": "", "homepageUrl": "",
		"evidenceUrls": []string{}, "status": "empty", "autoRefresh": false,
		"feedUrl": "", "trackUpdates": false,
	}
	put := func(t *testing.T, revision int64, remark any, expected int) {
		t.Helper()
		payload := make(map[string]any, len(base)+2)
		for key, value := range base {
			payload[key] = value
		}
		payload["revision"] = revision
		if remark != nil {
			payload["remark"] = remark
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		response := env.do(t, http.MethodPut, path, string(encoded))
		defer closeBody(response)
		if response.StatusCode != expected {
			t.Fatalf("put profile: status %d, want %d", response.StatusCode, expected)
		}
	}
	const special = "作者已退圈，X/Patreon 官方账号已删除，身份证据仅存 Wayback 存档"
	put(t, empty.Revision, special, http.StatusOK)
	saved := readCreatorProfile(t, env, path)
	if saved.Remark != special {
		t.Fatalf("roundtrip remark: got %q, want %q", saved.Remark, special)
	}
	// 省略 remark 的旧客户端保存其他字段时不能清空备注。
	put(t, saved.Revision, nil, http.StatusOK)
	kept := readCreatorProfile(t, env, path)
	if kept.Remark != special {
		t.Fatalf("omitted remark cleared: got %q, want %q", kept.Remark, special)
	}
	// 显式空字符串才是用户要求清空。
	put(t, kept.Revision, "", http.StatusOK)
	cleared := readCreatorProfile(t, env, path)
	if cleared.Remark != "" {
		t.Fatalf("explicit empty remark not cleared: got %q", cleared.Remark)
	}
	// 500 个 rune 合法，501 个拒绝且不写入。
	maxRunes := strings.Repeat("备", 500)
	put(t, cleared.Revision, maxRunes, http.StatusOK)
	full := readCreatorProfile(t, env, path)
	if full.Remark != maxRunes {
		t.Fatalf("max-length remark roundtrip failed: got %d runes", len([]rune(full.Remark)))
	}
	put(t, full.Revision, strings.Repeat("备", 501), http.StatusBadRequest)
	unchanged := readCreatorProfile(t, env, path)
	if !reflect.DeepEqual(unchanged, full) {
		t.Fatalf("overlong remark modified profile: got %+v, want %+v", unchanged, full)
	}
}

func TestCreatorProfileAvatarOfflineCacheHTTP(t *testing.T) {
	const testAvatarPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII="
	pngBytes, err := base64.StdEncoding.DecodeString(testAvatarPNG)
	if err != nil {
		t.Fatal(err)
	}
	env := newTestEnv(t)
	code, author := env.createAuthor(t, "profile_avatar_offline")
	if code != http.StatusOK || author.Id == nil {
		t.Fatalf("create author: status %d", code)
	}
	profilePath := "/api/v1/authors/" + *author.Id + "/profile"
	avatarPath := profilePath + "/avatar"

	// 1) 未配置 avatarUrl、不存在作者、缺字段、非法 MIME、超 2 MiB、超 3 MiB 包体均拒绝。
	for _, tc := range []struct {
		name   string
		path   string
		body   string
		status int
	}{
		{"empty_avatar_url", avatarPath, `{"avatarDataBase64":"` + testAvatarPNG + `"}`, http.StatusBadRequest},
		{"missing_author", "/api/v1/authors/no_such_author/profile/avatar", `{"avatarDataBase64":"` + testAvatarPNG + `"}`, http.StatusNotFound},
		{"missing_field", avatarPath, `{}`, http.StatusBadRequest},
		{"null_field", avatarPath, `{"avatarDataBase64":null}`, http.StatusBadRequest},
		{"invalid_mime", avatarPath, `{"avatarDataBase64":"PGh0bWw+"}`, http.StatusBadRequest},
		{"over_2mib_base64", avatarPath, `{"avatarDataBase64":"` + strings.Repeat("A", 2796205) + `"}`, http.StatusBadRequest},
		{"over_3mib_body", avatarPath, `{"avatarDataBase64":"` + strings.Repeat("A", (3<<20)+64) + `"}`, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := env.do(t, http.MethodPut, tc.path, tc.body)
			defer closeBody(resp)
			if resp.StatusCode != tc.status {
				t.Fatalf("PUT %s = %d, want %d", tc.path, resp.StatusCode, tc.status)
			}
		})
	}

	// 2) 保存不可达的 .invalid 来源地址（模拟 fake-IP/禁外网环境）。
	avatarURL := "https://example.invalid/avatar.png"
	initial := readCreatorProfile(t, env, profilePath)
	saveProfile := func(t *testing.T, rev int64, url string, bio string) creatorprofile.Profile {
		t.Helper()
		payload, err := json.Marshal(map[string]any{
			"revision": rev, "nickname": "离线头像测试", "biography": bio,
			"avatarUrl": url, "homepageUrl": "", "evidenceUrls": []string{},
			"status": "candidate", "autoRefresh": false, "feedUrl": "", "trackUpdates": false,
		})
		if err != nil {
			t.Fatal(err)
		}
		resp := env.do(t, http.MethodPut, profilePath, string(payload))
		defer closeBody(resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT profile = %d, want 200", resp.StatusCode)
		}
		var out creatorprofile.Profile
		if err := decodeBody(resp, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	saved := saveProfile(t, initial.Revision, avatarURL, "初版简介")

	mustJSON := func(t *testing.T, v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// expectedAvatarUrl / expectedRevision 不匹配返回 409。
	resp := env.do(t, http.MethodPut, avatarPath, mustJSON(t, map[string]any{
		"avatarDataBase64":  testAvatarPNG,
		"expectedAvatarUrl": "https://example.invalid/other.png",
	}))
	closeBody(resp)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("mismatched expectedAvatarUrl = %d, want 409", resp.StatusCode)
	}
	resp = env.do(t, http.MethodPut, avatarPath, mustJSON(t, map[string]any{
		"avatarDataBase64": testAvatarPNG,
		"expectedRevision": saved.Revision + 10,
	}))
	closeBody(resp)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("mismatched expectedRevision = %d, want 409", resp.StatusCode)
	}

	// 3) 写入离线缓存成功，GET /profile/avatar 直接返回 200 + image/png，GET /profile 不含图片正文。
	putResp := env.do(t, http.MethodPut, avatarPath, mustJSON(t, map[string]any{
		"avatarDataBase64":  testAvatarPNG,
		"expectedAvatarUrl": avatarURL,
		"expectedRevision":  saved.Revision,
	}))
	defer closeBody(putResp)
	if putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT avatar = %d, want 200", putResp.StatusCode)
	}
	var writeRes creatorprofile.AvatarWriteResult
	if err := decodeBody(putResp, &writeRes); err != nil {
		t.Fatal(err)
	}
	if !writeRes.Updated || writeRes.Revision != saved.Revision+1 || writeRes.AvatarURL != avatarURL ||
		writeRes.ContentType != "image/png" || writeRes.SizeBytes != int64(len(pngBytes)) || writeRes.AuthorID != *author.Id {
		t.Fatalf("unexpected PUT avatar result: %+v", writeRes)
	}

	getAvatar := env.do(t, http.MethodGet, avatarPath, "")
	defer closeBody(getAvatar)
	gotBytes, err := io.ReadAll(getAvatar.Body)
	if err != nil {
		t.Fatal(err)
	}
	if getAvatar.StatusCode != http.StatusOK || getAvatar.Header.Get("Content-Type") != "image/png" ||
		getAvatar.Header.Get("X-Content-Type-Options") != "nosniff" || getAvatar.Header.Get("Cache-Control") != "no-store" ||
		!bytes.Equal(gotBytes, pngBytes) {
		t.Fatalf("GET avatar mismatch: status=%d ct=%q len=%d", getAvatar.StatusCode, getAvatar.Header.Get("Content-Type"), len(gotBytes))
	}

	getProfile := env.do(t, http.MethodGet, profilePath, "")
	defer closeBody(getProfile)
	rawProfile, err := io.ReadAll(getProfile.Body)
	if err != nil {
		t.Fatal(err)
	}
	if getProfile.StatusCode != http.StatusOK || strings.Contains(string(rawProfile), "avatarData") || strings.Contains(string(rawProfile), testAvatarPNG) {
		t.Fatalf("GET profile exposed avatar data: status=%d", getProfile.StatusCode)
	}

	// 4) 重复写入相同字节保持幂等（updated=false，revision 不递增）。
	dupResp := env.do(t, http.MethodPut, avatarPath, mustJSON(t, map[string]any{
		"avatarDataBase64":  testAvatarPNG,
		"expectedAvatarUrl": avatarURL,
		"expectedRevision":  writeRes.Revision,
	}))
	defer closeBody(dupResp)
	if dupResp.StatusCode != http.StatusOK {
		t.Fatalf("idempotent PUT avatar = %d, want 200", dupResp.StatusCode)
	}
	var dupRes creatorprofile.AvatarWriteResult
	if err := decodeBody(dupResp, &dupRes); err != nil {
		t.Fatal(err)
	}
	if dupRes.Updated || dupRes.Revision != writeRes.Revision {
		t.Fatalf("expected idempotent result, got %+v", dupRes)
	}

	// 5) 改简介保留缓存；改换 avatarUrl 清除旧缓存；清空 avatarUrl 后 GET 返回 404。
	edited := saveProfile(t, dupRes.Revision, avatarURL, "更新简介但保留头像源")
	stillCached := env.do(t, http.MethodGet, avatarPath, "")
	closeBody(stillCached)
	if stillCached.StatusCode != http.StatusOK {
		t.Fatalf("avatar cache lost after biography edit: status %d", stillCached.StatusCode)
	}

	switched := saveProfile(t, edited.Revision, "https://example.invalid/avatar-v2.png", "改换头像源")
	afterSwitch := env.do(t, http.MethodGet, avatarPath, "")
	closeBody(afterSwitch)
	if afterSwitch.StatusCode == http.StatusOK {
		t.Fatalf("stale avatar cache survived avatarUrl change: status %d", afterSwitch.StatusCode)
	}

	_ = saveProfile(t, switched.Revision, "", "清空头像源")
	afterClear := env.do(t, http.MethodGet, avatarPath, "")
	closeBody(afterClear)
	if afterClear.StatusCode != http.StatusNotFound {
		t.Fatalf("GET avatar after clear = %d, want 404", afterClear.StatusCode)
	}
}
