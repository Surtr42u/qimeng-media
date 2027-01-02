// spa.go：Web SPA 构建产物（web/dist）静态托管。
// 为什么需要它：M2 起服务端随附托管前端构建产物（单端口部署），
// 产物缺失/未构建时回退内嵌验收页（M1 行为，见 page.go），服务不挂。
// 静态文件防路径穿越：目录用 os.Root 锚定（与 trash.go 的防 TOCTOU
// 同一标准库底座），os.Root 原生拒绝绝对路径与 ".." 段（Go 1.24+）。
package httpapi

import (
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 带内容哈希的构建产物（/assets/**、/icons/**）用 media.go 的
// contentAddressedCacheControl：vite 构建输出 hash 文件名，文件名即内容
// 身份（前端构建改名 = 换 URL，永远不会请求到旧文件），与缩略图缓存键
// 同属"键即内容身份"，共用同一策略常量（单一来源，不再双写）。

// noCacheControl 无 hash 入口页的缓存策略（SPA index.html 与内嵌验收页
// page.go 共用单源）：内容变化必须立即可见，短缓存会推迟发布；no-cache
// 是构建类静态站点的标准做法。
const noCacheControl = "no-cache"

// spaHandler 服务 web/dist 构建产物：命中文件直发，未命中的非文件路径
// 回退 index.html（SPA 前端路由）。
type spaHandler struct {
	root   *os.Root
	dist   string
	logger *slog.Logger
}

// newSPAHandler 把 staticDir 包装成 os.Root 并构造 handler。
// staticDir 相对或绝对路径均可（相对 server 启动工作目录——默认
// "../web/dist" 即依赖这一约定，见 config.WebConfig 注释）。
func newSPAHandler(staticDir string, logger *slog.Logger) (*spaHandler, error) {
	root, err := os.OpenRoot(staticDir)
	if err != nil {
		return nil, err
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &spaHandler{root: root, dist: staticDir, logger: logger}, nil
}

// spaReady 探测静态目录是否可用于 SPA 托管：目录存在且 index.html 可读。
// 探测失败不算错误——调用方回退内嵌验收页（M1 行为不变，本机未构建
// web/dist 是常态；服务必须能带一份缺失产物正常启动）。
func spaReady(staticDir string) bool {
	if staticDir == "" {
		return false // 空配置 = 显式禁用 SPA 托管
	}
	info, err := os.Stat(filepath.Join(staticDir, "index.html"))
	return err == nil && !info.IsDir()
}

// resolveStaticDir 在相对静态目录按当前工作目录不可用时，改按可执行文件
// 所在目录解析一次。默认 "../web/dist" 依赖 server/ 工作目录约定；从仓库
// 根、桌面壳或计划任务等其它目录启动时，旧行为会静默回退内嵌验收页
// （桌面端因此显示 M1 页）。仅在 cwd 解析失败时兜底，显式绝对路径与正常
// 部署语义不变。
func resolveStaticDir(staticDir, exeDir string) string {
	if staticDir == "" || filepath.IsAbs(staticDir) || spaReady(staticDir) || exeDir == "" {
		return staticDir
	}
	candidate := filepath.Join(exeDir, staticDir)
	if spaReady(candidate) {
		return candidate
	}
	return staticDir
}

// ServeHTTP 一次请求的四条判定路径：
//  1. 文件存在（非目录）→ 直发（内容寻址缓存头见 serveFile）；
//  2. 路径命中目录（如 /assets/）→ 走回退；
//  3. 文件不存在但带扩展名（/assets/xxx.js 已被构建改名）→ 404：
//     回退 index.html 会让浏览器拿 HTML 当 JS/CSS 解析，报错反而难排查；
//  4. 其余（前端路由 /library/123）→ 回退 index.html。
//
// 文件系统错误（权限/IO）在打开文件失败时也走回退：日志留痕，页面可用性优先。
func (h *spaHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rel := strings.TrimPrefix(r.URL.Path, "/")
	if rel == "" {
		rel = "index.html"
	}
	f, err := h.root.Open(rel)
	if err == nil {
		info, statErr := f.Stat()
		if statErr != nil || info.IsDir() {
			// 目录：关闭句柄，按"未命中"走回退（/assets/ 不带文件名的
			// 请求不会发生在真实页面里，回退兜底即可）。
			h.closeOpened(f, rel)
		} else {
			defer func() { h.closeOpened(f, rel) }()
			h.serveFile(w, r, rel, f, info)
			return
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		// 文件系统错误（权限/IO/目录被换）：不用 500 拒绝用户——
		// 回退 index.html 保证页面可用；错误留痕便于排查（文件被删/
		// 权限漂移这类"构建产物被破坏"场景日志里要有线索）。
		h.logger.Warn("SPA 静态文件打开失败，回退 index.html", "path", rel, "err", err)
	}
	// 回退条件：非 /api/ 前缀（API 404 必须保持 404，不能让前端路由吞掉
	// 拼错的接口地址——那是客户端 bug 的遮羞布）且非文件路径（带扩展名
	// 的未命中 = 文件确实不存在，404 语义）。
	if strings.HasPrefix(r.URL.Path, "/api/") || filepath.Ext(r.URL.Path) != "" {
		http.NotFound(w, r)
		return
	}
	h.serveIndexFallback(w, r)
}

// serveFile 按内容类型设置缓存头后直发文件。
// 缓存策略（web 构建约定）：/assets/**、/icons/**、/fonts/** → immutable
// 长缓存；HTML 与其他文件 → no-cache（短缓存/不缓存）。
func (h *spaHandler) serveFile(w http.ResponseWriter, r *http.Request, rel string, f *os.File, info fs.FileInfo) {
	w.Header().Set("Cache-Control", spaCacheControl(rel))
	// 字体 MIME：Go 内置表与部分精简 Linux 镜像的 /etc/mime.types 不含 woff2，
	// ServeContent 会按内容嗅探成 application/octet-stream。浏览器 @font-face
	// 通常仍能解码，但显式声明类型更稳（缓存/CDN/排障都依赖它）。
	if ct, ok := webFontContentTypes[strings.ToLower(filepath.Ext(rel))]; ok {
		w.Header().Set("Content-Type", ct)
	}
	// modTime 参与 ServeContent 的 If-Modified-Since 条件请求（复用 ServeHTTP 已得的 info，免二次 f.Stat）；
	// 文件名带扩展名喂给 ServeContent 做 Content-Type 推断（js/css/svg/...）。
	var mod time.Time
	if info != nil {
		mod = info.ModTime()
	}
	http.ServeContent(w, r, filepath.Base(rel), mod, f)
}

// webFontContentTypes 静态字体扩展名 → MIME（外挂字幕随包字体，2026-11-28 第二批）。
var webFontContentTypes = map[string]string{
	".woff2": "font/woff2",
	".woff":  "font/woff",
	".ttf":   "font/ttf",
	".otf":   "font/otf",
}

// spaCacheControl 判定单文件缓存头（见 serveFile 注释）。
func spaCacheControl(rel string) string {
	if strings.HasPrefix(rel, "assets/") || strings.HasPrefix(rel, "icons/") || strings.HasPrefix(rel, "fonts/") {
		return contentAddressedCacheControl
	}
	return noCacheControl
}

// serveIndexFallback 回退路径：优先发 dist/index.html（前端路由入口页），
// 读取失败（运行期 dist 被删/权限漂移）时日志留痕并落到内嵌验收页——
// 多一层兜底保证根路径永远有页面返回（页面可用性优先于页面内容）。
func (h *spaHandler) serveIndexFallback(w http.ResponseWriter, r *http.Request) {
	f, err := h.root.Open("index.html")
	if err == nil {
		defer func() { h.closeOpened(f, "index.html") }()
		w.Header().Set("Cache-Control", noCacheControl)
		var mod time.Time
		if info, statErr := f.Stat(); statErr == nil {
			mod = info.ModTime()
		}
		http.ServeContent(w, r, "index.html", mod, f)
		return
	}
	if !errors.Is(err, fs.ErrNotExist) {
		h.logger.Warn("SPA 回退页读取失败，使用内嵌验收页", "err", err)
	}
	serveIndex(w, r)
}

// closeOpened SPA 静态文件句柄收尾口（Q6 忽略错误清理批）：只读句柄且响应
// 已/将由 ServeContent 写出，Close 失败不影响结果，但句柄泄漏在 Windows 下
// 会挂住 web 目录，告警留痕。
func (h *spaHandler) closeOpened(f fs.File, rel string) {
	if err := f.Close(); err != nil {
		h.logger.Warn("SPA 静态文件句柄关闭失败", "path", rel, "error", err)
	}
}
