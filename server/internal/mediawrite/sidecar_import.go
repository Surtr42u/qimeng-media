// sidecar_import.go：受控 sidecar 标签 SQLite 导入入口与只读数据源加载（ADR-0060 / T-02）。
//
// 安全与幂等不变量：
//   - 只读打开外部 --image-db / --video-db SQLite（file:<uri>?mode=ro&_query_only=1）；
//   - 图集命名归一（后入→后入式、束缚→拘束）仅作用于 --image-db，不干扰视频池；
//   - tag_hierarchy 中出现的全部节点（含 0 资产命中子集）均入库，且严格校验无环与最大 3 级深度；
//   - 仅绑定主库 assets 中真实存在且 TagScopeForMediaType(media_type) == scope 的资产；
//   - 所有绑定自动补齐祖先、INSERT OR IGNORE 幂等、更新受影响资产 tag_set_updated_at，
//     并依靠 0031 FTS 触发器同步 assets_fts；
//   - 默认 dry-run 零写入；apply 全程单事务提交（规划与写事务见 sidecar_import_plan.go）。
package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

const (
	querySidecarHierarchy     = `SELECT parent, child FROM tag_hierarchy`
	queryImageSidecarBindings = `SELECT asset_id, tag FROM annotation_tags`
	queryVideoSidecarBindings = `SELECT asset_id, tag FROM video_tags`
)

// imageSidecarNameRenames 是 T-02 冻结的图集标签命名统一映射（仅作用于 --image-db）。
var imageSidecarNameRenames = map[string]string{
	"后入": "后入式",
	"束缚": "拘束",
}

// SidecarImportOptions 配置受控 sidecar 导入源路径与执行模式。
type SidecarImportOptions struct {
	ImageDBPath string
	VideoDBPath string
	Apply       bool
	Now         func() time.Time
}

// SidecarScopeSummary 是单个作用域（image 或 video）的 dry-run / apply 统计摘要。
type SidecarScopeSummary struct {
	Scope                 string `json:"scope"`
	SourceDB              string `json:"sourceDb"`
	TagsCreated           int    `json:"tagsCreated"`
	TagsExisting          int    `json:"tagsExisting"`
	HierarchyEdgesSet     int    `json:"hierarchyEdgesSet"`
	BindingsAdded         int    `json:"bindingsAdded"`
	AncestorBindingsAdded int    `json:"ancestorBindingsAdded"`
	SkippedMissingAsset   int    `json:"skippedMissingAsset"`
	SkippedWrongScope     int    `json:"skippedWrongScope"`
	AffectedAssets        int    `json:"affectedAssets"`
	RenamedTags           int    `json:"renamedTags"`
}

// SidecarImportSummary 是单次 sidecar 导入命令的完整汇总结果。
type SidecarImportSummary struct {
	DryRun     bool                  `json:"dryRun"`
	BackupPath string                `json:"backupPath,omitempty"`
	Scopes     []SidecarScopeSummary `json:"scopes"`
}

type sidecarBinding struct {
	AssetID string
	TagName string
}

type sidecarEdge struct {
	Parent string
	Child  string
}

type sidecarSourceData struct {
	Scope       string
	SourceDB    string
	TagNames    []string
	ParentByTag map[string]string
	Bindings    []sidecarBinding
	RenamedTags int
}

type sidecarScopePlan struct {
	Summary       SidecarScopeSummary
	NewTagNames   []string
	ExistingByTag map[string]db.Tag
	ParentUpdates []sidecarEdge
	Bindings      []sidecarBinding
	AffectedIDs   []string
}

