// sidecar_import_plan.go：受控 sidecar 标签导入的纯规划、深度/环校验与单事务落库执行（ADR-0060 / T-02）。
package mediawrite

import (
	"context"
	"database/sql"
	"fmt"
	"sort"

	"github.com/google/uuid"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

func buildSidecarScopePlan(
	src sidecarSourceData,
	assetMediaTypes map[string]string,
	allTags []db.Tag,
	existingBindings map[sidecarBinding]struct{},
) (sidecarScopePlan, error) {
	existingByName, newTagNames, parentUpdates, mergedParent, err := planScopeTagTree(src, allTags)
	if err != nil {
		return sidecarScopePlan{}, err
	}
	return planScopeBindings(src, assetMediaTypes, existingByName, newTagNames, parentUpdates, mergedParent, existingBindings)
}

func planScopeTagTree(
	src sidecarSourceData,
	allTags []db.Tag,
) (map[string]db.Tag, []string, []sidecarEdge, map[string]string, error) {
	existingByName := make(map[string]db.Tag)
	existingNameByID := make(map[string]string)
	mergedParent := make(map[string]string)
	for _, t := range allTags {
		if t.Scope != src.Scope {
			continue
		}
		existingByName[t.Name] = t
		existingNameByID[t.ID] = t.Name
	}
	for _, t := range allTags {
		if t.Scope == src.Scope && t.ParentID.Valid {
			if pName, ok := existingNameByID[t.ParentID.String]; ok {
				mergedParent[t.Name] = pName
			}
		}
	}

	var newTagNames []string
	for _, name := range src.TagNames {
		if _, ok := existingByName[name]; !ok {
			newTagNames = append(newTagNames, name)
		}
	}

	children := make([]string, 0, len(src.ParentByTag))
	for child := range src.ParentByTag {
		children = append(children, child)
	}
	sort.Strings(children)
	var parentUpdates []sidecarEdge
	for _, child := range children {
		parent := src.ParentByTag[child]
		curParent := mergedParent[child]
		mergedParent[child] = parent
		if curParent != parent {
			parentUpdates = append(parentUpdates, sidecarEdge{Parent: parent, Child: child})
		}
	}

	allNodes := make(map[string]struct{}, len(existingByName)+len(src.TagNames))
	for name := range existingByName {
		allNodes[name] = struct{}{}
	}
	for _, name := range src.TagNames {
		allNodes[name] = struct{}{}
	}
	for node := range allNodes {
		if _, err := resolveMergedAncestors(node, mergedParent); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("sidecar-import: %s 标签树校验失败: %w", src.Scope, err)
		}
	}
	return existingByName, newTagNames, parentUpdates, mergedParent, nil
}

func planScopeBindings(
	src sidecarSourceData,
	assetMediaTypes map[string]string,
	existingByName map[string]db.Tag,
	newTagNames []string,
	parentUpdates []sidecarEdge,
	mergedParent map[string]string,
	existingBindings map[sidecarBinding]struct{},
) (sidecarScopePlan, error) {
	directAdded, ancestorAdded := 0, 0
	skippedMissing, skippedWrongScope := 0, 0
	plannedSet := make(map[sidecarBinding]struct{})
	var plannedBindings []sidecarBinding
	affectedAssets := make(map[string]struct{})

	for _, b := range src.Bindings {
		mt, exists := assetMediaTypes[b.AssetID]
		if !exists {
			skippedMissing++
			continue
		}
		if TagScopeForMediaType(mt) != src.Scope {
			skippedWrongScope++
			continue
		}
		chain, err := resolveMergedAncestors(b.TagName, mergedParent)
		if err != nil {
			return sidecarScopePlan{}, err
		}
		for idx, tagName := range chain {
			pair := sidecarBinding{AssetID: b.AssetID, TagName: tagName}
			if _, dup := plannedSet[pair]; dup {
				continue
			}
			plannedSet[pair] = struct{}{}
			if _, already := existingBindings[sidecarBinding{AssetID: b.AssetID, TagName: src.Scope + "\x00" + tagName}]; already {
				continue
			}
			plannedBindings = append(plannedBindings, pair)
			affectedAssets[b.AssetID] = struct{}{}
			if idx == 0 {
				directAdded++
			} else {
				ancestorAdded++
			}
		}
	}

	affectedIDs := make([]string, 0, len(affectedAssets))
	for aid := range affectedAssets {
		affectedIDs = append(affectedIDs, aid)
	}
	sort.Strings(affectedIDs)

	return sidecarScopePlan{
		Summary: SidecarScopeSummary{
			Scope:                 src.Scope,
			SourceDB:              src.SourceDB,
			TagsCreated:           len(newTagNames),
			TagsExisting:          len(src.TagNames) - len(newTagNames),
			HierarchyEdgesSet:     len(parentUpdates),
			BindingsAdded:         directAdded,
			AncestorBindingsAdded: ancestorAdded,
			SkippedMissingAsset:   skippedMissing,
			SkippedWrongScope:     skippedWrongScope,
			AffectedAssets:        len(affectedIDs),
			RenamedTags:           src.RenamedTags,
		},
		NewTagNames:   newTagNames,
		ExistingByTag: existingByName,
		ParentUpdates: parentUpdates,
		Bindings:      plannedBindings,
		AffectedIDs:   affectedIDs,
	}, nil
}

