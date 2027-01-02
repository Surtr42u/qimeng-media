package thumbnail

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

const (
	// defaultThumbETagCacheCap 缩略图强 ETag（字节 SHA-256）内存 LRU 上限（16,384 条 ≈ 2 MiB）：
	// 命中且 (size, mtimeUnixNano) 与磁盘 f.Stat() 完全一致时，无需整图读入堆重算 SHA-256，
	// 使 If-None-Match 零读盘返 304、200 响应直传 *os.File 恢复内核 sendfile(2) 零拷贝（ADR-0040 不变）。
	defaultThumbETagCacheCap = 16384
	// maxCachedThumbHashBuffer 缓存未命中时单次预分配缓冲上限（8 MiB），与 httpapi 同口径。
	maxCachedThumbHashBuffer = 8 << 20
)

type thumbETagEntry struct {
	path          string
	size          int64
	mtimeUnixNano int64
	sha256Hex     string
}

type thumbETagCache struct {
	mu       sync.Mutex
	capacity int
	ll       *list.List
	items    map[string]*list.Element
}

func newThumbETagCache(capacity int) *thumbETagCache {
	if capacity <= 0 {
		capacity = defaultThumbETagCacheCap
	}
	return &thumbETagCache{
		capacity: capacity,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

func (c *thumbETagCache) get(path string, size, mtimeUnixNano int64) (string, bool) {
	if c == nil || path == "" {
		return "", false
	}
	key := filepath.Clean(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	elem, ok := c.items[key]
	if !ok {
		return "", false
	}
	entry := elem.Value.(*thumbETagEntry)
	if entry.size != size || entry.mtimeUnixNano != mtimeUnixNano {
		c.ll.Remove(elem)
		delete(c.items, key)
		return "", false
	}
	c.ll.MoveToFront(elem)
	return entry.sha256Hex, true
}

func (c *thumbETagCache) put(path string, size, mtimeUnixNano int64, sha256Hex string) {
	if c == nil || path == "" || sha256Hex == "" {
		return
	}
	key := filepath.Clean(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		entry := elem.Value.(*thumbETagEntry)
		entry.size = size
		entry.mtimeUnixNano = mtimeUnixNano
		entry.sha256Hex = sha256Hex
		c.ll.MoveToFront(elem)
		return
	}
	elem := c.ll.PushFront(&thumbETagEntry{
		path:          key,
		size:          size,
		mtimeUnixNano: mtimeUnixNano,
		sha256Hex:     sha256Hex,
	})
	c.items[key] = elem
	for c.ll.Len() > c.capacity {
		back := c.ll.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(*thumbETagEntry)
		c.ll.Remove(back)
		delete(c.items, evicted.path)
	}
}

func (g *Generator) etagLRU() *thumbETagCache {
	if g == nil {
		return nil
	}
	g.etagCacheOnce.Do(func() {
		if g.etagCache == nil {
			g.etagCache = newThumbETagCache(defaultThumbETagCacheCap)
		}
	})
	return g.etagCache
}

// LookupFileSHA256 按 (path, size, mtimeUnixNano) 查询已缓存的缩略图字节 SHA-256 十六进制摘要。
// 命中返回 (sha256Hex, true)，调用方可直接用于 ADR-0040 强 ETag 而无需重读文件内容。
func (g *Generator) LookupFileSHA256(path string, fi fs.FileInfo) (string, bool) {
	if g == nil || fi == nil {
		return "", false
	}
	return g.etagLRU().get(path, fi.Size(), fi.ModTime().UnixNano())
}

// CacheFileSHA256 将缩略图文件当前的 (size, mtimeUnixNano, sha256Hex) 写入有界 LRU 缓存。
func (g *Generator) CacheFileSHA256(path string, fi fs.FileInfo, sha256Hex string) {
	if g == nil || fi == nil {
		return
	}
	g.etagLRU().put(path, fi.Size(), fi.ModTime().UnixNano(), sha256Hex)
}

// CachedFileSHA256 返回缩略图文件的精确字节 SHA-256（小写 hex），命中且 (size, mtime) 未变时
// O(1) 返回免读盘；未命中时读盘计算并写入有界 LRU（单次预分配缓冲避免 io.ReadAll 多次扩容）。
func (g *Generator) CachedFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	fi, statErr := f.Stat()
	if statErr == nil {
		if cached, ok := g.LookupFileSHA256(path, fi); ok {
			if closeErr := f.Close(); closeErr != nil {
				return "", closeErr
			}
			return cached, nil
		}
	}
	var sum [sha256.Size]byte
	if statErr == nil && fi.Size() >= 0 && fi.Size() <= maxCachedThumbHashBuffer {
		buf := make([]byte, fi.Size())
		n, readErr := io.ReadFull(f, buf)
		if readErr == nil || errors.Is(readErr, io.EOF) || errors.Is(readErr, io.ErrUnexpectedEOF) {
			extra, extraErr := io.ReadAll(f)
			if extraErr != nil {
				return "", errors.Join(extraErr, f.Close())
			}
			data := buf[:n]
			if len(extra) > 0 {
				data = append(data, extra...)
			}
			sum = sha256.Sum256(data)
		} else {
			return "", errors.Join(readErr, f.Close())
		}
	} else {
		hasher := sha256.New()
		if _, err := io.Copy(hasher, f); err != nil {
			return "", errors.Join(err, f.Close())
		}
		copy(sum[:], hasher.Sum(nil))
	}
	if closeErr := f.Close(); closeErr != nil {
		return "", closeErr
	}
	shaHex := hex.EncodeToString(sum[:])
	if statErr == nil {
		g.CacheFileSHA256(path, fi, shaHex)
	}
	return shaHex, nil
}