// ImportTagSidecars 从只读图集/视频 sidecar SQLite 规划并按需单事务植入层级标签与资产关联。
func ImportTagSidecars(ctx context.Context, mainConn *sql.DB, opts SidecarImportOptions) (SidecarImportSummary, error) {
	if mainConn == nil {
		return SidecarImportSummary{}, errors.New("sidecar-import: 主库连接不能为空")
	}
	imgPath := strings.TrimSpace(opts.ImageDBPath)
	vidPath := strings.TrimSpace(opts.VideoDBPath)
	if imgPath == "" && vidPath == "" {
		return SidecarImportSummary{}, errors.New("sidecar-import: 至少需要指定 --image-db 或 --video-db 之一")
	}
	if err := ensureMainDBHasScopedTags(ctx, mainConn); err != nil {
		return SidecarImportSummary{}, err
	}

	var sources []sidecarSourceData
	for _, spec := range []struct{ scope, path string }{
		{TagScopeImage, imgPath},
		{TagScopeVideo, vidPath},
	} {
		if spec.path == "" {
			continue
		}
		src, err := loadSidecarSource(ctx, spec.scope, spec.path)
		if err != nil {
			return SidecarImportSummary{}, err
		}
		sources = append(sources, src)
	}

	assetMediaTypes, existingTags, existingBindings, err := loadMainDBTagSnapshot(ctx, mainConn)
	if err != nil {
		return SidecarImportSummary{}, err
	}

	plans := make([]sidecarScopePlan, 0, len(sources))
	summary := SidecarImportSummary{
		DryRun: !opts.Apply,
		Scopes: make([]SidecarScopeSummary, 0, len(sources)),
	}
	for _, src := range sources {
		plan, err := buildSidecarScopePlan(src, assetMediaTypes, existingTags, existingBindings)
		if err != nil {
			return SidecarImportSummary{}, err
		}
		plans = append(plans, plan)
		summary.Scopes = append(summary.Scopes, plan.Summary)
	}

	if !opts.Apply {
		return summary, nil
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	if err := applySidecarPlans(ctx, mainConn, plans, store.FormatTimestamp(nowFn())); err != nil {
		return SidecarImportSummary{}, err
	}
	return summary, nil
}

func ensureMainDBHasScopedTags(ctx context.Context, conn *sql.DB) error {
	rows, err := conn.QueryContext(ctx, `PRAGMA table_info(tags)`)
	if err != nil {
		return fmt.Errorf("sidecar-import: 检查主库 tags 表结构失败: %w", err)
	}
	defer func() { _ = rows.Close() }()
	cols := make(map[string]bool)
	for rows.Next() {
		var cid, notNull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			return fmt.Errorf("sidecar-import: 读取 tags 表结构失败: %w", err)
		}
		cols[name] = true
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sidecar-import: 遍历 tags 表结构失败: %w", err)
	}
	for _, req := range []string{"scope", "parent_id", "hidden"} {
		if !cols[req] {
			return fmt.Errorf("sidecar-import: 主库尚未升级到 0031（缺少 tags.%s 列）", req)
		}
	}
	return nil
}

func openSidecarReadOnly(ctx context.Context, path string) (*sql.DB, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("sidecar-import: 解析路径失败 %s: %w", path, err)
	}
	st, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("sidecar-import: sidecar 文件不可访问 %s: %w", absPath, err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("sidecar-import: sidecar 路径不是普通文件: %s", absPath)
	}
	escaped := filepath.ToSlash(absPath)
	escaped = strings.ReplaceAll(escaped, "%", "%25")
	escaped = strings.ReplaceAll(escaped, "?", "%3F")
	escaped = strings.ReplaceAll(escaped, "#", "%23")
	uri := fmt.Sprintf("file:%s?mode=ro&_query_only=1", escaped)
	conn, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, fmt.Errorf("sidecar-import: 打开只读 sidecar 失败 %s: %w", absPath, err)
	}
	if err := conn.PingContext(ctx); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("sidecar-import: 连接只读 sidecar 失败 %s: %w", absPath, err)
	}
	return conn, nil
}

func normalizeSidecarTagName(scope, raw string, renamed map[string]struct{}) (string, error) {
	name, err := ValidateTagName(raw)
	if err != nil {
		return "", err
	}
	if scope == TagScopeImage {
		if mapped, ok := imageSidecarNameRenames[name]; ok {
			renamed[name] = struct{}{}
			return mapped, nil
		}
	}
	return name, nil
}

func loadSidecarSource(ctx context.Context, scope, path string) (sidecarSourceData, error) {
	conn, err := openSidecarReadOnly(ctx, path)
	if err != nil {
		return sidecarSourceData{}, err
	}
	defer func() { _ = conn.Close() }()

	tagSet := make(map[string]struct{})
	renamed := make(map[string]struct{})
	parentByTag, err := loadSidecarHierarchy(ctx, conn, scope, tagSet, renamed)
	if err != nil {
		return sidecarSourceData{}, err
	}
	bindings, err := loadSidecarBindings(ctx, conn, scope, tagSet, renamed)
	if err != nil {
		return sidecarSourceData{}, err
	}

	tagNames := make([]string, 0, len(tagSet))
	for name := range tagSet {
		tagNames = append(tagNames, name)
	}
	sort.Strings(tagNames)
	return sidecarSourceData{
		Scope:       scope,
		SourceDB:    path,
		TagNames:    tagNames,
		ParentByTag: parentByTag,
		Bindings:    bindings,
		RenamedTags: len(renamed),
	}, nil
}

