package recommend

// 推荐/排行算法单元测试：覆盖推荐 v2 基础契约 + 排行 6 例（Rank 行为锁保持不变）。
// 全部为纯函数测试：直接构造结构体数据、无 DB；时间用 Params.Now / Rank 的 now 固定，保证复现。

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

// fixedNow 是全部测试共用的固定"现在"（2026-08-22 UTC，与 httpapi 测试钟一致）。
var fixedNow = time.Date(2026, 8, 22, 12, 0, 0, 0, time.UTC)

// makeItem 构造测试条目（默认：图片、CreatedAt=now-1h、ModifiedAt=now）。
func makeItem(key, mediaType string, now time.Time) Item {
	return Item{
		AssetID:    key,
		FileName:   key + ".jpg",
		MediaType:  mediaType,
		CreatedAt:  now.Add(-time.Hour),
		ModifiedAt: now,
	}
}

func ids(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.AssetID
	}
	return out
}

// containsAll 断言两个集合元素完全一致（顺序无关）。
func containsAll(ids, want []string) bool {
	if len(ids) != len(want) {
		return false
	}
	found := make(map[string]bool, len(want))
	for _, w := range want {
		found[w] = true
	}
	for _, id := range ids {
		if !found[id] {
			return false
		}
	}
	return true
}

// subsetOf 断言 ids 的元素全部落在 want 集合内（长度可不一致）。
func subsetOf(ids, want []string) bool {
	found := make(map[string]bool, len(want))
	for _, w := range want {
		found[w] = true
	}
	for _, id := range ids {
		if !found[id] {
			return false
		}
	}
	return true
}

// ---------- recommend() ----------

func TestRecommend_emptyList_returnsEmpty(t *testing.T) {
	got := Recommend(nil, Params{Now: fixedNow})
	if len(got) != 0 {
		t.Fatalf("空输入期望空结果，得到 %v", ids(got))
	}
}

func TestRecommend_singleItem_returnsIt(t *testing.T) {
	item := makeItem("only", "image", fixedNow)
	got := Recommend([]Item{item}, Params{Now: fixedNow})
	if len(got) != 1 || got[0].AssetID != "only" {
		t.Fatalf("单条目期望返回它本身，得到 %v", ids(got))
	}
}

func TestRecommend_withData_returnsAllByDefault(t *testing.T) {
	items := []Item{
		makeItem("key1", "image", fixedNow),
		makeItem("key2", "image", fixedNow),
		makeItem("key3", "image", fixedNow),
	}
	got := Recommend(items, Params{Now: fixedNow})
	if len(got) != 3 {
		t.Fatalf("默认 limit 期望返回全部 3 条，得到 %d", len(got))
	}
	if !containsAll(ids(got), []string{"key1", "key2", "key3"}) {
		t.Fatalf("结果应为输入的全排列，得到 %v", ids(got))
	}
}

func TestRecommend_limit_truncatesResult(t *testing.T) {
	items := []Item{
		makeItem("key1", "image", fixedNow),
		makeItem("key2", "image", fixedNow),
		makeItem("key3", "image", fixedNow),
	}
	got := Recommend(items, Params{Limit: 2, Now: fixedNow})
	if len(got) != 2 {
		t.Fatalf("limit=2 期望 2 条，得到 %d", len(got))
	}
	input := []string{"key1", "key2", "key3"}
	if !subsetOf(ids(got), input) {
		t.Fatalf("结果必须是输入子集，得到 %v", ids(got))
	}
}

func TestRecommend_sameSeed_producesIdenticalOrder(t *testing.T) {
	items := []Item{
		makeItem("keyA", "video", fixedNow),
		makeItem("keyB", "image", fixedNow),
		makeItem("keyC", "video", fixedNow),
		makeItem("keyD", "image", fixedNow),
		makeItem("keyE", "video", fixedNow),
		makeItem("keyF", "image", fixedNow),
	}
	first := Recommend(items, Params{Seed: 42, Now: fixedNow})
	second := Recommend(items, Params{Seed: 42, Now: fixedNow})
	if !reflect.DeepEqual(ids(first), ids(second)) {
		t.Fatalf("同 seed 两次调用顺序必须一致：\n第一次 %v\n第二次 %v",
			ids(first), ids(second))
	}
}

