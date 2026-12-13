package httpapi

// 目录树端点测试：树结构（含新建目录后出现）、fileCount 只计直接文件、
// POST 新建目录幂等、穿越拒绝、参数缺失 400、库不存在 404。

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"qimeng-media/server/internal/httpapi/gen"
)

func dirsTree(t *testing.T, env *testEnv, query string) gen.DirTree {
	t.Helper()
	resp := env.do(t, http.MethodGet, "/api/v1/dirs"+query, "")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("目录树期望 200，得到 %d", resp.StatusCode)
	}
	var tree gen.DirTree
	if err := json.NewDecoder(resp.Body).Decode(&tree); err != nil {
		t.Fatalf("解析目录树失败: %v", err)
	}
	return tree
}

func TestDirsTreeStructure(t *testing.T) {
	env := newTestEnv(t)
	// testEnv 库根有 3 个直接文件（a.jpg/b.jpg/c.mp4），无子目录
	tree := dirsTree(t, env, "?libraryId="+env.libID)
	if tree.Path == nil || *tree.Path != "" {
		t.Errorf("根节点 path = %v, 期望空串", tree.Path)
	}
	if tree.FileCount == nil || *tree.FileCount != 3 {
		t.Errorf("根 fileCount = %v, 期望 3", tree.FileCount)
	}
	// 新建两级目录后再查：树里出现，父节点 fileCount 不变（目录不计文件）
	resp := env.do(t, http.MethodPost, "/api/v1/dirs",
		`{"path":"2026/夏","libraryId":"`+env.libID+`"}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("新建目录期望 201，得到 %d", resp.StatusCode)
	}
	tree = dirsTree(t, env, "?libraryId="+env.libID)
	if tree.Dirs == nil || len(*tree.Dirs) != 1 || *(*tree.Dirs)[0].Path != "2026" {
		t.Fatalf("目录树应含 2026 节点: %+v", tree.Dirs)
	}
	summer := (*tree.Dirs)[0]
	if summer.Dirs == nil || len(*summer.Dirs) != 1 || *(*summer.Dirs)[0].Path != "2026/夏" {
		t.Errorf("2026 下应有 夏 子节点: %+v", summer.Dirs)
	}
	if *summer.FileCount != 0 {
		t.Errorf("空目录 fileCount 应 0: %v", summer.FileCount)
	}
	// 磁盘真实存在
	if _, err := os.Stat(filepath.Join(env.media, "2026", "夏")); err != nil {
		t.Errorf("目录未真实落盘: %v", err)
	}
}

// TestDirsTreeNaturalSort 确认目录树按文件名自然序排列（2 < 10、ASCII 大小写折叠、
// 嵌套子目录递归生效）。
func TestDirsTreeNaturalSort(t *testing.T) {
	env := newTestEnv(t)
	// 用不同编号/字母避免 Windows 大小写不敏感文件系统下同名目录碰撞，
	// 同时验证数字自然序（2 < 10）与 ASCII 大小写折叠（a2 < A10 < B1）。
	for _, dir := range []string{
		"朱诺 10",
		"朱诺 2",
		"朱诺 1",
		"B1",
		"A10",
		"a2",
		"朱诺 2/第 10 话",
		"朱诺 2/第 2 话",
	} {
		resp := env.do(t, http.MethodPost, "/api/v1/dirs",
			`{"path":"`+dir+`","libraryId":"`+env.libID+`"}`)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("新建目录 %q 期望 201，得到 %d", dir, resp.StatusCode)
		}
	}
	tree := dirsTree(t, env, "?libraryId="+env.libID)
	if tree.Dirs == nil {
		t.Fatalf("期望返回子目录列表")
	}
	gotTop := make([]string, 0, len(*tree.Dirs))
	var juno2 *gen.DirTree
	for i := range *tree.Dirs {
		node := &(*tree.Dirs)[i]
		gotTop = append(gotTop, *node.Path)
		if *node.Path == "朱诺 2" {
			juno2 = node
		}
	}
	wantTop := []string{"a2", "A10", "B1", "朱诺 1", "朱诺 2", "朱诺 10"}
	if len(gotTop) != len(wantTop) {
		t.Fatalf("顶层目录数=%d (%v), 期望 %v", len(gotTop), gotTop, wantTop)
	}
	for i := range wantTop {
		if gotTop[i] != wantTop[i] {
			t.Fatalf("顶层目录顺序=%v, 期望 %v", gotTop, wantTop)
		}
	}
	if juno2 == nil || juno2.Dirs == nil || len(*juno2.Dirs) != 2 {
		t.Fatalf("朱诺 2 应含 2 个子目录: %+v", juno2)
	}
	if got := []string{*(*juno2.Dirs)[0].Path, *(*juno2.Dirs)[1].Path}; got[0] != "朱诺 2/第 2 话" || got[1] != "朱诺 2/第 10 话" {
		t.Fatalf("子目录顺序=%v, 期望 [朱诺 2/第 2 话 朱诺 2/第 10 话]", got)
	}
}

// TestDirsPostIdempotent：重复新建同一目录仍 201（MkdirAll 幂等）。
func TestDirsPostIdempotent(t *testing.T) {
	env := newTestEnv(t)
	for i := 0; i < 2; i++ {
		resp := env.do(t, http.MethodPost, "/api/v1/dirs",
			`{"path":"相册","libraryId":"`+env.libID+`"}`)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("第 %d 次新建期望 201，得到 %d", i+1, resp.StatusCode)
		}
	}
}

func TestDirsBadRequests(t *testing.T) {
	env := newTestEnv(t)
	// 缺 libraryId
	resp := env.do(t, http.MethodGet, "/api/v1/dirs", "")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("缺 libraryId 期望 400，得到 %d", resp.StatusCode)
	}
	// 库不存在
	resp = env.do(t, http.MethodGet, "/api/v1/dirs?libraryId=00000000-0000-0000-0000-000000000000", "")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("库不存在期望 404，得到 %d", resp.StatusCode)
	}
	// 新建目录穿越
	resp = env.do(t, http.MethodPost, "/api/v1/dirs",
		`{"path":"../escape","libraryId":"`+env.libID+`"}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("穿越路径期望 400，得到 %d", resp.StatusCode)
	}
	// 新建目录缺 libraryId
	resp = env.do(t, http.MethodPost, "/api/v1/dirs", `{"path":"x"}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("POST 缺 libraryId 期望 400，得到 %d", resp.StatusCode)
	}
}
