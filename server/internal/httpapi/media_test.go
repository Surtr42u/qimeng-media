// media_test.go：countingResponseWriter 的 ReadFrom 委托与字节计数锁定。
//
// http.ServeContent 内部用 io.CopyN 输出 body——wrapper 实现 io.ReaderFrom
// 时底层连接的 sendfile 零拷贝才可用；本测试锁定两条路径（底层支持/
// 不支持 ReaderFrom）下 media_bytes_total 的计数口径都精确不丢。
package httpapi

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestCountingResponseWriter_readFromDelegated：底层 writer 实现 io.ReaderFrom
// 时（生产环境即 net/http 的 response，sendfile 路径），countingResponseWriter
// 必须委托其 ReadFrom，且累计字节数与实发字节精确相等。
func TestCountingResponseWriter_readFromDelegated(t *testing.T) {
	bottom := &rfRecorder{ResponseWriter: httptest.NewRecorder()}
	cw := &countingResponseWriter{ResponseWriter: bottom}
	payload := "media-bytes-through-readfrom"
	n, err := cw.ReadFrom(strings.NewReader(payload))
	if err != nil {
		t.Fatalf("ReadFrom 失败: %v", err)
	}
	if !bottom.readFromCalled {
		t.Error("未委托底层 writer 的 ReadFrom（sendfile 零拷贝被断路）")
	}
	if n != int64(len(payload)) {
		t.Errorf("ReadFrom 返回字节数不符: got %d want %d", n, int64(len(payload)))
	}
	if cw.n != n {
		t.Errorf("media 字节计数与实发不符: 计数 %d 实发 %d（计数丢失会导致 media_bytes_total 偏小）", cw.n, n)
	}
}

// TestCountingResponseWriter_readFromFallback：底层不支持 io.ReaderFrom 时
// （如测试环境的 ResponseRecorder），走 io.Copy 兜底且计数口径不变。
func TestCountingResponseWriter_readFromFallback(t *testing.T) {
	bottom := httptest.NewRecorder()
	cw := &countingResponseWriter{ResponseWriter: bottom}
	payload := "fallback-copy-path"
	n, err := cw.ReadFrom(strings.NewReader(payload))
	if err != nil {
		t.Fatalf("ReadFrom 失败: %v", err)
	}
	if n != int64(len(payload)) || cw.n != n {
		t.Errorf("兜底路径计数不符: 返回 %d 计数 %d want %d", n, cw.n, int64(len(payload)))
	}
	if bottom.Body.String() != payload {
		t.Errorf("兜底路径内容未写出: got %q", bottom.Body.String())
	}
}

// TestMediaOrigCacheControl（ADR-0027 审查遗留 P2 清偿）：orig 直链 200 成功
// 响应必须带 `Cache-Control: private, max-age=<窗口秒数>`——exp 窗口对齐后
// 同窗 URL 逐字节恒定，显式 max-age 才有意义（private：授权语义绑在 URL
// 签名上，禁止共享缓存代发）。Range/签名语义由 browse_test 锁定，本用例
// 只锁响应头。
func TestMediaOrigCacheControl(t *testing.T) {
	env := newTestEnv(t)
	a := testFiles[0]
	detail := env.detail(t, a.id)
	resp, err := http.Get(env.ts.URL + *detail.OrigUrl)
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer closeBody(resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("orig 期望 200，得到 %d", resp.StatusCode)
	}
	want := "private, max-age=" + strconv.Itoa(int(DefaultTokenTTL/time.Second))
	if got := resp.Header.Get("Cache-Control"); got != want {
		t.Errorf("Cache-Control = %q, want %q", got, want)
	}
	etag := resp.Header.Get("ETag")
	if !strings.HasPrefix(etag, `"`) || !strings.HasSuffix(etag, `"`) || len(etag) < 10 {
		t.Fatalf("orig 响应应带强 ETag 以支持 If-Range，实际 %q", etag)
	}
	req304, err := http.NewRequest(http.MethodGet, env.ts.URL+*detail.OrigUrl, nil)
	if err != nil {
		t.Fatal(err)
	}
	req304.Header.Set("If-None-Match", etag)
	resp304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatal(err)
	}
	closeBody(resp304)
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("orig 带匹配 ETag 期望 304，得到 %d", resp304.StatusCode)
	}
}

