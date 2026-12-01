package thumbnail

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"regexp"
	"testing"
)

// hexPattern 校验键是纯小写 hex（SHA-256 hex 的标准形态）。
var hexPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// TestCacheKeyStable 同输入必须同输出：键是磁盘文件名，抖动意味着缓存永远不命中。
func TestCacheKeyStable(t *testing.T) {
	first := CacheKey("asset-1", SizeGrid)
	for i := 0; i < 10; i++ {
		if got := CacheKey("asset-1", SizeGrid); got != first {
			t.Fatalf("同输入不同输出：第一次 %s，第 %d 次 %s", first, i+1, got)
		}
	}
	if !hexPattern.MatchString(first) {
		t.Fatalf("键必须是 64 位小写 hex，得到 %q", first)
	}
}

// TestCacheKeyDiffers 不同资产或不同尺寸必须不同键：同键意味着尺寸互相覆盖。
func TestCacheKeyDiffers(t *testing.T) {
	base := CacheKey("asset-1", SizeGrid)
	others := map[string]string{
		"不同尺寸":   CacheKey("asset-1", SizePreview),
		"不同资产":   CacheKey("asset-2", SizeGrid),
		"拼接歧义对照": CacheKey("asset-1:", SizeGrid), // 分隔符语义验证："a:"+512 ≠ "a":512
	}
	for name, key := range others {
		if key == base {
			t.Errorf("%s 应产生不同键，却与基准键相同: %s", name, key)
		}
	}
}

// TestCacheKeyGolden 黄金向量回归锁定：键是磁盘缓存与 HTTP 缓存头的公共名字，
// 算法（版本段/拼接格式/哈希）意外变更 = 全库缩略图一夜变孤儿，必须在这里
// 当场失败。
// 期望值由 sha256("v5:a:512") / sha256("v5:a:1024") / sha256("v5:b:1024")
// 独立计算得出（2026-12-01 随 D-05 单档 1024px 与 WebP 质量 85 升 "v5" 版本段——
// 升级即换键，v4 旧缓存全部自然失效重建，见 cachekey.go 版本段注释）。
func TestCacheKeyGolden(t *testing.T) {
	cases := []struct {
		assetID string
		size    Size
		want    string
	}{
		{"a", SizeGrid, "5f0c4455839d7ca7506c74df6b539879f4945f411416e8880a860c632c0dff4b"},
		{"a", SizeDefault, "f47a51f26c6a8c206e5b302d8cf6333abd06fee2fee76e3379773047138262ec"},
		{"b", SizeDefault, "e55715de380624564e15f836d9f194e276aa363f799b8e052c1c5dfbfbabbaee"},
	}
	for _, tc := range cases {
		if got := CacheKey(tc.assetID, tc.size); got != tc.want {
			t.Errorf("CacheKey(%q, %d) = %s，黄金向量期望 %s（键算法被意外变更？）",
				tc.assetID, int(tc.size), got, tc.want)
		}
	}
}

// TestCacheKeyStrategyVersionDiffers 锁定版本段语义：同资产同尺寸在当前版本
// 段（v5）与紧邻上一代（v4）及最初的裸键（无版本段）下的键必须互不相同——
// 策略升级 = 换键 = 旧缓存全部失效重建（DOMAIN_RULES §11）。
func TestCacheKeyStrategyVersionDiffers(t *testing.T) {
	if got := CacheKey("a", SizeDefault); got != cacheKeyGolden("v5:a:1024") {
		t.Fatalf("版本段参与哈希失效：got %s", got)
	}
	previous := cacheKeyGolden("v4:a:1024") // 上一代版本段（v4，单档 1024px 策略前）
	if CacheKey("a", SizeDefault) == previous {
		t.Fatal("与上一代版本段键相同：策略升级后 v4 旧缓存不会失效")
	}
	legacy := cacheKeyGolden("a:1024") // 最初的无版本段裸键
	if CacheKey("a", SizeDefault) == legacy {
		t.Fatal("与无版本段裸键相同：版本段未生效")
	}
}

// TestCanonicalSizeAndSingleTierPathMapping 锁定 v5 单档归一化契约（D-05）：
// 默认规范像素为 SizeDefault(1024)；sm/md/lg 映射到同一物理路径与表示版本。
func TestCanonicalSizeAndSingleTierPathMapping(t *testing.T) {
	g := bareGenerator(t, 0)
	if g.CanonicalSize() != SizeDefault || g.GridLongSide() != int(SizeDefault) {
		t.Fatalf("默认规范尺寸应为 %d，得到 canonical=%d grid=%d", SizeDefault, g.CanonicalSize(), g.GridLongSide())
	}
	v := g.RepresentationVersion(123, "2026-12-01T00:00:00.000Z")
	pSmall := g.VersionedPath("asset-1", SizeSmall, v)
	pGrid := g.VersionedPath("asset-1", SizeGrid, v)
	pPreview := g.VersionedPath("asset-1", SizePreview, v)
	pDefault := g.VersionedPath("asset-1", SizeDefault, v)
	if pSmall != pDefault || pGrid != pDefault || pPreview != pDefault {
		t.Fatalf("sm/md/lg 必须归一到同一缓存路径:\nsm=%s\nmd=%s\nlg=%s\ndefault=%s", pSmall, pGrid, pPreview, pDefault)
	}
	custom := bareGenerator(t, 768)
	if custom.CanonicalSize() != 768 {
		t.Fatalf("显式 LongSide 覆盖失效: got %d", custom.CanonicalSize())
	}
	if custom.RepresentationVersion(123, "2026-12-01T00:00:00.000Z") == v {
		t.Fatal("修改 LongSide 后表示版本必须变化")
	}
}

// cacheKeyGolden 用独立表达式复算 sha256（不经 CacheKey 实现，防止测试
// 与实现同错——例如两者都忘了分隔符时测试仍会通过）。
func cacheKeyGolden(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])
}

// TestThumbPathLayout 锁定目录布局：dataDir/thumbs/{key[:2]}/{key}{ext}
// （ext 由静图格式决定，webp/.webp、jpeg/.jpg，见 stillformat.go）。
func TestThumbPathLayout(t *testing.T) {
	key := CacheKey("asset-1", SizeGrid)
	dataDir := filepath.Join("srv", "data")
	got := ThumbPath(dataDir, key, ".webp")
	want := filepath.Join("srv", "data", "thumbs", key[:2], key+".webp")
	if got != want {
		t.Fatalf("ThumbPath = %s，期望 %s", got, want)
	}
	gotJPEG := ThumbPath(dataDir, key, ".jpg")
	wantJPEG := filepath.Join("srv", "data", "thumbs", key[:2], key+".jpg")
	if gotJPEG != wantJPEG {
		t.Fatalf("ThumbPath(jpeg) = %s，期望 %s", gotJPEG, wantJPEG)
	}
	if len(key) < 2 {
		t.Fatalf("键长度不足以切两级目录前缀: %q", key)
	}
}
