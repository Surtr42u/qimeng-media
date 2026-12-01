package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/sourcematcher"
)

// cancelableTestScanner 模拟按库独立可取消的异步扫描器，验证删库与停用库
// 立即触发 CancelLibraryScan 且仅取消目标库、不阻塞 HTTP 请求。
type cancelableTestScanner struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
	started map[string]chan struct{}
	release map[string]chan struct{}
	done    map[string]chan error
}

func newCancelableTestScanner() *cancelableTestScanner {
	return &cancelableTestScanner{
		cancels: make(map[string]context.CancelFunc),
		started: make(map[string]chan struct{}),
		release: make(map[string]chan struct{}),
		done:    make(map[string]chan error),
	}
}

func (s *cancelableTestScanner) Scan(_ context.Context, libraryID string) error {
	s.mu.Lock()
	if _, busy := s.cancels[libraryID]; busy {
		s.mu.Unlock()
		return ErrScanAlreadyRunning
	}
	scanCtx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	s.cancels[libraryID] = cancel
	s.started[libraryID] = started
	s.release[libraryID] = release
	s.done[libraryID] = done
	s.mu.Unlock()

	go func() {
		defer cancel()
		close(started)
		var err error
		select {
		case <-scanCtx.Done():
			err = scanCtx.Err()
		case <-release:
			err = nil
		}
		s.mu.Lock()
		delete(s.cancels, libraryID)
		s.mu.Unlock()
		done <- err
	}()
	return nil
}

func (s *cancelableTestScanner) CancelLibraryScan(libraryID string) {
	s.mu.Lock()
	cancel := s.cancels[libraryID]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *cancelableTestScanner) waitStarted(t *testing.T, libraryID string) {
	t.Helper()
	s.mu.Lock()
	ch := s.started[libraryID]
	s.mu.Unlock()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("库 %s 扫描未启动", libraryID)
	}
}

func (s *cancelableTestScanner) doneCh(libraryID string) <-chan error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done[libraryID]
}

func (s *cancelableTestScanner) finish(libraryID string) {
	s.mu.Lock()
	ch := s.release[libraryID]
	s.mu.Unlock()
	close(ch)
}

func (s *cancelableTestScanner) EnrichAsset(context.Context, string, string) error { return nil }
func (s *cancelableTestScanner) UpdateCustomSources(context.Context, []string) error {
	return nil
}
func (s *cancelableTestScanner) UpdateCustomGroups(context.Context, []sourcematcher.SourceGroup) error {
	return nil
}
func (s *cancelableTestScanner) UpdateStopWords(context.Context, []string) error { return nil }
func (s *cancelableTestScanner) RecomputeEnrichment(context.Context, string) error {
	return nil
}

func registerTestLibrary(t *testing.T, env *testEnv, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]string{"name": name, "rootPath": dir})
	if err != nil {
		t.Fatal(err)
	}
	resp := env.do(t, http.MethodPost, "/api/v1/libraries", string(payload))
	defer closeBody(resp)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("注册库 %s 期望 201，得到 %d", name, resp.StatusCode)
	}
	var created gen.Library
	if err := decodeBody(resp, &created); err != nil || created.Id == nil {
		t.Fatalf("解析注册库响应失败: %v", err)
	}
	return *created.Id
}

func triggerLibraryScan(t *testing.T, env *testEnv, libraryID string) {
	t.Helper()
	resp := env.do(t, http.MethodPost, "/api/v1/libraries/"+libraryID+"/scan", "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("触发库 %s 扫描期望 202，得到 %d", libraryID, resp.StatusCode)
	}
}

func TestDeleteLibraryCancelsInFlightScanWithoutAffectingOther(t *testing.T) {
	env := newTestEnv(t)
	sc := newCancelableTestScanner()
	env.s.SetScanner(sc)

	libA := registerTestLibrary(t, env, "lib-del-a")
	libB := registerTestLibrary(t, env, "lib-del-b")
	t.Cleanup(func() {
		sc.CancelLibraryScan(libA)
		sc.CancelLibraryScan(libB)
	})
	triggerLibraryScan(t, env, libA)
	triggerLibraryScan(t, env, libB)
	sc.waitStarted(t, libA)
	sc.waitStarted(t, libB)

	resp := env.do(t, http.MethodDelete, "/api/v1/libraries/"+libA, "")
	defer closeBody(resp)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("删库期望 204，得到 %d", resp.StatusCode)
	}

	select {
	case err := <-sc.doneCh(libA):
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("删库后目标扫描期望 context.Canceled，实际: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("删库后目标扫描未及时取消")
	}

	select {
	case err := <-sc.doneCh(libB):
		t.Fatalf("删库不应取消其他正常库的在途扫描: %v", err)
	default:
	}

	sc.finish(libB)
	select {
	case err := <-sc.doneCh(libB):
		if err != nil {
			t.Fatalf("其他库放行后期望正常完成，实际: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("其他库放行后未完成")
	}
}

func TestDisableLibraryCancelsInFlightScanAndEnableDoesNot(t *testing.T) {
	env := newTestEnv(t)
	sc := newCancelableTestScanner()
	env.s.SetScanner(sc)

	libA := registerTestLibrary(t, env, "lib-dis-a")
	libB := registerTestLibrary(t, env, "lib-dis-b")
	t.Cleanup(func() {
		sc.CancelLibraryScan(libA)
		sc.CancelLibraryScan(libB)
	})
	triggerLibraryScan(t, env, libA)
	triggerLibraryScan(t, env, libB)
	sc.waitStarted(t, libA)
	sc.waitStarted(t, libB)

	// 保持启用（enabled=true）不应取消在途扫描。
	enableResp := env.do(t, http.MethodPut, "/api/v1/libraries/"+libA+"/enabled", `{"enabled":true}`)
	defer closeBody(enableResp)
	if enableResp.StatusCode != http.StatusNoContent {
		t.Fatalf("启用库期望 204，得到 %d", enableResp.StatusCode)
	}
	select {
	case err := <-sc.doneCh(libA):
		t.Fatalf("enabled=true 不应取消在途扫描: %v", err)
	default:
	}

	// 停用库（enabled=false）必须立即取消目标库扫描，不影响 libB。
	disableResp := env.do(t, http.MethodPut, "/api/v1/libraries/"+libA+"/enabled", `{"enabled":false}`)
	defer closeBody(disableResp)
	if disableResp.StatusCode != http.StatusNoContent {
		t.Fatalf("停用库期望 204，得到 %d", disableResp.StatusCode)
	}
	if state := env.s.scanStates.get(libA); state != gen.LibraryScanStateIdle {
		t.Fatalf("停用库后扫描态应复位为 idle，实际 %s", state)
	}

	select {
	case err := <-sc.doneCh(libA):
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("停用库后目标扫描期望 context.Canceled，实际: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("停用库后目标扫描未及时取消")
	}

	select {
	case err := <-sc.doneCh(libB):
		t.Fatalf("停用库不应取消其他正常库的在途扫描: %v", err)
	default:
	}

	sc.finish(libB)
	select {
	case err := <-sc.doneCh(libB):
		if err != nil {
			t.Fatalf("其他库放行后期望正常完成，实际: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("其他库放行后未完成")
	}
}
