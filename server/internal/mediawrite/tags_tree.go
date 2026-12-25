// tags_tree.go：双域内置层级标签体系纯树运算与标签池/单解绑事务（ADR-0060 / T-01）。
//
// 不变量：
//   - 作用域映射单一纯函数 TagScopeForMediaType：video → "video"；image / animated_image → "image"；
//   - 树深度硬上限 MaxTagTreeDepth = 3（根=1、子=2、孙=3），禁止自引用、禁止成环、禁止跨 scope 设父；
//   - 写时补祖先 / 删父联删子孙 / 删除父标签 3 策略（409 TAG_HAS_CHILDREN 预览 / promote / cascade）。
package mediawrite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

const (
	// TagScopeVideo 视频标签池（仅 video 资产）。
	TagScopeVideo = "video"
	// TagScopeImage 图集标签池（image 与 animated_image 资产）。
	TagScopeImage = "image"
	// MaxTagTreeDepth 层级标签最大深度（根=1、子=2、孙=3）。
	MaxTagTreeDepth = 3
	// TagDeletePolicyPromote 删除父标签时将直接子标签升级至原父级（或顶级）。
	TagDeletePolicyPromote = "promote"
	// TagDeletePolicyCascade 删除父标签时连同全部子孙标签一并删除。
	TagDeletePolicyCascade = "cascade"

	maxTagNameRunes = 100
)

var (
	// ErrTagNotFound 目标标签不存在（供接口层映射为 404 NOT_FOUND）。
	ErrTagNotFound = errors.New("mediawrite: 标签不存在")
	// ErrTagExists 同作用域下同名标签已存在（供接口层映射为 409 TAG_EXISTS）。
	ErrTagExists = errors.New("mediawrite: 同作用域下同名标签已存在")
)

// TagValidationError 标识标签业务校验失败（跨池/深度超限/成环/非法参数等），
// 供接口层映射为 400 INVALID_PARAM。
type TagValidationError struct {
	Message string
}

func (e *TagValidationError) Error() string { return e.Message }

// TagHasChildrenError 标识待删除标签包含子标签且未指定 childPolicy，
// 供接口层映射为 409 TAG_HAS_CHILDREN 并透传受影响子孙与资产计数。
type TagHasChildrenError struct {
	TagID              string
	ChildCount         int
	DirectChildCount   int
	AffectedAssetCount int
}

func (e *TagHasChildrenError) Error() string {
	return fmt.Sprintf("mediawrite: 标签 %s 包含 %d 个子孙标签", e.TagID, e.ChildCount)
}

// CreateTagInput 新建层级标签请求。
type CreateTagInput struct {
	Name     string
	Scope    string
	ParentID *string
	Hidden   bool
}

// UpdateTagInput 更新标签请求（HasParentChange 区分省略 parentId 与显式置空升级顶级）。
type UpdateTagInput struct {
	TagID           string
	Name            *string
	HasParentChange bool
	NewParentID     *string
	Hidden          *bool
}

// UpdateTagResult 返回更新后的标签记录与关联资产数。
type UpdateTagResult struct {
	Tag       db.Tag
	FileCount int
}

// IsValidTagScope 判断作用域取值是否合法（video / image）。
func IsValidTagScope(scope string) bool {
	return scope == TagScopeVideo || scope == TagScopeImage
}

// TagScopeForMediaType 将资产 media_type 映射为唯一允许的标签作用域：
// video → "video"；image / animated_image → "image"；未知类型返回空串。
func TagScopeForMediaType(mediaType string) string {
	switch mediaType {
	case scanner.MediaTypeVideo:
		return TagScopeVideo
	case scanner.MediaTypeImage, scanner.MediaTypeAnimatedImage:
		return TagScopeImage
	default:
		return ""
	}
}

// ValidateTagName 校验并规范化标签名（去除首尾空白、拒绝空串/非 UTF-8/超长/控制字符）。
func ValidateTagName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", &TagValidationError{Message: "标签名不能为空"}
	}
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxTagNameRunes {
		return "", &TagValidationError{Message: "标签名不能为空或超过 100 字符"}
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", &TagValidationError{Message: "标签名不能包含控制字符"}
		}
	}
	return name, nil
}

