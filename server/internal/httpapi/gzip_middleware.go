// gzip_middleware.go：JSON / 文本 API 响应的按需 gzip 传输压缩（Phase 5 D-20 #8）。
//
// 约束与边界：
//   - 仅当客户端声明 Accept-Encoding: gzip 时生效，并自动附带 Vary: Accept-Encoding；
//   - 明确绕过 /media/* 媒体直链（已压缩原件 + Range 206 零拷贝）与 /api/v1/events（SSE 长连接）；
//   - 跳过 HEAD、204/206/304、已设置 Content-Encoding、非文本/JSON MIME 及小于 1024 字节的小载荷；
//   - 使用 sync.Pool 复用 gzip.Writer，避免高频 API 请求反复分配 ~256KB 压缩字典缓冲。
package httpapi

import (
	"bytes"
	"compress/gzip"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
)

// gzipMinBytes 是启用 gzip 压缩的最小正文字节门槛（小于此值压缩收益为负）。
const gzipMinBytes = 1024

var gzipWriterPool = sync.Pool{
	New: func() any {
		return gzip.NewWriter(io.Discard)
	},
}

// gzipMiddleware 为 JSON/文本响应提供按需 gzip 压缩，对媒体流与 SSE 零侵入直通。
func gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead ||
			strings.HasPrefix(r.URL.Path, mediaPathPrefix) ||
			r.URL.Path == "/api/v1/events" ||
			!acceptsGzip(r.Header.Get("Accept-Encoding")) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, status: http.StatusOK}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

func acceptsGzip(header string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		fields := strings.Split(strings.TrimSpace(part), ";")
		if len(fields) == 0 || !strings.EqualFold(strings.TrimSpace(fields[0]), "gzip") {
			continue
		}
		rejected := false
		for _, param := range fields[1:] {
			p := strings.TrimSpace(strings.ToLower(param))
			if p == "q=0" || p == "q=0.0" || p == "q=0.00" || p == "q=0.000" {
				rejected = true
				break
			}
		}
		if !rejected {
			return true
		}
	}
	return false
}

func isGzipCompressibleContentType(ct string) bool {
	if ct == "" {
		return false
	}
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	switch strings.ToLower(mt) {
	case "application/json", "application/javascript", "application/xml",
		"text/plain", "text/html", "text/css", "text/javascript", "image/svg+xml":
		return true
	default:
		return false
	}
}

func statusAllowsGzipBody(code int) bool {
	return code >= http.StatusOK &&
		code != http.StatusNoContent &&
		code != http.StatusPartialContent &&
		code != http.StatusNotModified
}

type gzipResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	decided     bool
	compress    bool
	buf         bytes.Buffer
	gz          *gzip.Writer
}

func (w *gzipResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gzipResponseWriter) Flush() {
	if !w.decided {
		_ = w.decideAndFlush(false)
	}
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status = code
	w.wroteHeader = true
	if !statusAllowsGzipBody(code) || w.Header().Get("Content-Encoding") != "" {
		w.decided = true
		w.compress = false
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.wroteHeader = true
		w.status = http.StatusOK
	}
	if w.decided {
		if w.compress {
			return w.gz.Write(p)
		}
		return w.ResponseWriter.Write(p)
	}
	w.buf.Write(p)
	if w.buf.Len() < gzipMinBytes {
		return len(p), nil
	}
	if err := w.decideAndFlush(false); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *gzipResponseWriter) decideAndFlush(eof bool) error {
	if w.decided {
		return nil
	}
	w.decided = true
	hdr := w.Header()
	shouldCompress := statusAllowsGzipBody(w.status) &&
		hdr.Get("Content-Encoding") == "" &&
		isGzipCompressibleContentType(hdr.Get("Content-Type")) &&
		w.buf.Len() >= gzipMinBytes

	if !shouldCompress {
		w.compress = false
		if eof && !w.wroteHeader {
			return nil
		}
		w.wroteHeader = true
		w.ResponseWriter.WriteHeader(w.status)
		if w.buf.Len() > 0 {
			_, err := w.ResponseWriter.Write(w.buf.Bytes())
			w.buf.Reset()
			return err
		}
		return nil
	}

	w.compress = true
	w.wroteHeader = true
	hdr.Del("Content-Length")
	hdr.Set("Content-Encoding", "gzip")
	addVaryHeader(hdr, "Accept-Encoding")
	w.ResponseWriter.WriteHeader(w.status)
	gz := gzipWriterPool.Get().(*gzip.Writer)
	gz.Reset(w.ResponseWriter)
	w.gz = gz
	_, err := w.gz.Write(w.buf.Bytes())
	w.buf.Reset()
	return err
}

func (w *gzipResponseWriter) finish() {
	if !w.decided {
		_ = w.decideAndFlush(true)
	}
	if w.gz != nil {
		_ = w.gz.Close()
		w.gz.Reset(io.Discard)
		gzipWriterPool.Put(w.gz)
		w.gz = nil
	}
}

func addVaryHeader(h http.Header, token string) {
	for _, existing := range h.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}