// TestOpenThumbContentBufferedAndFallback 锁定缩略图热路径单次读入（bytes.Reader）与
// 超上限回落流式 Seek（*os.File）产出一致字节与 SHA-256，且缓冲分支即刻释放文件句柄。
func TestOpenThumbContentBufferedAndFallback(t *testing.T) {
	payload := bytes.Repeat([]byte("webp-thumb-bytes-"), 32) // 544 bytes
	path := filepath.Join(t.TempDir(), "thumb.webp")
	if err := os.WriteFile(path, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	wantSum := sha256.Sum256(payload)

	// 1) 命中内存单次读取路径：closeFn == nil（句柄已立即关闭）且返回 *bytes.Reader
	rs1, sum1, close1, err := openThumbContent(path, 4096)
	if err != nil {
		t.Fatalf("缓冲路径失败: %v", err)
	}
	if close1 != nil {
		t.Fatal("缓冲路径完成后应立即释放句柄，不应延迟关闭")
	}
	if sum1 != wantSum {
		t.Fatalf("缓冲路径 sha256 不符: got %x want %x", sum1, wantSum)
	}
	got1, err := io.ReadAll(rs1)
	if err != nil || !bytes.Equal(got1, payload) {
		t.Fatalf("缓冲路径读出字节不符: err=%v len=%d", err, len(got1))
	}

	// 2) 超出阈值回落流式 Seek 路径：返回可读句柄与一致 sha256
	rs2, sum2, close2, err := openThumbContent(path, 64)
	if err != nil {
		t.Fatalf("流式回落路径失败: %v", err)
	}
	if close2 == nil {
		t.Fatal("流式回落路径必须提供 closeFn")
	}
	defer func() { _ = close2() }()
	if sum2 != wantSum {
		t.Fatalf("流式回落路径 sha256 不符: got %x want %x", sum2, wantSum)
	}
	got2, err := io.ReadAll(rs2)
	if err != nil || !bytes.Equal(got2, payload) {
		t.Fatalf("流式回落路径读出字节不符: err=%v len=%d", err, len(got2))
	}
}

// TestMediaThumbETag304AndSourceConflict 锁定去双读盘后缩略图 ETag/304 与
// ADR-0040 原件变更返回 409 no-store 语义保持不变。
func TestMediaThumbETag304AndSourceConflict(t *testing.T) {
	env := newTestEnv(t)
	a := testFiles[0]
	detail := env.detail(t, a.id)

	resp1, err := http.Get(env.ts.URL + *detail.ThumbUrl)
	if err != nil {
		t.Fatal(err)
	}
	body1 := readAll(t, resp1)
	etag := resp1.Header.Get("ETag")
	if resp1.StatusCode != http.StatusOK || etag == "" || len(body1) == 0 {
		t.Fatalf("首次取缩略图异常: status=%d etag=%q len=%d", resp1.StatusCode, etag, len(body1))
	}

	// 二次请求命中 LRU 零拷贝 sendfile 路径：仍返回一致 ETag 与完整字节。
	resp2, err := http.Get(env.ts.URL + *detail.ThumbUrl)
	if err != nil {
		t.Fatal(err)
	}
	body2 := readAll(t, resp2)
	if resp2.StatusCode != http.StatusOK || resp2.Header.Get("ETag") != etag || !bytes.Equal(body2, body1) {
		t.Fatalf("二次取缩略图 LRU 命中异常: status=%d etag=%q len=%d", resp2.StatusCode, resp2.Header.Get("ETag"), len(body2))
	}

	req304, err := http.NewRequest(http.MethodGet, env.ts.URL+*detail.ThumbUrl, nil)
	if err != nil {
		t.Fatal(err)
	}
	req304.Header.Set("If-None-Match", etag)
	resp304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatal(err)
	}
	closeBody(resp304)
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("带匹配 ETag 期望 304，得到 %d", resp304.StatusCode)
	}

	// 外部原地修改原件（mtime 前移）后，ADR-0040 版本复核必须拦截为 409 + no-store
	abs := filepath.Join(env.media, a.relPath)
	nextTime := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(abs, nextTime, nextTime); err != nil {
		t.Fatal(err)
	}
	resp409, err := http.Get(env.ts.URL + *detail.ThumbUrl)
	if err != nil {
		t.Fatal(err)
	}
	closeBody(resp409)
	if resp409.StatusCode != http.StatusConflict {
		t.Fatalf("原件 mtime 变化后期望 409，得到 %d", resp409.StatusCode)
	}
	if cc := resp409.Header.Get("Cache-Control"); cc != noStoreCacheControl {
		t.Fatalf("409 响应 Cache-Control = %q, want %q", cc, noStoreCacheControl)
	}
}
