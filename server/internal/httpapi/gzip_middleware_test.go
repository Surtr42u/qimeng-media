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

	// 2) 小于 1024B JSON、/media/*、SSE、q=0 均必须直通不压缩。
	for _, tc := range []struct {
		path string
		ae   string
	}{
		{"/api/v1/small", "gzip"},
		{"/media/orig/abc", "gzip"},
		{"/api/v1/events", "gzip"},
		{"/api/v1/assets", "gzip;q=0"},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		r.Header.Set("Accept-Encoding", tc.ae)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("%s (AE=%s) 不应压缩: Content-Encoding=%q", tc.path, tc.ae, w.Header().Get("Content-Encoding"))
		}
	}
}