// TagTree 是全量标签表的轻量内存树索引，提供带环防护的深度、祖先与子孙计算。
type TagTree struct {
	byID     map[string]db.Tag
	children map[string][]string
}

// NewTagTree 从扁平标签列表构建内存树索引。
func NewTagTree(tags []db.Tag) *TagTree {
	byID := make(map[string]db.Tag, len(tags))
	children := make(map[string][]string)
	for _, t := range tags {
		byID[t.ID] = t
		if t.ParentID.Valid && t.ParentID.String != "" {
			children[t.ParentID.String] = append(children[t.ParentID.String], t.ID)
		}
	}
	for pid := range children {
		sort.Strings(children[pid])
	}
	return &TagTree{byID: byID, children: children}
}

// Depth 返回节点在树中的深度（根=1、子=2、孙=3；不在树中返回 0）。内置防环守卫。
func (t *TagTree) Depth(tagID string) int {
	depth := 0
	seen := make(map[string]struct{}, MaxTagTreeDepth+1)
	cur := tagID
	for cur != "" {
		if _, dup := seen[cur]; dup {
			break
		}
		tag, ok := t.byID[cur]
		if !ok {
			break
		}
		seen[cur] = struct{}{}
		depth++
		if !tag.ParentID.Valid {
			break
		}
		cur = tag.ParentID.String
	}
	return depth
}

// SubtreeHeight 返回节点向下到最深叶子的边数（叶节点=0、仅直接子节点=1）。内置防环守卫。
func (t *TagTree) SubtreeHeight(tagID string) int {
	return t.subtreeHeight(tagID, make(map[string]struct{}))
}

func (t *TagTree) subtreeHeight(tagID string, seen map[string]struct{}) int {
	if _, dup := seen[tagID]; dup {
		return 0
	}
	seen[tagID] = struct{}{}
	maxChild := 0
	for _, cid := range t.children[tagID] {
		h := 1 + t.subtreeHeight(cid, seen)
		if h > maxChild {
			maxChild = h
		}
	}
	return maxChild
}

// AncestorsAndSelf 返回节点自身及其全部祖先 ID（由近及远，带防环守卫）。
func (t *TagTree) AncestorsAndSelf(tagID string) []string {
	var out []string
	seen := make(map[string]struct{}, MaxTagTreeDepth+1)
	cur := tagID
	for cur != "" {
		if _, dup := seen[cur]; dup {
			break
		}
		tag, ok := t.byID[cur]
		if !ok {
			break
		}
		seen[cur] = struct{}{}
		out = append(out, tag.ID)
		if !tag.ParentID.Valid {
			break
		}
		cur = tag.ParentID.String
	}
	return out
}

// Descendants 返回节点全部子孙 ID（不含自身，确定性排序，带防环守卫）。
func (t *TagTree) Descendants(tagID string) []string {
	seen := map[string]struct{}{tagID: {}}
	queue := append([]string(nil), t.children[tagID]...)
	var out []string
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if _, dup := seen[cur]; dup {
			continue
		}
		seen[cur] = struct{}{}
		out = append(out, cur)
		queue = append(queue, t.children[cur]...)
	}
	sort.Strings(out)
	return out
}

// DescendantsAndSelf 返回 [tagID, descendant1, ...]。
func (t *TagTree) DescendantsAndSelf(tagID string) []string {
	desc := t.Descendants(tagID)
	out := make([]string, 0, 1+len(desc))
	out = append(out, tagID)
	return append(out, desc...)
}

// IsDescendant 判断 candidateID 是否为 ancestorID 的子孙节点。
func (t *TagTree) IsDescendant(ancestorID, candidateID string) bool {
	for _, id := range t.Descendants(ancestorID) {
		if id == candidateID {
			return true
		}
	}
	return false
}

// ExpandTagFilterGroups 将列表筛选请求的 tagIds 逐个展开为 [tagId, 子孙...] 二维分组，
// 供 browse.sql 的嵌套 json_each(grp.value) 筛选消费（ADR-0060）。
func ExpandTagFilterGroups(allTags []db.Tag, requestedIDs []string) [][]string {
	ids := dedupeNonEmptyTagIDs(requestedIDs)
	if len(ids) == 0 {
		return nil
	}
	tree := NewTagTree(allTags)
	groups := make([][]string, 0, len(ids))
	for _, id := range ids {
		groups = append(groups, tree.DescendantsAndSelf(id))
	}
	return groups
}

