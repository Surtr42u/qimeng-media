package architecture_test

// author_tx_boundaries_test.go：httpapi 事务边界的 AST 回归门禁（ADR-0019 / P7-1）。
// 最初锁定已迁移的 author_edit.go / authors_manage.go，现已随 P7-1 扩展至
// server/internal/httpapi/ 全部非测试 .go 文件：所有多步事务必须下沉到专职
// 编排包（authoredit / mediawrite / eventstats / recommendfeed 等），handler 内
// 不得再出现 Begin/BeginTx/WithTx 调用，防止业务事务回流。
// 业务包不反向依赖 HTTP/SDK 由 .golangci.yml 的 depguard 两条红线强制。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// txCallNames 是事务所有权标志：出现任一调用即视为在自行开/传事务。
// Begin/BeginTx 开启事务；WithTx 把连接包装成事务查询集（httpapi 侧持有
// 它同样意味着 handler 在拼事务）。
var txCallNames = map[string]bool{"Begin": true, "BeginTx": true, "WithTx": true}

// txBoundaryViolations 解析单个 Go 源文件（src 为 nil 时按路径读盘，否则
// 解析内嵌源码——正反例 fixture 用），返回其中事务调用 的位置与名称。
// 检查器本体抽成函数，使正反例与真实文件共用同一条判定路径。
func txBoundaryViolations(t *testing.T, fset *token.FileSet, filename string, src any) []string {
	t.Helper()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", filename, err)
	}
	var violations []string
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if txCallNames[selector.Sel.Name] {
			// pos.String() 自带 "file:line:col" 形态，直接拼接调用名。
			violations = append(violations, fset.Position(call.Pos()).String()+" "+selector.Sel.Name)
		}
		return true
	})
	return violations
}

// TestMigratedAuthorHandlersDoNotOwnTransactions：两个已迁移 handler 的
// 真实源文件必须零事务调用。
func TestMigratedAuthorHandlersDoNotOwnTransactions(t *testing.T) {
	for _, name := range []string{"author_edit.go", "authors_manage.go"} {
		path := filepath.Join("..", "httpapi", name)
		fset := token.NewFileSet()
		if violations := txBoundaryViolations(t, fset, path, nil); len(violations) > 0 {
			t.Errorf("%s: 作者事务应由 authoredit 用例持有，handler 内发现事务调用：%s",
				name, strings.Join(violations, "；"))
		}
	}
}

// TestAllHTTPAPIHandlersDoNotOwnTransactions：遍历 server/internal/httpapi/
// 全部非测试 .go 文件，强制零 Begin/BeginTx/WithTx 调用（ADR-0019 / P7-1）。
func TestAllHTTPAPIHandlersDoNotOwnTransactions(t *testing.T) {
	dir := filepath.Join("..", "httpapi")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", dir, err)
	}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		path := filepath.Join(dir, name)
		fset := token.NewFileSet()
		if violations := txBoundaryViolations(t, fset, path, nil); len(violations) > 0 {
			t.Errorf("%s: httpapi 禁止自行开启或持有事务（应下沉至业务编排包），发现调用：%s",
				name, strings.Join(violations, "；"))
		}
	}
	if checked == 0 {
		t.Fatalf("%s 未扫描到任何生产 Go 文件", dir)
	}
}

// TestTxBoundaryCheckerFlagsTransactionCalls：检查器正例——三种事务调用
// 形态（裸 Begin、带参 BeginTx、WithTx）都必须命中；同一行不合并计数。
func TestTxBoundaryCheckerFlagsTransactionCalls(t *testing.T) {
	fixture := `package fixture

import "context"

func own(s *stub) {
	tx, err := s.conn.Begin()
	_ = err
	tx2, err2 := s.conn.BeginTx(context.Background(), nil)
	_, _ = tx2, err2
	q := s.q.WithTx(tx)
	_ = q
}
`
	fset := token.NewFileSet()
	violations := txBoundaryViolations(t, fset, "fixture.go", fixture)
	if len(violations) != 3 {
		t.Fatalf("正例期望命中 3 处事务调用，得到 %d 处：%v", len(violations), violations)
	}
	for _, want := range []string{"Begin", "BeginTx", "WithTx"} {
		found := false
		for _, v := range violations {
			if strings.HasSuffix(v, " "+want) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("正例未命中 %s：%v", want, violations)
		}
	}
}

// TestTxBoundaryCheckerAllowsNonTransactionCode：检查器反例——用例调用、
// 普通方法调用、以及取事务方法的值但不调用（SelectorExpr 而非 CallExpr）
// 都不得误报。
func TestTxBoundaryCheckerAllowsNonTransactionCode(t *testing.T) {
	fixture := `package fixture

import "context"

func clean(s *stub, ctx context.Context) error {
	if err := s.authorEdit.ReplaceAssetAuthors(ctx, "a", nil, nil); err != nil {
		return err
	}
	fn := s.conn.Begin // 值引用不是调用：不构成本地事务边界
	_ = fn
	return s.doWork(ctx)
}
`
	fset := token.NewFileSet()
	if violations := txBoundaryViolations(t, fset, "fixture.go", fixture); len(violations) != 0 {
		t.Fatalf("反例不应命中任何事务调用：%v", violations)
	}
}