func TestRecommend_dailyShownPenalty_increasesWithShownCount(t *testing.T) {
	// 每日惩罚 = -0.8×shownCount（展示次数越多排得越靠后），即使叠加最大随机扰动
	// （explore 最大 0.28，smart 最大 0.18）也绝不翻盘。
	items := []Item{
		makeItem("unshownA", "image", fixedNow),
		makeItem("unshownB", "image", fixedNow),
		makeItem("shownOnce", "image", fixedNow),
		makeItem("shownFive", "image", fixedNow),
	}
	for i := range items {
		switch items[i].AssetID {
		case "shownOnce":
			items[i].ShownToday = 1
		case "shownFive":
			items[i].ShownToday = 5
		}
	}
	got := Recommend(items, Params{Seed: 0, Now: fixedNow})
	if len(got) != 4 {
		t.Fatalf("期望 4 条，得到 %d", len(got))
	}
	firstTwo := ids(got)[:2]
	if !containsAll(firstTwo, []string{"unshownA", "unshownB"}) {
		t.Fatalf("前两位应为未展示的两项，得到 %v", ids(got))
	}
	if got[2].AssetID != "shownOnce" {
		t.Fatalf("第 3 位应为 shownOnce，得到 %s", got[2].AssetID)
	}
	if got[3].AssetID != "shownFive" {
		t.Fatalf("第 4 位应为 shownFive，得到 %s", got[3].AssetID)
	}
}

func TestRecommend_balanceVideoImage_mixedResult_isPermutationOfInput(t *testing.T) {
	media := []Item{
		makeItem("v1", "video", fixedNow), makeItem("v2", "video", fixedNow),
		makeItem("v3", "video", fixedNow), makeItem("v4", "video", fixedNow),
		makeItem("v5", "video", fixedNow), makeItem("v6", "video", fixedNow),
		makeItem("i1", "image", fixedNow), makeItem("i2", "image", fixedNow),
		makeItem("i3", "image", fixedNow), makeItem("i4", "image", fixedNow),
		makeItem("i5", "image", fixedNow), makeItem("i6", "image", fixedNow),
	}
	got := Recommend(media, Params{Seed: 7, Now: fixedNow})
	if len(got) != 12 {
		t.Fatalf("期望 12 条，得到 %d", len(got))
	}
	if !containsAll(ids(got), ids(media)) {
		t.Fatalf("结果必须是输入的全排列，得到 %v", ids(got))
	}
	if reflect.DeepEqual(ids(got), ids(media)) {
		t.Fatalf("混合后不应保持原始分组顺序：%v", ids(got))
	}
	hasVideo, hasImage, transitions := false, false, 0
	for i, it := range got {
		if it.MediaType == "video" {
			hasVideo = true
		} else {
			hasImage = true
		}
		if i > 0 && it.MediaType != got[i-1].MediaType {
			transitions++
		}
	}
	if !hasVideo || !hasImage {
		t.Fatalf("结果必须同时包含视频与图片：%v", ids(got))
	}
	if transitions == 0 {
		t.Fatalf("结果应发生类型交错（分离式排列）：%v", ids(got))
	}
}

// ---------- rank() ----------

func TestRank_emptySource_returnsEmpty(t *testing.T) {
	got := Rank(nil, PeriodAll, fixedNow)
	if len(got) != 0 {
		t.Fatalf("空输入期望空结果，得到 %d", len(got))
	}
}

func TestRank_singleItem_returnsIt(t *testing.T) {
	item := makeItem("key1", "image", fixedNow)
	got := Rank([]Item{item}, PeriodAll, fixedNow)
	if len(got) != 1 || got[0].AssetID != "key1" {
		t.Fatalf("单条目期望返回它本身，得到 %v", ids(got))
	}
}

func TestRank_allPeriod_sortsByViewsPlaysLikes(t *testing.T) {
	a := makeItem("keyA", "image", fixedNow)
	b := makeItem("keyB", "image", fixedNow.Add(-time.Millisecond))
	c := makeItem("keyC", "image", fixedNow.Add(-2*time.Millisecond))
	a.Stats.ViewCount = 100
	b.Stats.ViewCount, b.Stats.PlayCount = 50, 10
	c.LikeCount = 70
	got := Rank([]Item{a, b, c}, PeriodAll, fixedNow)
	if want := []string{"keyA", "keyC", "keyB"}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("期望 %v，得到 %v", want, ids(got))
	}
}

func TestRank_tieScore_newerModifiedAtFirst(t *testing.T) {
	newer := makeItem("keyNew", "image", fixedNow)
	older := makeItem("keyOld", "image", fixedNow.Add(-100*time.Second))
	newer.Stats.ViewCount, older.Stats.ViewCount = 10, 10
	got := Rank([]Item{older, newer}, PeriodAll, fixedNow)
	if want := []string{"keyNew", "keyOld"}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("期望 %v，得到 %v", want, ids(got))
	}
}