// CreateTag 在单事务内校验作用域、重名、父标签归属与 3 级深度上限并创建标签。
func (s *Service) CreateTag(ctx context.Context, in CreateTagInput) (db.Tag, error) {
	name, err := ValidateTagName(in.Name)
	if err != nil {
		return db.Tag{}, err
	}
	scope := strings.TrimSpace(in.Scope)
	if scope == "" {
		scope = TagScopeVideo
	}
	if !IsValidTagScope(scope) {
		return db.Tag{}, &TagValidationError{Message: "scope 只允许 video 或 image"}
	}

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return db.Tag{}, fmt.Errorf("开启创建标签事务: %w", err)
	}
	defer s.rollback(tx, "创建标签")
	qtx := s.q.WithTx(tx)

	if _, err := qtx.GetTagByScopeAndName(ctx, db.GetTagByScopeAndNameParams{Scope: scope, Name: name}); err == nil {
		return db.Tag{}, ErrTagExists
	} else if !errors.Is(err, sql.ErrNoRows) {
		return db.Tag{}, fmt.Errorf("检查同名标签: %w", err)
	}

	var parentID sql.NullString
	if in.ParentID != nil && strings.TrimSpace(*in.ParentID) != "" {
		pid := strings.TrimSpace(*in.ParentID)
		allTags, err := qtx.ListAllTags(ctx)
		if err != nil {
			return db.Tag{}, fmt.Errorf("读取标签树: %w", err)
		}
		tree := NewTagTree(allTags)
		parent, ok := tree.byID[pid]
		if !ok {
			return db.Tag{}, &TagValidationError{Message: "父标签不存在"}
		}
		if parent.Scope != scope {
			return db.Tag{}, &TagValidationError{Message: "父标签与当前标签作用域不一致"}
		}
		if tree.Depth(pid)+1 > MaxTagTreeDepth {
			return db.Tag{}, &TagValidationError{Message: "标签层级最多支持 3 级"}
		}
		parentID = sql.NullString{String: pid, Valid: true}
	}

	var hiddenInt int64
	if in.Hidden {
		hiddenInt = 1
	}
	created, err := qtx.CreateScopedTag(ctx, db.CreateScopedTagParams{
		ID:        uuid.NewString(),
		Scope:     scope,
		Name:      name,
		ParentID:  parentID,
		Hidden:    hiddenInt,
		CreatedAt: store.FormatTimestamp(s.now()),
	})
	if err != nil {
		if isSQLiteUniqueConstraint(err) {
			return db.Tag{}, ErrTagExists
		}
		return db.Tag{}, fmt.Errorf("创建标签: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return db.Tag{}, fmt.Errorf("提交创建标签: %w", err)
	}
	return created, nil
}

// UpdateTag 在单事务内修改标签名、父级（含升级顶级）与隐标签状态，并校验防环与最大 3 级深度。
func (s *Service) UpdateTag(ctx context.Context, in UpdateTagInput) (UpdateTagResult, error) {
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return UpdateTagResult{}, fmt.Errorf("开启更新标签事务: %w", err)
	}
	defer s.rollback(tx, "更新标签")
	qtx := s.q.WithTx(tx)

	cur, err := qtx.GetTag(ctx, in.TagID)
	if errors.Is(err, sql.ErrNoRows) {
		return UpdateTagResult{}, ErrTagNotFound
	}
	if err != nil {
		return UpdateTagResult{}, fmt.Errorf("查询待更新标签: %w", err)
	}

	nextName := cur.Name
	if in.Name != nil {
		validated, verr := ValidateTagName(*in.Name)
		if verr != nil {
			return UpdateTagResult{}, verr
		}
		if validated != cur.Name {
			if existing, gerr := qtx.GetTagByScopeAndName(ctx, db.GetTagByScopeAndNameParams{Scope: cur.Scope, Name: validated}); gerr == nil && existing.ID != cur.ID {
				return UpdateTagResult{}, ErrTagExists
			} else if gerr != nil && !errors.Is(gerr, sql.ErrNoRows) {
				return UpdateTagResult{}, fmt.Errorf("检查改名冲突: %w", gerr)
			}
		}
		nextName = validated
	}

	nextParent, err := resolveUpdatedParent(ctx, qtx, cur, in)
	if err != nil {
		return UpdateTagResult{}, err
	}

	nextHidden := cur.Hidden
	if in.Hidden != nil {
		if *in.Hidden {
			nextHidden = 1
		} else {
			nextHidden = 0
		}
	}

	updated, err := qtx.UpdateTag(ctx, db.UpdateTagParams{
		Name:     nextName,
		ParentID: nextParent,
		Hidden:   nextHidden,
		ID:       cur.ID,
	})
	if err != nil {
		if isSQLiteUniqueConstraint(err) {
			return UpdateTagResult{}, ErrTagExists
		}
		return UpdateTagResult{}, fmt.Errorf("更新标签: %w", err)
	}
	assetIDs, err := qtx.ListAssetIDsByTag(ctx, cur.ID)
	if err != nil {
		return UpdateTagResult{}, fmt.Errorf("统计标签关联资产数: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return UpdateTagResult{}, fmt.Errorf("提交更新标签: %w", err)
	}
	return UpdateTagResult{Tag: updated, FileCount: len(assetIDs)}, nil
}

