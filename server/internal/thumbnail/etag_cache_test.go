package thumbnail

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestThumbETagCacheLRUAndStatInvalidation(t *testing.T) {
	c := newThumbETagCache(2)
	c.put("/a.webp", 100, 1000, "aaa")
	c.put("/b.webp", 200, 2000, "bbb")

	if got, ok := c.get("/a.webp", 100, 1000); !ok || got != "aaa" {
		t.Fatalf("应命中 /a.webp，得到 got=%q ok=%v", got, ok)
	}
	// /a.webp 刚被访问移至队首，加入 /c.webp 应淘汰 /b.webp。
	c.put("/c.webp", 300, 3000, "ccc")
	if _, ok := c.get("/b.webp", 200, 2000); ok {
		t.Fatal("/b.webp 应已被 LRU 淘汰")
	}
	if got, ok := c.get("/a.webp", 100, 1000); !ok || got != "aaa" {
		t.Fatalf("/a.webp 应仍在缓存，得到 got=%q ok=%v", got, ok)
	}
	// size 或 mtime 任一变化即失效未命中。
	if _, ok := c.get("/a.webp", 101, 1000); ok {
		t.Fatal("size 变化后应未命中")
	}
	if _, ok := c.get("/c.webp", 300, 3001); ok {
		t.Fatal("mtime 变化后应未命中")
	}
}

func TestGeneratorCachedFileSHA256(t *testing.T) {
	g := newTestGenerator(t)
	p := filepath.Join(t.TempDir(), "sample.webp")
	content1 := []byte("first-thumbnail-payload")
	if err := os.WriteFile(p, content1, 0o600); err != nil {
		t.Fatal(err)
	}
	want1 := sha256.Sum256(content1)
	wantHex1 := hex.EncodeToString(want1[:])

	got1, err := g.CachedFileSHA256(p)
	if err != nil {
		t.Fatalf("首次 CachedFileSHA256 失败: %v", err)
	}
	if got1 != wantHex1 {
		t.Fatalf("首次 sha256 = %q, want %q", got1, wantHex1)
	}
	fi1, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if hitHex, ok := g.LookupFileSHA256(p, fi1); !ok || hitHex != wantHex1 {
		t.Fatalf("首次计算后应命中 LRU: ok=%v got=%q", ok, hitHex)
	}

	// 文件内容与 mtime 变更后，CachedFileSHA256 必须自动失效并算出新摘要。
	content2 := []byte("second-longer-thumbnail-payload")
	if err := os.WriteFile(p, content2, 0o600); err != nil {
		t.Fatal(err)
	}
	nextTime := fi1.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(p, nextTime, nextTime); err != nil {
		t.Fatal(err)
	}
	want2 := sha256.Sum256(content2)
	wantHex2 := hex.EncodeToString(want2[:])
	got2, err := g.CachedFileSHA256(p)
	if err != nil {
		t.Fatalf("变更后 CachedFileSHA256 失败: %v", err)
	}
	if got2 != wantHex2 {
		t.Fatalf("变更后 sha256 = %q, want %q", got2, wantHex2)
	}

	// 容量有界校验。
	bounded := newThumbETagCache(4)
	for i := 0; i < 10; i++ {
		bounded.put("/k/"+strconv.Itoa(i)+".webp", int64(i), int64(i), "h"+strconv.Itoa(i))
	}
	if bounded.ll.Len() != 4 || len(bounded.items) != 4 {
		t.Fatalf("LRU 容量应受限为 4，实际 list=%d map=%d", bounded.ll.Len(), len(bounded.items))
	}
}
