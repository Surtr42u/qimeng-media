package recommend

import (
	"math"
	"reflect"
	"testing"
)

// 1.00、0.96、0.92……每对相邻分差都小于 0.05，但整条链不是同分桶。
// 直接验证 shuffleBuckets 以桶首最高分为锚，不按相邻分差链式延伸。
func TestRecommendBucketCannotChainAcrossScoreRange(t *testing.T) {
	rows := make([]scoredItem, 21)
	groups := make([]int, len(rows))
	for i := range rows {
		rows[i] = scoredItem{index: i, score: 1.0 - float64(i)*0.04}
		groups[i] = i / 2
	}
	for seed := 1; seed <= 32; seed++ {
		got := append([]scoredItem(nil), rows...)
		shuffleBuckets(got, seed)
		for pos, si := range got {
			if groups[si.index] != pos/2 {
				t.Fatalf("seed=%d 发生跨桶打散: %+v", seed, got)
			}
		}
		again := append([]scoredItem(nil), rows...)
		shuffleBuckets(again, seed)
		if !reflect.DeepEqual(got, again) {
			t.Fatal("同 seed 必须可复现")
		}
	}
}

func TestRecommendDoesNotRewriteManualTagsOrInputOrder(t *testing.T) {
	items := []Item{makeItem("z", "image", fixedNow), makeItem("a", "video", fixedNow)}
	items[0].FileName = "Alpha-系列.jpg"
	items[0].Tags = []string{"Manual", "Manual", "alpha"}
	items[0].TagDetails = []TagDetail{{TagID: "t1", Scope: "image", Name: "Manual"}}
	items[0].Characters = []string{"CharA"}
	items[0].Authors = []AuthorRef{{AuthorID: "au1", AuthorType: "regular", Followed: true}}
	items[0].DatedEvents = []DatedEvent{{Day: "2026-08-21", ViewCount: 2, BrowseSeconds: 30}}
	items[1].Tags = []string{"video"}

	before := make([]Item, len(items))
	copy(before, items)
	for i := range before {
		before[i].Tags = append([]string(nil), items[i].Tags...)
		before[i].TagDetails = append([]TagDetail(nil), items[i].TagDetails...)
		before[i].Characters = append([]string(nil), items[i].Characters...)
		before[i].Authors = append([]AuthorRef(nil), items[i].Authors...)
		before[i].DatedEvents = append([]DatedEvent(nil), items[i].DatedEvents...)
	}

	got := Recommend(items, Params{Now: fixedNow, Seed: 42})
	if !reflect.DeepEqual(items, before) {
		t.Fatal("推荐不得改写输入切片或顺序")
	}
	for _, result := range got {
		for _, input := range before {
			if result.AssetID == input.AssetID && !reflect.DeepEqual(result.Tags, input.Tags) {
				t.Fatal("输出条目的标签字段不得被改写")
			}
		}
	}
}

func TestShuffleBucketInclusiveBoundary(t *testing.T) {
	const high = 1.0
	boundary := high - bucketWidth
	rows := []scoredItem{
		{index: 0, score: high},
		{index: 1, score: boundary},
		{index: 2, score: math.Nextafter(boundary, math.Inf(-1))},
	}
	for seed := 1; seed <= 32; seed++ {
		got := append([]scoredItem(nil), rows...)
		shuffleBuckets(got, seed)
		if got[2].index != 2 || got[0].index+got[1].index != 1 {
			t.Fatalf("边界内外分桶错误: %v", got)
		}
	}
}
