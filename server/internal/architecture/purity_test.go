// Package architecture_test 检查纯算法包的直接依赖；不把该检查当成形式化纯度证明。
package architecture_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 白名单仅允许内存算法/文本/时间等标准包；新增 IO 或第三方包装必须失败，
// 防止只禁 os/net 后被另一个业务包间接引入。变更白名单须同步架构专题。
var algorithmImports = strings.Fields(`bytes cmp container/heap crypto/sha256 encoding/hex
encoding/json errors fmt hash/fnv math math/rand math/rand/v2 path path/filepath regexp
slices sort strconv strings sync sync/atomic time unicode unicode/utf8`)

// perceptualHashImports 是 perceptualhash 包允许的直接依赖白名单（Phase 6 D-13 / P7-1）：
// 仅允许纯内存/图像标准库与纯 Go WebP 解码器，严禁 os/os/exec/net/database/sql
// 及其他业务包，防止缩略图感知哈希绕入原件读写、ffmpeg 子进程或数据库操作。
var perceptualHashImports = strings.Fields(`bytes cmp crypto/sha256 encoding/hex
errors fmt image image/color image/draw image/gif image/jpeg image/png io
math math/bits slices sort strconv strings golang.org/x/image/webp`)

func makeAllowedSet(pkgs []string) map[string]bool {
	allowed := make(map[string]bool, len(pkgs))
	for _, name := range pkgs {
		allowed[name] = true
	}
	return allowed
}

func checkPackageImports(t *testing.T, pkg string, allowed map[string]bool, reason string) {
	t.Helper()
	dir := filepath.Join("..", pkg)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		checked++
		name := filepath.Join(dir, entry.Name())
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range file.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !allowed[path] {
				t.Errorf("%s: %s禁止依赖 %s；IO/编排请下沉其他业务包", name, reason, path)
			}
		}
	}
	if checked == 0 {
		t.Fatalf("%s 未扫描到任何生产 Go 文件", dir)
	}
}

func TestAlgorithmDependencies(t *testing.T) {
	allowed := makeAllowedSet(algorithmImports)
	for _, pkg := range []string{"recommend", "stats", "authoring", "sourcematcher"} {
		checkPackageImports(t, pkg, allowed, "纯算法")
	}
}

func TestPerceptualHashDependencies(t *testing.T) {
	allowed := makeAllowedSet(perceptualHashImports)
	checkPackageImports(t, "perceptualhash", allowed, "感知哈希纯计算包")
}
