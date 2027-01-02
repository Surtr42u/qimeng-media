// dirs.go：目录树端点（文件整理用：上传选目标目录、移动选目标目录）。
// 目录是文件系统的现实（不是库表视图）——空目录在库表里无痕迹但
// 整理时必须可选它，所以遍历磁盘而非聚合 assets 表。
package httpapi

import (
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store/natsort"
)

// GetApiV1Dirs 目录树。libraryId 协议必填（目录树必须锚定单一库根，
// 缺省无明确语义；openapi 已标 required，此处校验是防御性兜底），
// 库不存在 404。
func (s *Server) GetApiV1Dirs(w http.ResponseWriter, r *http.Request, params gen.GetApiV1DirsParams) {
	if params.LibraryId == "" {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "libraryId 必填（目录树锚定单一库）")
		return
	}
	lib, err := s.readQueries().GetLibrary(r.Context(), params.LibraryId)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, codeNotFound, "库不存在")
		return
	}
	if err != nil {
		s.internalErr(w, "查询库", err)
		return
	}
	// R3（审计 2026-09-20）：树构建=全量递归遍历磁盘，按 libraryId 做 10s
	// TTL + singleflight 进程内缓存，合并并发冷请求避免重复遍历机械盘。
	tree := s.dirs.getOrBuild(params.LibraryId, func() gen.DirTree {
		return buildDirTree(lib.RootPath, "")
	})
	writeJSON(w, http.StatusOK, tree)
}

// buildDirTree 递归组装 DirTree。fileCount = 该目录直接子文件数
// （不递归——"进这个目录有多少文件"，子目录的计数在各自节点上）。
// 路径用 '/' 分隔（协议层统一 slash 形态，与 assets.rel_path 一致）。
// 单个子目录读失败跳过（权限/并发删除）：树是浏览辅助，不因一处
// 抖动整体 500。
func buildDirTree(root, rel string) gen.DirTree {
	if !filing.PathWithinRoot(root, root) {
		return gen.DirTree{Path: &rel}
	}
	dirRoot, err := os.OpenRoot(root)
	if err != nil {
		return gen.DirTree{Path: &rel}
	}
	defer filing.CloseRoot(dirRoot)
	return buildDirTreeInRoot(dirRoot, rel)
}

func buildDirTreeInRoot(root *os.Root, rel string) gen.DirTree {
	entries, err := fs.ReadDir(root.FS(), path.Join(".", rel))
	if err != nil {
		p := rel
		fc := 0
		return gen.DirTree{Path: &p, FileCount: &fc}
	}
	dirs := make([]gen.DirTree, 0, len(entries))
	fileCount := 0
	for _, e := range entries {
		// os.Root 已把遍历锚定在库根内；符号链接直接由 DirEntry.Type() 过滤，
		// 仅对子目录追加 PathWithinRoot 校验（兼顾 Windows 目录联接点），免除每个普通文件的逐层 Lstat/Readlink。
		if e.Type()&os.ModeSymlink != 0 {
			continue
		}
		if e.IsDir() {
			if !filing.PathWithinRoot(root.Name(), filepath.Join(root.Name(), filepath.FromSlash(rel), e.Name())) {
				continue
			}
			child := e.Name()
			if rel != "" {
				child = rel + "/" + e.Name()
			}
			dirs = append(dirs, buildDirTreeInRoot(root, child))
			continue
		}
		fileCount++
	}
	slices.SortFunc(dirs, func(a, b gen.DirTree) int {
		return natsort.Compare(*a.Path, *b.Path)
	})
	p, fc := rel, fileCount
	return gen.DirTree{Path: &p, Dirs: &dirs, FileCount: &fc}
}

// PostApiV1Dirs 新建目录（库内任意层级，DOMAIN_RULES §9）。
// 幂等语义：目录已存在视为成功（MkdirAll），重复点击无害。
func (s *Server) PostApiV1Dirs(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path      string `json:"path"`
		LibraryID string `json:"libraryId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.LibraryID == "" {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "libraryId 必填")
		return
	}
	lib, err := s.q.GetLibrary(r.Context(), req.LibraryID)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, codeNotFound, "库不存在")
		return
	}
	if err != nil {
		s.internalErr(w, "查询库", err)
		return
	}
	rel, err := filing.NormalizeRelPath(req.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "目录路径不合法")
		return
	}
	target := filepath.Join(lib.RootPath, filepath.FromSlash(rel))
	// SECURITY 红线 1 的 handler 侧兜底（与 media 直链/trash 同一纵深防御
	// 模式）：rel 虽已过 NormalizeRelPath，Join 后仍强制验根内——库行/配置
	// 被污染时的最后一道闸。
	if !filing.PathWithinRoot(lib.RootPath, target) {
		s.logger.Error("目录路径越界，已拦截", "libraryId", lib.ID, "rel", rel)
		writeErr(w, http.StatusBadRequest, codePathEscape, "目录路径不合法")
		return
	}
	root, err := os.OpenRoot(lib.RootPath)
	if err != nil {
		s.internalErr(w, "打开媒体库根", err)
		return
	}
	defer filing.CloseRoot(root)
	if err := root.MkdirAll(filepath.FromSlash(rel), dirPerm); err != nil {
		s.internalErr(w, "创建目录", err)
		return
	}
	// 服务端自身建目录 → 该库目录树缓存即时失效（新目录立即可见；
	// dirs_cache.go 文件头说明 upload/move 的 MkdirAll 为何不接失效）。
	s.dirs.invalidate(req.LibraryID)
	w.WriteHeader(http.StatusCreated)
}
