package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGzipMiddlewareJSONCompressAndBypass(t *testing.T) {
	largeJSON := `{"items":"` + strings.Repeat("x", 2048) + `"}`
	smallJSON := `{"ok":true}`
	handler := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/assets":
			w.Header().Set("Content-Type", contentTypeJSON)
			_, _ = w.Write([]byte(largeJSON))
		case "/api/v1/small":
			w.Header().Set("Content-Type", contentTypeJSON)
			_, _ = w.Write([]byte(smallJSON))
		case "/media/orig/abc":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte(strings.Repeat("J", 2048)))
		case "/api/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.Repeat("data: hi\n\n", 200)))
		}
	}))

	// 1) 大 JSON + Accept-Encoding: gzip 必须压缩并带 Vary。
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assets", nil)
	req.Header.Set("Accept-Encoding", "gzip, deflate")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("大 JSON 未按预期压缩: headers=%v", rec.Header())
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip.NewReader 失败: %v", err)
	}
	plain, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || string(plain) != largeJSON {
		t.Fatalf("解压内容不一致: err=%v len=%d", err, len(plain))
	}

	// 2) 小于 1024B JSON、/media/orig/*、SSE、q=0、备份下载、预压缩字体与 Range 请求均必须直通不压缩。
	for _, tc := range []struct {
		path   string
		ae     string
		rangeH string
	}{
		{"/api/v1/small", "gzip", ""},
		{"/media/orig/abc", "gzip", ""},
		{"/api/v1/events", "gzip", ""},
		{"/api/v1/assets", "gzip;q=0", ""},
		{"/api/v1/assets", "gzip", "bytes=0-100"},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		r.Header.Set("Accept-Encoding", tc.ae)
		if tc.rangeH != "" {
			r.Header.Set("Range", tc.rangeH)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("%s (AE=%s Range=%s) 不应压缩: Content-Encoding=%q", tc.path, tc.ae, tc.rangeH, w.Header().Get("Content-Encoding"))
		}
	}

	// 3) /media/sub/* 纯文本字幕放行 gzip；/api/v1/backups/*/file 与 .woff2 直通保留 sendfile。
	subText := "WEBVTT\n\n" + strings.Repeat("00:00:01.000 --> 00:00:02.000\nhello subtitle\n\n", 40)
	subAndBypass := gzipMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/media/sub/abc":
			w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
			_, _ = w.Write([]byte(subText))
		case "/api/v1/backups/snap-1/file":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte(strings.Repeat("B", 2048)))
		case "/fonts/test.woff2":
			w.Header().Set("Content-Type", "font/woff2")
			_, _ = w.Write([]byte(strings.Repeat("F", 2048)))
		}
	}))
	{
		r := httptest.NewRequest(http.MethodGet, "/media/sub/abc", nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		subAndBypass.ServeHTTP(w, r)
		if w.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("/media/sub/abc 字幕文本应启用 gzip: headers=%v", w.Header())
		}
		zr, err := gzip.NewReader(w.Body)
		if err != nil {
			t.Fatalf("字幕 gzip.NewReader 失败: %v", err)
		}
		plain, err := io.ReadAll(zr)
		_ = zr.Close()
		if err != nil || string(plain) != subText {
			t.Fatalf("字幕解压不一致: err=%v len=%d", err, len(plain))
		}
	}
	for _, p := range []string{"/api/v1/backups/snap-1/file", "/fonts/test.woff2"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		subAndBypass.ServeHTTP(w, r)
		if w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("%s 应绕过 gzip 保留零拷贝: Content-Encoding=%q", p, w.Header().Get("Content-Encoding"))
		}
	}
}
