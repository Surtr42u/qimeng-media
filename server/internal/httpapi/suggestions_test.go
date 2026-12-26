package httpapi

// suggestions_test.go：搜索框补全与空态推荐端点（GET /api/v1/search/suggestions，T-05 / ADR-0060）测试。
// 锁定口径：
//   - 6 维候选（source/character/cosAuthor/cosWork/author/tag）；
//   - 三阶相关度排序（精确 > 前缀 > 子串 → log1p(assetCount) 热度 → 字符短优先 + 字典序）；
//   - 标签跨 video/image 同名合并去重且输入补全含隐标签；
//   - 精确/前缀命中父标签时自动补入 2–4 个高频子集（携带 parentName）；
//   - 空态 recommend=true 70%/30% 加权抽样与默认 10 条混入 2–3 条可见标签/子集控比。

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	"qimeng-media/server/internal/authoring"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// suggRow 补全候选的测试视图（含可选 parentName 便于断言）。
type suggRow struct {
	Type       string  `json:"type"`
	Name       string  `json:"name"`
	ParentName *string `json:"parentName,omitempty"`
}

// getSuggestions 请求补全端点并解码 items。
func getSuggestions(t *testing.T, env *testEnv, query string) []suggRow {
	t.Helper()
	resp := env.do(t, http.MethodGet, "/api/v1/search/suggestions"+query, "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("suggestions%s 期望 200，得到 %d", query, resp.StatusCode)
	}
	var page struct {
		Items []suggRow `json:"items"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
		t.Fatalf("解析 suggestions 响应失败: %v", err)
	}
	return page.Items
}

// seedSuggestionFixture 基础 5 维补全语料。
func seedSuggestionFixture(t *testing.T, env *testEnv) {
	t.Helper()
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())
	a, b, c := testFiles[0], testFiles[1], testFiles[2]

	upsert := func(assetID, rel, name, mediaType string, size int64, mtime, source string) {
		t.Helper()
		p := db.UpsertAssetParams{
			AssetID: assetID, LibraryID: env.libID, RelPath: rel,
			FileName: name, MediaType: mediaType, SizeBytes: size, Mtime: mtime,
			Source:    sql.NullString{String: source, Valid: source != ""},
			CreatedAt: now, UpdatedAt: now,
		}
		if _, err := env.q.UpsertAsset(ctx, p); err != nil {
			t.Fatalf("UpsertAsset %s 失败: %v", rel, err)
		}
	}
	upsert(a.id, a.relPath, a.name, a.mediaType, a.size, a.mtime, "AB")
	upsert(b.id, b.relPath, b.name, b.mediaType, b.size, b.mtime, "AB")
	if _, err := env.conn.Exec("UPDATE assets SET cos_work = ? WHERE asset_id = ?", "作品W", b.id); err != nil {
		t.Fatalf("写 cos_work 失败: %v", err)
	}

	newAuthor := func(display, typ string) string {
		t.Helper()
		id := authoring.GenerateAuthorID(display)
		if typ == authoring.AuthorTypeCos {
			id = authoring.GenerateCosAuthorID(display)
		}
		if err := env.q.UpsertAuthor(ctx, db.UpsertAuthorParams{
			ID: id, DisplayName: display, Type: typ, CreatedAt: now,
		}); err != nil {
			t.Fatalf("UpsertAuthor %s 失败: %v", display, err)
		}
		return id
	}
	link := func(assetID, authorID string) {
		t.Helper()
		if err := env.q.AddAssetAuthor(ctx, db.AddAssetAuthorParams{AssetID: assetID, AuthorID: authorID}); err != nil {
			t.Fatalf("AddAssetAuthor 失败: %v", err)
		}
	}
	char := func(assetID, name string) {
		t.Helper()
		if err := env.q.AddAssetCharacter(ctx, db.AddAssetCharacterParams{AssetID: assetID, CharacterName: name}); err != nil {
			t.Fatalf("AddAssetCharacter 失败: %v", err)
		}
	}

	link(a.id, newAuthor("ZZAB", authoring.AuthorTypeRegular))
	link(a.id, newAuthor("DVA", authoring.AuthorTypeRegular))
	link(b.id, newAuthor("X酱", authoring.AuthorTypeCos))
	newAuthor("幽灵作者", authoring.AuthorTypeRegular) // 只建行不挂资产

	char(a.id, "XABCD")
	char(a.id, "天使")
	char(b.id, "DVA")

	for i := 1; i <= 12; i++ {
		display := "补全作者" + string([]byte{byte('0' + i/10), byte('0' + i%10)})
		link(c.id, newAuthor(display, authoring.AuthorTypeRegular))
	}
}

// TestSearchSuggestionsFiveDimsAndOrdering：五维各自命中、大小写不敏感、
// 同维去重、跨维同名保留、三阶排序、无文件作者不出现。
func TestSearchSuggestionsFiveDimsAndOrdering(t *testing.T) {
	env := newTestEnv(t)
	seedSuggestionFixture(t, env)

	got := getSuggestions(t, env, "?q=ab")
	want := []suggRow{{Type: "source", Name: "AB"}, {Type: "author", Name: "ZZAB"}, {Type: "character", Name: "XABCD"}}
	if len(got) != len(want) {
		t.Fatalf("q=ab 应 3 条，得到 %v", got)
	}
	for i := range want {
		if got[i].Type != want[i].Type || got[i].Name != want[i].Name || got[i].ParentName != nil {
			t.Fatalf("q=ab 第 %d 条 = %+v, want %+v", i, got[i], want[i])
		}
	}
	if got = getSuggestions(t, env, "?q=AB"); len(got) != 3 {
		t.Fatalf("q=AB 应同样 3 条（大小写不敏感），得到 %v", got)
	}

	got = getSuggestions(t, env, "?q=dva")
	if len(got) != 2 {
		t.Fatalf("q=dva 应 2 条（author+character 同名），得到 %v", got)
	}
	seen := map[string]bool{}
	for _, r := range got {
		seen[r.Type+"|"+r.Name] = true
	}
	if !seen["author|DVA"] || !seen["character|DVA"] {
		t.Fatalf("q=dva 应含 author 与 character 两条 DVA，得到 %v", got)
	}

	if got = getSuggestions(t, env, "?q="+percentEncode("天使")); len(got) != 1 || got[0].Type != "character" {
		t.Fatalf("q=天使 应命中角色维，得到 %v", got)
	}
	if got = getSuggestions(t, env, "?q="+percentEncode("x酱")); len(got) != 1 || got[0].Type != "cosAuthor" || got[0].Name != "X酱" {
		t.Fatalf("q=x酱 应命中 COS 作者维，得到 %v", got)
	}
	if got = getSuggestions(t, env, "?q="+percentEncode("作品")); len(got) != 1 || got[0].Type != "cosWork" || got[0].Name != "作品W" {
		t.Fatalf("q=作品 应命中 COS 作品维，得到 %v", got)
	}
	if got = getSuggestions(t, env, "?q="+percentEncode("幽灵")); len(got) != 0 {
		t.Fatalf("无文件作者不应出现在补全，得到 %v", got)
	}
}

// TestSearchSuggestionsTagDedupParentChildAndHidden：
// 锁定 T-05 第 6 维 tag 补全：跨 video/image 同名合并去重、隐标签输入可命中、
// 精确/前缀命中父标签时自动补入 2–4 个高频子集并附带 parentName。
func TestSearchSuggestionsTagDedupParentChildAndHidden(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	now := store.FormatTimestamp(env.clock.Now())
	a, b, c := testFiles[0], testFiles[1], testFiles[2]

	// 跨 video/image 双池建同名父标签「丝袜」，并在 image 池挂 3 个子标签 + 1 个隐标签，另建 1 个 0 资产标签。
	addTag := func(id, scope, name, parentID string, hidden int64) {
		t.Helper()
		_, err := env.q.CreateScopedTag(ctx, db.CreateScopedTagParams{
			ID: id, Scope: scope, Name: name,
			ParentID:  sql.NullString{String: parentID, Valid: parentID != ""},
			Hidden:    hidden,
			CreatedAt: now,
		})
		if err != nil {
			t.Fatalf("CreateScopedTag(%s) 失败: %v", id, err)
		}
	}
	bindTag := func(assetID, tagID string) {
		t.Helper()
		if err := env.q.AddAssetTag(ctx, db.AddAssetTagParams{
			AssetID: assetID, TagID: tagID, CreatedAt: now, Origin: store.OriginClient,
		}); err != nil {
			t.Fatalf("AddAssetTag(%s,%s) 失败: %v", assetID, tagID, err)
		}
	}

	addTag("v-stocking", "video", "丝袜", "", 0)
	addTag("i-stocking", "image", "丝袜", "", 0)
	addTag("i-black", "image", "黑丝", "i-stocking", 0)
	addTag("i-white", "image", "白丝", "i-stocking", 0)
	addTag("i-hidden", "image", "隐藏专用", "", 1)
	addTag("i-unused", "image", "丝袜空标", "", 0) // 无关联资产，不应出现

	bindTag(c.id, "v-stocking")
	bindTag(a.id, "i-stocking")
	bindTag(b.id, "i-stocking")
	bindTag(a.id, "i-black")
	bindTag(b.id, "i-black") // 黑丝=2资产（高频）
	bindTag(a.id, "i-white") // 白丝=1资产
	bindTag(a.id, "i-hidden")

	// 搜「丝袜」：video+image 同名去重为 1 条顶级「丝袜」（parentName==nil），
	// 并自动展开子集「黑丝」「白丝」（均携带 parentName="丝袜"，且按资产数 黑丝 在 白丝 前）。
	got := getSuggestions(t, env, "?q="+percentEncode("丝袜"))
	if len(got) != 3 {
		t.Fatalf("q=丝袜 期望 3 条（丝袜 + 展开黑丝/白丝），得到 %+v", got)
	}
	if got[0].Type != "tag" || got[0].Name != "丝袜" || got[0].ParentName != nil {
		t.Fatalf("首条应为去重后的顶级标签丝袜（parentName=nil），得到 %+v", got[0])
	}
	if got[1].Type != "tag" || got[1].Name != "黑丝" || got[1].ParentName == nil || *got[1].ParentName != "丝袜" {
		t.Fatalf("次条应为高频子集黑丝（parentName=丝袜），得到 %+v", got[1])
	}
	if got[2].Type != "tag" || got[2].Name != "白丝" || got[2].ParentName == nil || *got[2].ParentName != "丝袜" {
		t.Fatalf("第三条应为子集白丝（parentName=丝袜），得到 %+v", got[2])
	}

	// 隐标签在输入补全中应照常可搜到。
	gotHidden := getSuggestions(t, env, "?q="+percentEncode("隐藏"))
	if len(gotHidden) != 1 || gotHidden[0].Type != "tag" || gotHidden[0].Name != "隐藏专用" {
		t.Fatalf("隐标签应在输入补全命中，得到 %+v", gotHidden)
	}
}

// TestRankSuggestionCandidatesThreeTier：纯函数锁定三阶相关度排序：
// 精确匹配恒压前缀匹配，前缀匹配恒压高热度子串匹配；同级按 log1p(assetCount) 降序，再按短名与字典序。
func TestRankSuggestionCandidatesThreeTier(t *testing.T) {
	rows := []db.ListSearchSuggestionCandidatesRow{
		{SuggestionType: "tag", Name: "超长高热子串abc词", AssetCount: 500},
		{SuggestionType: "source", Name: "abc前缀低热", AssetCount: 2},
		{SuggestionType: "character", Name: "abc前缀高热", AssetCount: 50},
		{SuggestionType: "author", Name: "ABC", AssetCount: 1},
		{SuggestionType: "tag", Name: "短子串abc", AssetCount: 500},
	}
	ranked := rankSuggestionCandidates(rows, "abc")
	wantOrder := []string{"ABC", "abc前缀高热", "abc前缀低热", "短子串abc", "超长高热子串abc词"}
	if len(ranked) != len(wantOrder) {
		t.Fatalf("条数不符: %+v", ranked)
	}
	for i, want := range wantOrder {
		if ranked[i].name != want {
			t.Fatalf("第 %d 位期望 %s，得到 %s（全序 %+v）", i, want, ranked[i].name, ranked)
		}
	}
}

// TestSearchSuggestionsLimit：默认上限 10、limit 覆写、越界 400。
func TestSearchSuggestionsLimit(t *testing.T) {
	env := newTestEnv(t)
	seedSuggestionFixture(t, env)

	q := "?q=" + percentEncode("补全作者")
	got := getSuggestions(t, env, q)
	if len(got) != 10 {
		t.Fatalf("默认应返回 10 条，得到 %d", len(got))
	}
	for i, r := range got {
		wantName := "补全作者" + string([]byte{byte('0' + (i+1)/10), byte('0' + (i+1)%10)})
		if r.Name != wantName || r.Type != "author" {
			t.Fatalf("默认第 %d 条 = %v, want %s", i, r, wantName)
		}
	}
	if got = getSuggestions(t, env, q+"&limit=12"); len(got) != 12 {
		t.Fatalf("limit=12 应返回 12 条，得到 %d", len(got))
	}
	if got = getSuggestions(t, env, q+"&limit=3"); len(got) != 3 || got[2].Name != "补全作者03" {
		t.Fatalf("limit=3 应返回前 3 条，得到 %v", got)
	}
	resp := env.do(t, http.MethodGet, "/api/v1/search/suggestions"+q+"&limit=51", "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("limit=51 期望 400，得到 %d", resp.StatusCode)
	}
}

// TestSearchSuggestionsEmptyQ：空 q / 纯空白 q → 空列表（协议口径）。
func TestSearchSuggestionsEmptyQ(t *testing.T) {
	env := newTestEnv(t)
	seedSuggestionFixture(t, env)
	for _, query := range []string{"?q=", "?q=%20%09"} {
		got := getSuggestions(t, env, query)
		if len(got) != 0 {
			t.Fatalf("%s 应返回空列表，得到 %v", query, got)
		}
	}
}

// TestSearchSuggestionsRecommendRandom：recommend=true 且 q 为空 → 6 维加权推荐模式。
func TestSearchSuggestionsRecommendRandom(t *testing.T) {
	env := newTestEnv(t)
	seedSuggestionFixture(t, env)

	got := getSuggestions(t, env, "?q=&recommend=true")
	if len(got) != 10 {
		t.Fatalf("默认 limit 下推荐应返回 10 条，得到 %d", len(got))
	}
	legal := map[string]bool{"source": true, "character": true, "cosAuthor": true, "cosWork": true, "author": true, "tag": true}
	seen := map[string]bool{}
	for _, r := range got {
		if !legal[r.Type] {
			t.Fatalf("空态推荐出现非法 type %q（%v）", r.Type, r)
		}
		key := strings.ToLower(r.Name)
		if seen[key] {
			t.Fatalf("空态推荐应跨维大小写不敏感去重，重复词 %s（%v）", r.Name, got)
		}
		seen[key] = true
		if r.Name == "幽灵作者" {
			t.Fatalf("无文件作者不应进入空态推荐池，得到 %v", got)
		}
	}

	// seedSuggestionFixture 同时有 author|DVA 与 character|DVA，空态跨维去重后 DVA 仅保留 1 条（共 19 条唯一词）。
	got = getSuggestions(t, env, "?q=&recommend=true&limit=50")
	wantNames := map[string]bool{
		"ab": true, "xabcd": true, "天使": true, "dva": true,
		"x酱": true, "作品w": true, "zzab": true,
	}
	for i := 1; i <= 12; i++ {
		wantNames["补全作者"+string([]byte{byte('0' + i/10), byte('0' + i%10)})] = true
	}
	if len(got) != len(wantNames) {
		t.Fatalf("limit=50 跨维去重后应返回 %d 条唯一候选，得到 %d（%v）", len(wantNames), len(got), got)
	}
	for _, r := range got {
		key := strings.ToLower(r.Name)
		if !wantNames[key] {
			t.Fatalf("空态推荐出现口径外或重复候选 %s（%v）", r.Name, got)
		}
		delete(wantNames, key)
	}
	if len(wantNames) != 0 {
		t.Fatalf("空态推荐遗漏候选: %v", wantNames)
	}
}

// TestSelectWeightedEmptySuggestionsTagQuotaAndBias：
// 纯函数锁定空态推荐 2–3 条标签控比、隐藏标签不主动占坑、泛化顶层词压低以及 70%/30% 热度+冷门探索倾向。
func TestSelectWeightedEmptySuggestionsTagQuotaAndBias(t *testing.T) {
	nonTagPools := [][]weightedCandidate{
		buildNonTagPool(gen.SearchSuggestionTypeSource, []db.ListWeightedSourceSuggestionPoolRow{
			{Name: "热门出处", AssetCount: 100, OpenCount: 200},
			{Name: "中热出处", AssetCount: 15, OpenCount: 20},
			{Name: "冷门出处", AssetCount: 1, OpenCount: 0},
			{Name: "冷门出处2", AssetCount: 1, OpenCount: 0},
			{Name: "冷门出处3", AssetCount: 1, OpenCount: 0},
			{Name: "冷门出处4", AssetCount: 1, OpenCount: 0},
			{Name: "冷门出处5", AssetCount: 1, OpenCount: 0},
			{Name: "冷门出处6", AssetCount: 1, OpenCount: 0},
		}),
		buildNonTagPool(gen.SearchSuggestionTypeCharacter, []db.ListWeightedCharacterSuggestionPoolRow{
			{Name: "热门角色", AssetCount: 80, OpenCount: 180},
			{Name: "冷门角色1", AssetCount: 1, OpenCount: 0},
			{Name: "冷门角色2", AssetCount: 1, OpenCount: 0},
		}),
		buildNonTagPool(gen.SearchSuggestionTypeAuthor, []db.ListWeightedAuthorSuggestionPoolRow{
			{Name: "热门作者", AssetCount: 60, OpenCount: 120},
			{Name: "冷门作者1", AssetCount: 1, OpenCount: 0},
			{Name: "冷门作者2", AssetCount: 1, OpenCount: 0},
			{Name: "冷门作者3", AssetCount: 1, OpenCount: 0},
		}),
	}
	tagRows := []db.ListWeightedTagSuggestionPoolRow{
		{Name: "单人", ParentName: "", AssetCount: 100, OpenCount: 50, HasChildren: 0, Hidden: 0}, // 占全库 100% 的泛词
		{Name: "黑丝", ParentName: "丝袜", AssetCount: 25, OpenCount: 60, HasChildren: 0, Hidden: 0},
		{Name: "过膝靴", ParentName: "长靴", AssetCount: 12, OpenCount: 40, HasChildren: 0, Hidden: 0},
		{Name: "兔女郎", ParentName: "服装", AssetCount: 10, OpenCount: 30, HasChildren: 0, Hidden: 0},
		{Name: "白丝", ParentName: "丝袜", AssetCount: 8, OpenCount: 5, HasChildren: 0, Hidden: 0},
		{Name: "隐标签测试", ParentName: "", AssetCount: 20, OpenCount: 999, HasChildren: 0, Hidden: 1},
	}
	tagPool := buildTagPool(tagRows)

	hotSourceHits, coldSourceHits := 0, 0
	genericHits, specificChildHits := 0, 0
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		got := selectWeightedEmptySuggestions(nonTagPools, tagPool, 10, rng)
		if len(got) != 10 {
			t.Fatalf("seed=%d 期望 10 条，得到 %d", seed, len(got))
		}
		tagCount := 0
		for _, item := range got {
			if item.Type == gen.SearchSuggestionTypeTag {
				tagCount++
				if item.Name == "隐标签测试" {
					t.Fatalf("可见标签充足时隐标签不应在空态占坑: %+v", got)
				}
				if item.Name == "单人" {
					genericHits++
				}
				if item.Name == "黑丝" {
					specificChildHits++
				}
			}
			if item.Name == "热门出处" {
				hotSourceHits++
			}
			if item.Name == "冷门出处" {
				coldSourceHits++
			}
		}
		if tagCount < 2 || tagCount > 3 {
			t.Fatalf("seed=%d 默认 10 条应稳定混入 2–3 条标签，得到 %d（%+v）", seed, tagCount, got)
		}
	}
	if hotSourceHits <= coldSourceHits {
		t.Fatalf("70%%/30%% 加权应显著偏好热门项但仍保留冷门探索: hot=%d cold=%d", hotSourceHits, coldSourceHits)
	}
	if coldSourceHits == 0 {
		t.Fatal("30% 冷门探索未命中冷门项")
	}
	if specificChildHits <= genericHits {
		t.Fatalf("细分子集（黑丝）应显著多于占全库泛词（单人）: child=%d generic=%d", specificChildHits, genericHits)
	}

	// 验证 HTTP 端到端下标签/子集同样正确带 parentName 混入空态推荐。
	env := newTestEnv(t)
	seedSuggestionFixture(t, env)
	now := store.FormatTimestamp(env.clock.Now())
	for i := 0; i < 4; i++ {
		tagID := fmt.Sprintf("img-t-%d", i)
		if _, err := env.q.CreateScopedTag(context.Background(), db.CreateScopedTagParams{
			ID: tagID, Scope: "image", Name: fmt.Sprintf("空态标签%d", i), CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
		if err := env.q.AddAssetTag(context.Background(), db.AddAssetTagParams{
			AssetID: testFiles[0].id, TagID: tagID, CreatedAt: now, Origin: store.OriginClient,
		}); err != nil {
			t.Fatal(err)
		}
	}
	emptyGot := getSuggestions(t, env, "?q=&recommend=true")
	tagSeen := 0
	for _, r := range emptyGot {
		if r.Type == "tag" {
			tagSeen++
		}
	}
	if len(emptyGot) != 10 || tagSeen < 2 || tagSeen > 3 {
		t.Fatalf("HTTP 空态推荐应返回 10 条且含 2–3 条标签，得到 len=%d tags=%d (%+v)", len(emptyGot), tagSeen, emptyGot)
	}
}

// TestWeightedEmptySuggestionsMultiSignalAffinity：
// 纯函数锁定多信号权重方向：近 30 天互动显著高于陈旧历史打开、收藏/点赞显式偏好显著加权、
// 质量冷启动探索优先未看且有资产厚度（asset_count >= 2）的候选项而非 1 条孤立噪声。
func TestWeightedEmptySuggestionsMultiSignalAffinity(t *testing.T) {
	staleHot, _ := computeCandidateWeights(10, 20, 0, 0, 0)
	recentHot, _ := computeCandidateWeights(10, 10, 10, 0, 0)
	if recentHot <= staleHot {
		t.Fatalf("近 30 天互动应显著高于陈旧历史打开: recentHot=%.3f staleHot=%.3f", recentHot, staleHot)
	}

	plainHot, _ := computeCandidateWeights(10, 5, 2, 0, 0)
	favHot, _ := computeCandidateWeights(10, 5, 2, 3, 0)
	likeHot, _ := computeCandidateWeights(10, 5, 2, 0, 5)
	if favHot <= plainHot {
		t.Fatalf("收藏显式信号应显著抬升 hotWeight: favHot=%.3f plainHot=%.3f", favHot, plainHot)
	}
	if likeHot <= plainHot {
		t.Fatalf("点赞显式信号应显著抬升 hotWeight: likeHot=%.3f plainHot=%.3f", likeHot, plainHot)
	}

	_, oneOffCold := computeCandidateWeights(1, 0, 0, 0, 0)
	_, richCold := computeCandidateWeights(8, 0, 0, 0, 0)
	_, heavilyWatchedCold := computeCandidateWeights(8, 40, 20, 5, 10)
	if richCold <= oneOffCold {
		t.Fatalf("冷启动探索应优先有资产厚度的未看项而非 1 条孤立项: richCold=%.3f oneOffCold=%.3f", richCold, oneOffCold)
	}
	if richCold <= heavilyWatchedCold {
		t.Fatalf("冷启动探索应抑制已常看/已收藏项: richCold=%.3f heavilyWatchedCold=%.3f", richCold, heavilyWatchedCold)
	}
}

// TestSelectWeightedEmptySuggestionsCrossDimDedupFamilyCapAndLimit16：
// 锁定空态推荐跨维大小写不敏感去重、标签同父家族至多 2 条上限、随机维度起始轮询与 limit=16 标签配额（4–5 条）。
func TestSelectWeightedEmptySuggestionsCrossDimDedupFamilyCapAndLimit16(t *testing.T) {
	nonTagPools := [][]weightedCandidate{
		buildNonTagPool(gen.SearchSuggestionTypeSource, []db.ListWeightedSourceSuggestionPoolRow{
			{Name: "原神", AssetCount: 40, OpenCount: 30, RecentOpenCount: 15, FavCount: 4, LikeCount: 8},
			{Name: "守望先锋", AssetCount: 35, OpenCount: 25, RecentOpenCount: 10, FavCount: 2, LikeCount: 5},
			{Name: "黑丝", AssetCount: 20, OpenCount: 40, RecentOpenCount: 20, FavCount: 5, LikeCount: 10}, // 与标签重名
			{Name: "出处A", AssetCount: 6, OpenCount: 0},
			{Name: "出处B", AssetCount: 5, OpenCount: 0},
		}),
		buildNonTagPool(gen.SearchSuggestionTypeCharacter, []db.ListWeightedCharacterSuggestionPoolRow{
			{Name: "dva", AssetCount: 30, OpenCount: 50, RecentOpenCount: 25, FavCount: 6, LikeCount: 12}, // 与 author/tag 大小写重名
			{Name: "天使", AssetCount: 25, OpenCount: 18, RecentOpenCount: 8, FavCount: 3, LikeCount: 4},
			{Name: "角色A", AssetCount: 8, OpenCount: 1},
			{Name: "角色B", AssetCount: 7, OpenCount: 0},
		}),
		buildNonTagPool(gen.SearchSuggestionTypeCosAuthor, []db.ListWeightedCosAuthorSuggestionPoolRow{
			{Name: "CoserA", AssetCount: 12, OpenCount: 15, RecentOpenCount: 9, FavCount: 2, LikeCount: 3},
			{Name: "CoserB", AssetCount: 6, OpenCount: 0},
			{Name: "CoserC", AssetCount: 4, OpenCount: 0},
		}),
		buildNonTagPool(gen.SearchSuggestionTypeCosWork, []db.ListWeightedCosWorkSuggestionPoolRow{
			{Name: "作品A", AssetCount: 10, OpenCount: 12, RecentOpenCount: 6, FavCount: 1, LikeCount: 2},
			{Name: "作品B", AssetCount: 5, OpenCount: 0},
			{Name: "作品C", AssetCount: 4, OpenCount: 0},
		}),
		buildNonTagPool(gen.SearchSuggestionTypeAuthor, []db.ListWeightedAuthorSuggestionPoolRow{
			{Name: "DVA", AssetCount: 40, OpenCount: 60, RecentOpenCount: 30, FavCount: 8, LikeCount: 15}, // 与 character/tag 重名
			{Name: "作者A", AssetCount: 18, OpenCount: 20, RecentOpenCount: 10, FavCount: 3, LikeCount: 6},
			{Name: "作者B", AssetCount: 9, OpenCount: 0},
			{Name: "作者C", AssetCount: 6, OpenCount: 0},
		}),
	}
	tagPool := buildTagPool([]db.ListWeightedTagSuggestionPoolRow{
		{Name: "丝袜", ParentName: "", AssetCount: 30, OpenCount: 50, RecentOpenCount: 30, FavCount: 5, LikeCount: 10, HasChildren: 1, Hidden: 0},
		{Name: "黑丝", ParentName: "丝袜", AssetCount: 24, OpenCount: 60, RecentOpenCount: 35, FavCount: 7, LikeCount: 12, HasChildren: 0, Hidden: 0},
		{Name: "白丝", ParentName: "丝袜", AssetCount: 20, OpenCount: 45, RecentOpenCount: 25, FavCount: 4, LikeCount: 8, HasChildren: 0, Hidden: 0},
		{Name: "渔网袜", ParentName: "丝袜", AssetCount: 15, OpenCount: 30, RecentOpenCount: 20, FavCount: 3, LikeCount: 6, HasChildren: 0, Hidden: 0},
		{Name: "过膝袜", ParentName: "丝袜", AssetCount: 12, OpenCount: 20, RecentOpenCount: 15, FavCount: 2, LikeCount: 4, HasChildren: 0, Hidden: 0},
		{Name: "Dva", ParentName: "角色标签", AssetCount: 20, OpenCount: 40, RecentOpenCount: 25, FavCount: 5, LikeCount: 9, HasChildren: 0, Hidden: 0},
		{Name: "兔女郎", ParentName: "服装", AssetCount: 16, OpenCount: 22, RecentOpenCount: 12, FavCount: 3, LikeCount: 5, HasChildren: 0, Hidden: 0},
		{Name: "女仆", ParentName: "服装", AssetCount: 14, OpenCount: 18, RecentOpenCount: 9, FavCount: 2, LikeCount: 3, HasChildren: 0, Hidden: 0},
		{Name: "和服", ParentName: "服饰", AssetCount: 10, OpenCount: 5, RecentOpenCount: 2, FavCount: 1, LikeCount: 1, HasChildren: 0, Hidden: 0},
		{Name: "泳装", ParentName: "风格", AssetCount: 8, OpenCount: 0, RecentOpenCount: 0, FavCount: 0, LikeCount: 0, HasChildren: 0, Hidden: 0},
	})

	leadingTypes := make(map[gen.SearchSuggestionType]int)
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		got := selectWeightedEmptySuggestions(nonTagPools, tagPool, 16, rng)
		if len(got) != 16 {
			t.Fatalf("seed=%d limit=16 期望 16 条，得到 %d", seed, len(got))
		}
		leadingTypes[got[0].Type]++

		seenNames := make(map[string]bool, len(got))
		familyCounts := make(map[string]int)
		tagCount := 0
		for _, item := range got {
			key := strings.ToLower(strings.TrimSpace(item.Name))
			if seenNames[key] {
				t.Fatalf("seed=%d 出现跨维重复词 %q（%+v）", seed, item.Name, got)
			}
			seenNames[key] = true
			if item.Type == gen.SearchSuggestionTypeTag {
				tagCount++
				fam := key
				if item.ParentName != nil && *item.ParentName != "" {
					fam = strings.ToLower(strings.TrimSpace(*item.ParentName))
				}
				familyCounts[fam]++
				if familyCounts[fam] > maxTagsPerParentFamily {
					t.Fatalf("seed=%d 标签父家族 %q 超过上限 %d（%+v）", seed, fam, maxTagsPerParentFamily, got)
				}
			}
		}
		if tagCount < 4 || tagCount > 5 {
			t.Fatalf("seed=%d limit=16 应混入 4–5 条标签，得到 %d（%+v）", seed, tagCount, got)
		}
	}
	if len(leadingTypes) < 3 {
		t.Fatalf("多次刷新首位维度应随机轮换而非固定单一维度，得到分布 %+v", leadingTypes)
	}
}

// TestSearchSuggestionsRecommendIgnoredWhenQNotEmpty：q 非空时 recommend 被忽略。
func TestSearchSuggestionsRecommendIgnoredWhenQNotEmpty(t *testing.T) {
	env := newTestEnv(t)
	seedSuggestionFixture(t, env)

	got := getSuggestions(t, env, "?q=ab&recommend=true")
	want := []suggRow{{Type: "source", Name: "AB"}, {Type: "author", Name: "ZZAB"}, {Type: "character", Name: "XABCD"}}
	if len(got) != len(want) {
		t.Fatalf("q 非空 + recommend 应照常补全 3 条，得到 %v", got)
	}
	for i := range want {
		if got[i].Type != want[i].Type || got[i].Name != want[i].Name {
			t.Fatalf("第 %d 条 = %+v, want %+v", i, got[i], want[i])
		}
	}
}
