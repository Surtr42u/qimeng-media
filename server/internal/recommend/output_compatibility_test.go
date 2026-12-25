package recommend

import (
	"fmt"
	"reflect"
	"testing"
	"time"
)

// 锁定推荐 v2 的核心输出契约：同 (items, now, mode, seed) 严格逐位复现、
// Prepare 与直接调用完全同序、任意 Limit 逐项等于全量前缀（绝不先截候选再打散/重排/混合）。
func TestRecommendOutputCompatibility(t *testing.T) {
	modes := []Mode{ModeSmart, ModeFocused, ModeExplore}
	for _, media := range []string{"image", "video", "mixed"} {
		for _, mode := range modes {
			for _, seed := range []int{-1, 0, 1, 42} {
				name := fmt.Sprintf("%s/mode=%s/seed=%d", media, mode, seed)
				t.Run(name, func(t *testing.T) {
					items := compatibilityItems(media)
					p := Params{Now: fixedNow, Seed: seed, Mode: mode}

					full := Recommend(items, p)
					again := Recommend(items, p)
					if !reflect.DeepEqual(full, again) {
						t.Fatal("同 seed + 同 mode 两次计算顺序漂移")
					}
					if len(full) != len(items) || !containsAll(ids(full), ids(items)) {
						t.Fatalf("全量输出必须是输入全排列: got=%d want=%d", len(full), len(items))
					}

					prepared := Prepare(items, p)
					wantIDs := ids(full)
					if got := prepared.IDs(p.Seed, 0); !reflect.DeepEqual(got, wantIDs) {
						t.Fatal("ID 出口与完整排序不一致")
					}
					if got := prepared.Items(p.Seed, 0); !reflect.DeepEqual(got, full) {
						t.Fatal("复用准备改变了完整 Item 输出")
					}

					for _, limit := range []int{-1, 1, 2, 200, len(items), len(items) + 1} {
						p.Limit = limit
						wantLen := len(full)
						if limit > 0 && limit < wantLen {
							wantLen = limit
						}
						if got := Recommend(items, p); !reflect.DeepEqual(got, full[:wantLen]) {
							t.Fatalf("limit=%d 未保留全量结果前缀及完整字段", limit)
						}
						if got := RecommendIDs(items, p); !reflect.DeepEqual(got, wantIDs[:wantLen]) {
							t.Fatalf("ID limit=%d 未保留全量前缀", limit)
						}
						if got := prepared.IDs(p.Seed, p.Limit); !reflect.DeepEqual(got, wantIDs[:wantLen]) {
							t.Fatal("重复使用准备改变前缀顺序")
						}
					}
				})
			}
		}
	}
}

func compatibilityItems(media string) []Item {
	items := make([]Item, 257)
	for i := range items {
		kind := media
		if media == "mixed" {
			kind = []string{"image", "video", "animated_image"}[i%3]
		}
		scope := scopeForMediaType(kind)
		it := makeItem(fmt.Sprintf("compat-%03d", i), kind, fixedNow)
		it.FileName = fmt.Sprintf("系列_%d-Alpha alpha_中文.jpg", i%31)
		it.CreatedAt = fixedNow.Add(-time.Duration(i) * 6 * time.Hour)
		it.Source = fmt.Sprintf("source-%d", i%11)
		it.Characters = []string{fmt.Sprintf("char-%d", i%17)}
		it.Authors = []AuthorRef{{AuthorID: fmt.Sprintf("au-%d", i%13), AuthorType: "regular", Followed: i%23 == 0}}
		it.Tags = []string{"手动", fmt.Sprintf("tag-%d", i%29)}
		it.TagDetails = []TagDetail{
			{TagID: scope + "-root", Scope: scope, Name: "手动"},
			{TagID: fmt.Sprintf("%s-leaf-%d", scope, i%29), Scope: scope, Name: fmt.Sprintf("tag-%d", i%29), ParentID: scope + "-root"},
		}
		it.Stats = Stats{ViewCount: i % 7, PlayCount: i % 5, BrowseSeconds: int64(i * 13)}
		if i%3 != 0 {
			last := fixedNow.Add(-time.Duration(i) * 3 * time.Hour)
			it.Stats.LastViewedAt = &last
		}
		if i%4 == 0 && it.Stats.ViewCount > 0 {
			it.DatedEvents = []DatedEvent{{
				Day:           fixedNow.AddDate(0, 0, -(i % 40)).Format("2006-01-02"),
				ViewCount:     min(it.Stats.ViewCount, 2),
				PlayCount:     min(it.Stats.PlayCount, 1),
				BrowseSeconds: int64((i % 20) * 5),
			}}
		}
		it.IsFavorite = i%31 == 0
		it.LikeCount, it.ShownToday = i%4, i%3
		if i%7 == 0 {
			it.Tags = nil
			it.TagDetails = nil
		}
		items[i] = it
	}
	return items
}
