package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthcheckURLFromListen(t *testing.T) {
	cases := []struct {
		listen string
		want   string
	}{
		{":8420", "http://127.0.0.1:8420/api/v1/healthz"},
		{"0.0.0.0:18420", "http://127.0.0.1:18420/api/v1/healthz"},
		{"[::]:8420", "http://[::1]:8420/api/v1/healthz"},
		{"127.0.0.1:9999", "http://127.0.0.1:9999/api/v1/healthz"},
		{"invalid", "http://127.0.0.1:8420/api/v1/healthz"},
	}
	for _, tc := range cases {
		if got := healthcheckURLFromListen(tc.listen); got != tc.want {
			t.Errorf("healthcheckURLFromListen(%q) = %q, want %q", tc.listen, got, tc.want)
		}
	}
}

func TestResolveHealthcheckURL(t *testing.T) {
	if got := resolveHealthcheckURL("http://127.0.0.1:9000/custom", ""); got != "http://127.0.0.1:9000/custom" {
		t.Fatalf("显式 URL 应优先，实际 %q", got)
	}
	t.Setenv("QIMENG_LISTEN", ":19420")
	if got := resolveHealthcheckURL("", ""); got != "http://127.0.0.1:19420/api/v1/healthz" {
		t.Fatalf("环境变量端口应生效，实际 %q", got)
	}
}

func TestRunHealthcheckProbe(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != healthzPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	if err := runHealthcheckProbe(context.Background(), okSrv.URL+healthzPath); err != nil {
		t.Fatalf("200 探针应通过: %v", err)
	}

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failSrv.Close()

	if err := runHealthcheckProbe(context.Background(), failSrv.URL+healthzPath); err == nil {
		t.Fatal("503 探针应返回错误")
	}
}
