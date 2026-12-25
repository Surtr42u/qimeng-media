package httpapi

// 推荐偏好端点（ADR-0060 v2 三模式 + 旧 9 字段平滑兼容）测试：
//   - GET 无记录回显默认 smart 模式与过渡期代表性数值；
//   - PUT 合法 mode（smart/focused/explore）持久化并在 GET 准确回读；
//   - PUT 非法 mode 返回 400 INVALID_PARAM；
//   - 旧客户端仅提交旧 9 权重 JSON（未传 mode）或库内存量旧 9 字段 JSON 均平滑映射不 500。

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// getPrefs 读取推荐偏好。
func getPrefs(t *testing.T, env *testEnv) gen.RecommendPrefs {
	t.Helper()
	resp := env.do(t, http.MethodGet, "/api/v1/recommendations/prefs", "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("读取偏好期望 200，得到 %d", resp.StatusCode)
	}
	var prefs gen.RecommendPrefs
	if err := json.NewDecoder(resp.Body).Decode(&prefs); err != nil {
		t.Fatalf("解析偏好失败: %v", err)
	}
	return prefs
}

// TestRecommendationPrefsDefault：无记录时返回默认 mode=smart，并附带兼容旧客户端的 9 个非空浮点字段。
func TestRecommendationPrefsDefault(t *testing.T) {
	env := newTestEnv(t)
	p := getPrefs(t, env)
	if p.Mode == nil || *p.Mode != gen.RecommendModeSmart {
		t.Fatalf("默认 mode 期望 smart，得到 %+v", p.Mode)
	}
	if p.TagRelevance == nil || p.TagCollection == nil || p.Engagement == nil ||
		p.Recency == nil || p.LikeScore == nil || p.Discovery == nil ||
		p.Freshness == nil || p.BrowseDepth == nil || p.MaxRandom == nil {
		t.Fatalf("过渡期兼容字段应全部非空：%+v", p)
	}
}

// TestRecommendationPrefsModePutRoundtrip：PUT 合法 mode 往返一致，非法 mode 返回 400。
func TestRecommendationPrefsModePutRoundtrip(t *testing.T) {
	env := newTestEnv(t)
	for _, want := range []gen.RecommendMode{gen.RecommendModeFocused, gen.RecommendModeExplore, gen.RecommendModeSmart} {
		resp := env.do(t, http.MethodPut, "/api/v1/recommendations/prefs", `{"mode":"`+string(want)+`"}`)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("PUT mode=%s 期望 204，得到 %d", want, resp.StatusCode)
		}
		got := getPrefs(t, env)
		if got.Mode == nil || *got.Mode != want {
			t.Fatalf("回读 mode 期望 %s，得到 %+v", want, got.Mode)
		}
	}

	for _, bad := range []string{`{"mode":""}`, `{"mode":"turbo"}`} {
		resp := env.do(t, http.MethodPut, "/api/v1/recommendations/prefs", bad)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("非法 mode=%s 期望 400，得到 %d", bad, resp.StatusCode)
		}
	}
}

// TestRecommendationPrefsLegacyNineFieldsCompat：
// 锁定旧客户端仅提交旧 9 字段 JSON 与存量 kv_settings 旧 9 字段读取的平滑映射兼容（绝不 500）。
func TestRecommendationPrefsLegacyNineFieldsCompat(t *testing.T) {
	env := newTestEnv(t)

	cases := []struct {
		name string
		body string
		want gen.RecommendMode
	}{
		{
			name: "legacy_explore_high_discovery",
			body: `{"tagRelevance":0.15,"tagCollection":0.10,"engagement":0.05,"recency":0.05,"likeScore":0.03,"discovery":0.35,"freshness":0.10,"browseDepth":0.02,"maxRandom":0.30}`,
			want: gen.RecommendModeExplore,
		},
		{
			name: "legacy_focused_high_engagement",
			body: `{"tagRelevance":0.25,"tagCollection":0.15,"engagement":0.20,"recency":0.15,"likeScore":0.05,"discovery":0.10,"freshness":0.05,"browseDepth":0.05,"maxRandom":0.20}`,
			want: gen.RecommendModeFocused,
		},
		{
			name: "legacy_smart_balanced",
			body: `{"tagRelevance":0.22,"tagCollection":0.15,"engagement":0.10,"recency":0.15,"likeScore":0.05,"discovery":0.20,"freshness":0.05,"browseDepth":0.03,"maxRandom":0.30}`,
			want: gen.RecommendModeSmart,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := env.do(t, http.MethodPut, "/api/v1/recommendations/prefs", tc.body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("旧 9 字段 PUT 期望 204，得到 %d", resp.StatusCode)
			}
			got := getPrefs(t, env)
			if got.Mode == nil || *got.Mode != tc.want {
				t.Fatalf("旧 9 字段映射期望 %s，得到 %+v", tc.want, got.Mode)
			}
		})
	}

	// 模拟升级前存量库中直接留存的旧 9 字段 JSON（不含 mode）：GET 与推荐流均平滑映射不 500。
	legacyStored := `{"discovery":0.40,"maxRandom":0.45}`
	if err := env.q.UpsertSetting(context.Background(), db.UpsertSettingParams{
		Key:       settingKeyRecommendPrefs,
		Value:     legacyStored,
		UpdatedAt: store.FormatTimestamp(env.clock.Now()),
	}); err != nil {
		t.Fatalf("写入存量旧偏好失败: %v", err)
	}
	got := getPrefs(t, env)
	if got.Mode == nil || *got.Mode != gen.RecommendModeExplore {
		t.Fatalf("存量旧 JSON 应平滑映射为 explore，得到 %+v", got.Mode)
	}
	if items := recList(t, env, "?seed=1"); len(items) != 3 {
		t.Fatalf("存量旧 JSON 下拉取推荐流期望 3 条，得到 %d", len(items))
	}
}
