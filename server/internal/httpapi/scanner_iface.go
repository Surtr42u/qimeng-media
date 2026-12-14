package httpapi

import (
	"context"
	"errors"

	"qimeng-media/server/internal/sourcematcher"
)

// Scanner 是 httpapi 对扫描器的最小依赖抽象。
//
// 为什么在 httpapi 内定义接口而不是直接依赖 internal/scanner：扫描器
// 由并行任务实现（M1 里程碑拆分），接口收窄到"触发一次库扫描"这一端点
// 所需的最小面，组装方（main）负责把真实 scanner 适配进来——依赖倒置
// 让两侧可以独立编译、独立测试。
//
// 契约：Scan 触发一次异步全量扫描后立即返回（进度经 events 总线以
// scan.progress 主题推送）；返回错误表示"触发失败"（如扫描器未装配）。
type Scanner interface {
	Scan(ctx context.Context, libraryID string) error
	// EnrichAsset 单资产重富化（出处/角色重算，M3 SourceMatcher）：
	// 移动/重命名端点写入成功后调用——文件名变了而 size+mtime 没变，
	// 扫描器不会重 ingest，必须由写入路径显式触发（失败调用方降级，
	// 重扫自愈）。
	EnrichAsset(ctx context.Context, libraryID, assetID string) error
	// UpdateCustomSources 运行期替换用户自定义出处（PUT /sources/custom
	// 在持久化之后同步调用）：立即对后续匹配生效（含清匹配缓存）。
	UpdateCustomSources(ctx context.Context, names []string) error
	// UpdateCustomGroups 运行期替换用户自定义出处组（PUT /sources/custom-groups
	// 在持久化之后同步调用，ADR-0033）：立即对后续匹配生效（含清匹配缓存）。
	UpdateCustomGroups(ctx context.Context, groups []sourcematcher.SourceGroup) error
	// UpdateStopWords 运行期替换停用词追加层（PUT /sources/custom-groups
	// stopWords 字段非 nil 时在持久化之后同步调用，ADR-0033）：立即对兜底
	// 提取层生效（内置基线恒生效，含清匹配缓存）。
	UpdateStopWords(ctx context.Context, words []string) error
	// RecomputeEnrichment 对单库全部资产重算富化（自定义出处变更后的
	// 存量传导）：库内资产 size+mtime 未变时全量扫描只跳过，必须显式重算。
	RecomputeEnrichment(ctx context.Context, libraryID string) error
	// CancelLibraryScan 主动取消指定库的在途扫描（删库或停用库时调用）。
	// 契约：线程安全、幂等、立即返回不阻塞 HTTP 请求，不影响其他正常库。
	CancelLibraryScan(libraryID string)
}

// ErrScannerUnavailable 表示扫描器尚未装配（M1 占位实现返回它）。
// handler 据此返回 503，让客户端能区分"功能没接"与"服务器坏了"。
var ErrScannerUnavailable = errors.New("httpapi: 扫描器未装配")

// ErrScanAlreadyRunning 表示该库已有一次扫描在进行中（handler 映射 409）。
// 由 main 的扫描适配器在触发前判定返回——httpapi 不感知扫描器内部状态。
var ErrScanAlreadyRunning = errors.New("httpapi: 该库扫描进行中")

// noScanner 是 Scanner 的占位实现：真实扫描器完成前，扫描端点返回 503。
// 组装时若 Deps.Scanner 为 nil 也自动落到它——宁可用显式错误交换隐式 nil panic。
type noScanner struct{}

func (noScanner) Scan(context.Context, string) error { return ErrScannerUnavailable }

func (noScanner) EnrichAsset(context.Context, string, string) error { return ErrScannerUnavailable }

func (noScanner) UpdateCustomSources(context.Context, []string) error {
	return ErrScannerUnavailable
}

func (noScanner) UpdateCustomGroups(context.Context, []sourcematcher.SourceGroup) error {
	return ErrScannerUnavailable
}

func (noScanner) UpdateStopWords(context.Context, []string) error {
	return ErrScannerUnavailable
}

func (noScanner) RecomputeEnrichment(context.Context, string) error {
	return ErrScannerUnavailable
}

func (noScanner) CancelLibraryScan(string) {}