func resolveMergedAncestors(start string, parentByTag map[string]string) ([]string, error) {
	seen := make(map[string]struct{}, MaxTagTreeDepth+1)
	chain := make([]string, 0, MaxTagTreeDepth)
	cur := start
	for cur != "" {
		if _, dup := seen[cur]; dup {
			return nil, fmt.Errorf("检测到循环依赖（节点 %q）", cur)
		}
		seen[cur] = struct{}{}
		chain = append(chain, cur)
		if len(chain) > MaxTagTreeDepth {
			return nil, fmt.Errorf("标签 %q 所在层级深度超过 %d 级上限", start, MaxTagTreeDepth)
		}
		cur = parentByTag[cur]
	}
	return chain, nil
}

func applySidecarPlans(ctx context.Context, conn *sql.DB, plans []sidecarScopePlan, nowStr string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sidecar-import: 开启导入事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	qtx := db.New(conn).WithTx(tx)

	touchedAssets := make(map[string]struct{})
	for _, plan := range plans {
		if err := applySingleScopePlan(ctx, qtx, plan, nowStr, touchedAssets); err != nil {
			return err
		}
	}

	sortedAssets := make([]string, 0, len(touchedAssets))
	for aid := range touchedAssets {
		sortedAssets = append(sortedAssets, aid)
	}
	sort.Strings(sortedAssets)
	for _, aid := range sortedAssets {
		if err := qtx.TouchAssetTagSet(ctx, db.TouchAssetTagSetParams{
			AssetID:         aid,
			TagSetUpdatedAt: nowStr,
		}); err != nil {
			return fmt.Errorf("sidecar-import: 更新资产 %s tag_set_updated_at 失败: %w", aid, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sidecar-import: 提交导入事务失败: %w", err)
	}
	return nil
}

func applySingleScopePlan(
	ctx context.Context,
	qtx *db.Queries,
	plan sidecarScopePlan,
	nowStr string,
	touchedAssets map[string]struct{},
) error {
	tagByName := make(map[string]db.Tag, len(plan.ExistingByTag)+len(plan.NewTagNames))
	for k, v := range plan.ExistingByTag {
		tagByName[k] = v
	}
	for _, name := range plan.NewTagNames {
		created, err := qtx.CreateScopedTag(ctx, db.CreateScopedTagParams{
			ID:        uuid.NewString(),
			Scope:     plan.Summary.Scope,
			Name:      name,
			CreatedAt: nowStr,
		})
		if err != nil {
			return fmt.Errorf("sidecar-import: 创建标签 %s/%s 失败: %w", plan.Summary.Scope, name, err)
		}
		tagByName[name] = created
	}
	for _, edge := range plan.ParentUpdates {
		parentTag, okP := tagByName[edge.Parent]
		childTag, okC := tagByName[edge.Child]
		if !okP || !okC {
			return fmt.Errorf("sidecar-import: 层级边 %s->%s 缺少对应标签", edge.Parent, edge.Child)
		}
		updated, err := qtx.UpdateTag(ctx, db.UpdateTagParams{
			Name:     childTag.Name,
			ParentID: sql.NullString{String: parentTag.ID, Valid: true},
			Hidden:   childTag.Hidden,
			ID:       childTag.ID,
		})
		if err != nil {
			return fmt.Errorf("sidecar-import: 更新层级边 %s->%s 失败: %w", edge.Parent, edge.Child, err)
		}
		tagByName[edge.Child] = updated
	}
	for _, b := range plan.Bindings {
		tag, ok := tagByName[b.TagName]
		if !ok {
			return fmt.Errorf("sidecar-import: 绑定缺少标签 %s/%s", plan.Summary.Scope, b.TagName)
		}
		if err := qtx.AddAssetTagIgnore(ctx, db.AddAssetTagIgnoreParams{
			AssetID:   b.AssetID,
			TagID:     tag.ID,
			CreatedAt: nowStr,
			Origin:    store.OriginImport,
		}); err != nil {
			return fmt.Errorf("sidecar-import: 绑定资产 %s 标签 %s 失败: %w", b.AssetID, b.TagName, err)
		}
	}
	for _, aid := range plan.AffectedIDs {
		touchedAssets[aid] = struct{}{}
	}
	return nil
}