func TestRank_windowPeriod_admitsByWindowHeat(t *testing.T) {
	inWindow := makeItem("keyInWindow", "image", fixedNow)
	noWindowActivity := makeItem("keyNoWindowActivity", "image", fixedNow)
	viewedNoWindowCount := makeItem("keyViewedNoCount", "image", fixedNow)
	inWindow.Window.ViewCount = 5
	viewedNoWindowCount.Stats.LastViewedAt = ptrTime(fixedNow)
	viewedNoWindowCount.Stats.ViewCount = 5
	got := Rank([]Item{inWindow, noWindowActivity, viewedNoWindowCount}, PeriodDay, fixedNow)
	if want := []string{"keyInWindow"}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("日榜期望只含窗口内有活动的 %v，得到 %v", want, ids(got))
	}
}

func TestRank_windowPeriod_usesWindowHeatNotCumulative(t *testing.T) {
	legacy := makeItem("keyLegacy", "image", fixedNow.Add(-time.Millisecond))
	recent := makeItem("keyRecent", "image", fixedNow)
	legacy.Stats.ViewCount = 1000
	legacy.Window.ViewCount = 1
	recent.Window.ViewCount = 2
	got := Rank([]Item{legacy, recent}, PeriodWeek, fixedNow)
	if want := []string{"keyRecent", "keyLegacy"}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("周榜期望按窗口热度排序 %v，得到 %v", want, ids(got))
	}
	got = Rank([]Item{legacy, recent}, PeriodAll, fixedNow)
	if want := []string{"keyLegacy", "keyRecent"}; !reflect.DeepEqual(ids(got), want) {
		t.Fatalf("总榜期望按累计热度排序 %v，得到 %v", want, ids(got))
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

// ---------- 同分桶打散 ----------

func TestRecommend_bucketShuffle_spreadsTiedScores(t *testing.T) {
	items := make([]Item, 0, 12)
	for i := 0; i < 12; i++ {
		items = append(items, makeItem(fmt.Sprintf("key%02d", i), "image", fixedNow))
	}
	stable := Recommend(items, Params{Seed: 0, Now: fixedNow})
	shuffled := Recommend(items, Params{Seed: 42, Now: fixedNow})
	if len(stable) != 12 || len(shuffled) != 12 {
		t.Fatalf("期望各 12 条，得到 %d/%d", len(stable), len(shuffled))
	}
	if !containsAll(ids(shuffled), ids(items)) {
		t.Fatalf("打散后必须是输入的全排列，得到 %v", ids(shuffled))
	}
	if reflect.DeepEqual(ids(shuffled), ids(stable)) {
		t.Fatalf("seed>0 应产生不同排列，得到 %v", ids(shuffled))
	}
	again := Recommend(items, Params{Seed: 42, Now: fixedNow})
	if !reflect.DeepEqual(ids(shuffled), ids(again)) {
		t.Fatalf("同 seed 打散必须可复现：\n第一次 %v\n第二次 %v", ids(shuffled), ids(again))
	}
}

func TestRecommend_bucketShuffle_bucketsDoNotInterleave(t *testing.T) {
	shown := []Item{
		makeItem("shownA", "image", fixedNow),
		makeItem("shownB", "image", fixedNow),
		makeItem("shownC", "image", fixedNow),
	}
	for i := range shown {
		shown[i].ShownToday = 1
	}
	items := append([]Item{
		makeItem("freshA", "image", fixedNow),
		makeItem("freshB", "image", fixedNow),
		makeItem("freshC", "image", fixedNow),
	}, shown...)
	got := Recommend(items, Params{Seed: 7, Now: fixedNow})
	if len(got) != 6 {
		t.Fatalf("期望 6 条，得到 %d", len(got))
	}
	freshSet := map[string]bool{"freshA": true, "freshB": true, "freshC": true}
	for i, it := range got[:3] {
		if !freshSet[it.AssetID] {
			t.Fatalf("前 3 位应为未展示组，第 %d 位是 %s（全序 %v）", i, it.AssetID, ids(got))
		}
	}
	tail := map[string]bool{}
	for _, it := range got[3:] {
		tail[it.AssetID] = true
	}
	for _, it := range shown {
		if !tail[it.AssetID] {
			t.Fatalf("展示组 %s 应全部在后段（桶间不交叉），全序 %v", it.AssetID, ids(got))
		}
	}
}