func resolveUpdatedParent(ctx context.Context, qtx *db.Queries, cur db.Tag, in UpdateTagInput) (sql.NullString, error) {
	if !in.HasParentChange {
		return cur.ParentID, nil
	}
	if in.NewParentID == nil || strings.TrimSpace(*in.NewParentID) == "" {
		return sql.NullString{}, nil
	}
	pid := strings.TrimSpace(*in.NewParentID)
	if pid == cur.ID {
		return sql.NullString{}, &TagValidationError{Message: "父标签不能是自身"}
	}
	allTags, err := qtx.ListAllTags(ctx)
	if err != nil {
		return sql.NullString{}, fmt.Errorf("读取标签树: %w", err)
	}
	tree := NewTagTree(allTags)
	parent, ok := tree.byID[pid]
	if !ok {
		return sql.NullString{}, &TagValidationError{Message: "父标签不存在"}
	}
	if parent.Scope != cur.Scope {
		return sql.NullString{}, &TagValidationError{Message: "不能跨作用域设置父标签"}
	}
	if tree.IsDescendant(cur.ID, pid) {
		return sql.NullString{}, &TagValidationError{Message: "不能将标签挂到自身子孙下（禁止成环）"}
	}
	if tree.Depth(pid)+1+tree.SubtreeHeight(cur.ID) > MaxTagTreeDepth {
		return sql.NullString{}, &TagValidationError{Message: "调整后标签树深度超过 3 级上限"}
	}
	return sql.NullString{String: pid, Valid: true}, nil
}

