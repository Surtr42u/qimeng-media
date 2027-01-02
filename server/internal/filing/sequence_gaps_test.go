package filing

import (
	"bytes"
	"testing"
)

func TestSniffMediaCategory(t *testing.T) {
	staticWebP := append([]byte("RIFF\x20\x00\x00\x00WEBP"), []byte("VP8 \x00\x00\x00\x00\x00\x00\x00\x00\x00")...)
	animWebP := append([]byte("RIFF\x20\x00\x00\x00WEBP"), []byte("VP8X\x0a\x00\x00\x00\x02\x00\x00\x00\x00")...)
	mp4Head := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}

	cases := []struct {
		name   string
		head   []byte
		want   string
		wantOK bool
	}{
		{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0}, MediaCategoryImage, true},
		{"png", []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, MediaCategoryImage, true},
		{"gif", []byte("GIF89a\x01\x00"), MediaCategoryAnimatedImage, true},
		{"static-webp", staticWebP, MediaCategoryImage, true},
		{"anim-webp", animWebP, MediaCategoryAnimatedImage, true},
		{"mp4", mp4Head, MediaCategoryVideo, true},
		{"unknown", bytes.Repeat([]byte("A"), 16), "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SniffMediaCategory(tc.head)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("SniffMediaCategory = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestAnalyzeSequenceGapsAndAllocator(t *testing.T) {
	files := []SequenceFileInput{
		{AssetID: "a1", FileName: "原神 甘雨 1 (1).jpg", RelPath: "原神 甘雨 1 (1).jpg", MediaType: MediaCategoryImage},
		{AssetID: "a2", FileName: "原神 甘雨 1 (2).jpg", RelPath: "原神 甘雨 1 (2).jpg", MediaType: MediaCategoryImage},
		{AssetID: "a3", FileName: "原神 甘雨 3.jpg", RelPath: "原神 甘雨 3.jpg", MediaType: MediaCategoryImage},
		{AssetID: "a4", FileName: "原神 甘雨 5.mp4", RelPath: "原神 甘雨 5.mp4", MediaType: MediaCategoryVideo},
		// 超出正常编号阈值的日期/站点 ID 不应造成海量缺号。
		{AssetID: "a5", FileName: "原神 甘雨 20260401.jpg", RelPath: "原神 甘雨 20260401.jpg", MediaType: MediaCategoryImage},
		{AssetID: "a6", FileName: "无编号封面.png", RelPath: "无编号封面.png", MediaType: MediaCategoryImage},
	}
	res := AnalyzeSequenceGaps(files, 3)
	if res.TotalScanned != 6 || len(res.Items) != 3 {
		t.Fatalf("TotalScanned/Items = (%d, %d), want (6, 3)", res.TotalScanned, len(res.Items))
	}
	if res.Next != 2 || res.GapsTruncated {
		t.Fatalf("Next/GapsTruncated = (%d, %v), want (2, false)", res.Next, res.GapsTruncated)
	}
	if len(res.Existing) != 3 || res.Existing[0] != 1 || res.Existing[1] != 3 || res.Existing[2] != 5 {
		t.Fatalf("Existing = %v, want [1 3 5]", res.Existing)
	}
	if len(res.Gaps) != 2 || res.Gaps[0] != 2 || res.Gaps[1] != 4 {
		t.Fatalf("Gaps = %v, want [2 4]", res.Gaps)
	}
	if res.Items[0].SequenceNumber == nil || *res.Items[0].SequenceNumber != 1 ||
		res.Items[0].PageNumber == nil || *res.Items[0].PageNumber != 1 {
		t.Fatalf("组图页解析异常: %+v", res.Items[0])
	}

	// {3..7} 删除 1/2 后强制返回 next=1、gaps=[1,2]。
	mergedRes := AnalyzeSequenceGaps([]SequenceFileInput{
		{AssetID: "m3", FileName: "原神 甘雨 3.mp4"},
		{AssetID: "m4", FileName: "原神 甘雨 4.mp4"},
		{AssetID: "m5", FileName: "原神 甘雨 5.mp4"},
		{AssetID: "m6", FileName: "原神 甘雨 6.mp4"},
		{AssetID: "m7", FileName: "原神 甘雨 7.mp4"},
	}, 0)
	if mergedRes.Next != 1 || len(mergedRes.Gaps) != 2 || mergedRes.Gaps[0] != 1 || mergedRes.Gaps[1] != 2 {
		t.Fatalf("{3..7} 缺号分析异常: %+v", mergedRes)
	}

	// {1, 2, 3} 无缺号顺延返回 next=4、gaps=[]。
	contigRes := AnalyzeSequenceGaps([]SequenceFileInput{
		{AssetID: "c1", FileName: "原神 甘雨 1.mp4"},
		{AssetID: "c2", FileName: "原神 甘雨 2.mp4"},
		{AssetID: "c3", FileName: "原神 甘雨 3.mp4"},
	}, 0)
	if contigRes.Next != 4 || len(contigRes.Gaps) != 0 {
		t.Fatalf("{1..3} 连续序列分析异常: %+v", contigRes)
	}

	if p, n, ok := ParseFamilySequence("原神  甘雨 3 (1).jpg"); !ok || p != NormalizeNamingPrefix("原神 甘雨") || n != 3 {
		t.Fatalf("ParseFamilySequence 组图异常: (%q, %d, %v)", p, n, ok)
	}
	if p, n, ok := ParseFamilySequence("原神  甘雨特写 1.mp4"); !ok || p == NormalizeNamingPrefix("原神 甘雨") || n != 1 {
		t.Fatalf("ParseFamilySequence 子前缀必须隔离: (%q, %d, %v)", p, n, ok)
	}
	if p, n, ok := ParseFamilySequence("守望先锋 D.Va 2.mp4"); !ok || p != NormalizeNamingPrefix("守望先锋 d.va") || n != 2 {
		t.Fatalf("ParseFamilySequence 含点号角色名异常: (%q, %d, %v)", p, n, ok)
	}

	occupied := map[int]bool{1: true, 3: true}
	cursor := 4
	if got := NextGapOrIncrement(occupied, true, &cursor); got != 2 {
		t.Fatalf("fillGaps 首次分配 = %d, want 2", got)
	}
	if got := NextGapOrIncrement(occupied, true, &cursor); got != 4 {
		t.Fatalf("fillGaps 二次顺延 = %d, want 4", got)
	}
	if got := NextGapOrIncrement(occupied, false, &cursor); got != 5 {
		t.Fatalf("非 fillGaps 顺延 = %d, want 5", got)
	}
}