func loadSidecarHierarchy(
	ctx context.Context,
	conn *sql.DB,
	scope string,
	tagSet map[string]struct{},
	renamed map[string]struct{},
) (map[string]string, error) {
	rows, err := conn.QueryContext(ctx, querySidecarHierarchy)
	if err != nil {
		return nil, fmt.Errorf("sidecar-import: 读取 %s tag_hierarchy 失败: %w", scope, err)
	}
	defer func() { _ = rows.Close() }()

	parentByTag := make(map[string]string)
	for rows.Next() {
		var rawParent, rawChild string
		if err := rows.Scan(&rawParent, &rawChild); err != nil {
			return nil, fmt.Errorf("sidecar-import: 扫描 %s tag_hierarchy 失败: %w", scope, err)
		}
		parent, err := normalizeSidecarTagName(scope, rawParent, renamed)
		if err != nil {
			return nil, fmt.Errorf("sidecar-import: %s 层级父标签名非法(%q): %w", scope, rawParent, err)
		}
		child, err := normalizeSidecarTagName(scope, rawChild, renamed)
		if err != nil {
			return nil, fmt.Errorf("sidecar-import: %s 层级子标签名非法(%q): %w", scope, rawChild, err)
		}
		if parent == child {
			return nil, fmt.Errorf("sidecar-import: %s 层级存在自引用 %q", scope, child)
		}
		if prev, exists := parentByTag[child]; exists && prev != parent {
			return nil, fmt.Errorf("sidecar-import: %s 子标签 %q 存在冲突父标签 (%q vs %q)", scope, child, prev, parent)
		}
		parentByTag[child] = parent
		tagSet[parent] = struct{}{}
		tagSet[child] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return parentByTag, nil
}

func loadSidecarBindings(
	ctx context.Context,
	conn *sql.DB,
	scope string,
	tagSet map[string]struct{},
	renamed map[string]struct{},
) ([]sidecarBinding, error) {
	query := queryImageSidecarBindings
	if scope == TagScopeVideo {
		query = queryVideoSidecarBindings
	}
	rows, err := conn.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("sidecar-import: 读取 %s 绑定表失败: %w", scope, err)
	}
	defer func() { _ = rows.Close() }()

	seen := make(map[sidecarBinding]struct{})
	var bindings []sidecarBinding
	for rows.Next() {
		var assetID, rawTag string
		if err := rows.Scan(&assetID, &rawTag); err != nil {
			return nil, fmt.Errorf("sidecar-import: 扫描 %s 绑定表失败: %w", scope, err)
		}
		assetID = strings.TrimSpace(assetID)
		if assetID == "" {
			continue
		}
		tagName, err := normalizeSidecarTagName(scope, rawTag, renamed)
		if err != nil {
			return nil, fmt.Errorf("sidecar-import: %s 绑定标签名非法(%q): %w", scope, rawTag, err)
		}
		tagSet[tagName] = struct{}{}
		b := sidecarBinding{AssetID: assetID, TagName: tagName}
		if _, dup := seen[b]; !dup {
			seen[b] = struct{}{}
			bindings = append(bindings, b)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(bindings, func(i, j int) bool {
		if bindings[i].AssetID != bindings[j].AssetID {
			return bindings[i].AssetID < bindings[j].AssetID
		}
		return bindings[i].TagName < bindings[j].TagName
	})
	return bindings, nil
}

func loadMainDBTagSnapshot(ctx context.Context, conn *sql.DB) (map[string]string, []db.Tag, map[sidecarBinding]struct{}, error) {
	assets := make(map[string]string)
	aRows, err := conn.QueryContext(ctx, `SELECT asset_id, media_type FROM assets`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("sidecar-import: 读取主库资产列表失败: %w", err)
	}
	defer func() { _ = aRows.Close() }()
	for aRows.Next() {
		var id, mt string
		if err := aRows.Scan(&id, &mt); err != nil {
			return nil, nil, nil, err
		}
		assets[id] = mt
	}
	if err := aRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	allTags, err := db.New(conn).ListAllTags(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("sidecar-import: 读取主库标签表失败: %w", err)
	}

	existingBindings := make(map[sidecarBinding]struct{})
	bRows, err := conn.QueryContext(ctx, `SELECT at.asset_id, t.scope, t.name FROM asset_tags at JOIN tags t ON t.id = at.tag_id`)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("sidecar-import: 读取主库现有关联失败: %w", err)
	}
	defer func() { _ = bRows.Close() }()
	for bRows.Next() {
		var assetID, scope, name string
		if err := bRows.Scan(&assetID, &scope, &name); err != nil {
			return nil, nil, nil, err
		}
		existingBindings[sidecarBinding{AssetID: assetID, TagName: scope + "\x00" + name}] = struct{}{}
	}
	if err := bRows.Err(); err != nil {
		return nil, nil, nil, err
	}
	return assets, allTags, existingBindings, nil
}