// DeleteTag 在单事务内按 childPolicy 删除标签并刷新受影响资产 tag_set_updated_at：
//   - 存在子标签且 childPolicy 为空 → 返回 *TagHasChildrenError（映射 409 TAG_HAS_CHILDREN）；
//   - promote（或无子标签）→ 直接子标签改挂原父级，仅删目标标签；
//   - cascade → 级联删除自身及全部子孙标签。
func (s *Service) DeleteTag(ctx context.Context, tagID, childPolicy string) error {
	if childPolicy != "" && childPolicy != TagDeletePolicyPromote && childPolicy != TagDeletePolicyCascade {
		return &TagValidationError{Message: "childPolicy 只允许 promote 或 cascade"}
	}
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开启删除标签事务: %w", err)
	}
	defer s.rollback(tx, "删除标签")
	qtx := s.q.WithTx(tx)

	target, err := qtx.GetTag(ctx, tagID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrTagNotFound
	}
	if err != nil {
		return fmt.Errorf("查询待删除标签: %w", err)
	}

	allTags, err := qtx.ListAllTags(ctx)
	if err != nil {
		return fmt.Errorf("读取标签树: %w", err)
	}
	tree := NewTagTree(allTags)
	directChildren := tree.children[tagID]
	descendants := tree.Descendants(tagID)
	if len(descendants) > 0 && childPolicy == "" {
		allIDs := tree.DescendantsAndSelf(tagID)
		affected, err := qtx.ListAssetIDsByTags(ctx, mustJSONStrings(allIDs))
		if err != nil {
			return fmt.Errorf("统计子孙标签受影响资产: %w", err)
		}
		return &TagHasChildrenError{
			TagID:              tagID,
			ChildCount:         len(descendants),
			DirectChildCount:   len(directChildren),
			AffectedAssetCount: len(affected),
		}
	}

	nowStr := store.FormatTimestamp(s.now())
	var affectedAssetIDs []string
	if childPolicy == TagDeletePolicyCascade && len(descendants) > 0 {
		idsJSON := mustJSONStrings(tree.DescendantsAndSelf(tagID))
		affectedAssetIDs, err = qtx.ListAssetIDsByTags(ctx, idsJSON)
		if err != nil {
			return fmt.Errorf("查询级联删除关联资产: %w", err)
		}
		if err := qtx.DeleteTagsByIDs(ctx, idsJSON); err != nil {
			return fmt.Errorf("级联删除标签: %w", err)
		}
	} else {
		if len(directChildren) > 0 {
			if err := qtx.ReparentChildTags(ctx, db.ReparentChildTagsParams{
				NewParentID: target.ParentID,
				OldParentID: sql.NullString{String: tagID, Valid: true},
			}); err != nil {
				return fmt.Errorf("升级子标签父级: %w", err)
			}
		}
		affectedAssetIDs, err = qtx.ListAssetIDsByTag(ctx, tagID)
		if err != nil {
			return fmt.Errorf("查询标签关联资产: %w", err)
		}
		if err := qtx.DeleteTag(ctx, tagID); err != nil {
			return fmt.Errorf("删除标签: %w", err)
		}
	}

	for _, assetID := range affectedAssetIDs {
		if err := qtx.TouchAssetTagSet(ctx, db.TouchAssetTagSetParams{
			AssetID:         assetID,
			TagSetUpdatedAt: nowStr,
		}); err != nil {
			return fmt.Errorf("更新标签组改动时间: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交删除标签: %w", err)
	}
	return nil
}

// UnbindAssetTag 在单事务内按资产所属作用域解绑指定标签名，并联动解除该标签在
// 该资产上的全部子孙标签绑定（删父联删子孙，ADR-0060）；返回是否实际删除了关联行。
func (s *Service) UnbindAssetTag(ctx context.Context, assetID, tagName string) (bool, error) {
	asset, err := s.q.GetAsset(ctx, assetID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrAssetNotFound
	}
	if err != nil {
		return false, fmt.Errorf("查询资产: %w", err)
	}
	assetScope := TagScopeForMediaType(asset.MediaType)

	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("开启解绑标签事务: %w", err)
	}
	defer s.rollback(tx, "解绑资产标签")
	qtx := s.q.WithTx(tx)

	target, err := qtx.GetTagByScopeAndName(ctx, db.GetTagByScopeAndNameParams{
		Scope: assetScope,
		Name:  tagName,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrTagNotFound
	}
	if err != nil {
		return false, fmt.Errorf("查询作用域标签: %w", err)
	}

	allTags, err := qtx.ListAllTags(ctx)
	if err != nil {
		return false, fmt.Errorf("读取标签树: %w", err)
	}
	tree := NewTagTree(allTags)
	toRemove := tree.DescendantsAndSelf(target.ID)
	removedCount, err := qtx.RemoveAssetTagsByIDs(ctx, db.RemoveAssetTagsByIDsParams{
		AssetID:    assetID,
		TagIdsJson: mustJSONStrings(toRemove),
	})
	if err != nil {
		return false, fmt.Errorf("解绑标签及子孙关联: %w", err)
	}
	if removedCount > 0 {
		if err := qtx.TouchAssetTagSet(ctx, db.TouchAssetTagSetParams{
			AssetID:         assetID,
			TagSetUpdatedAt: store.FormatTimestamp(s.now()),
		}); err != nil {
			return false, fmt.Errorf("更新标签组改动时间: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("提交解绑标签: %w", err)
	}
	return removedCount > 0, nil
}

func isSQLiteUniqueConstraint(err error) bool {
	var serr *sqlite.Error
	return errors.As(err, &serr) && serr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}

func mustJSONStrings(items []string) string {
	b, _ := json.Marshal(items)
	return string(b)
}
