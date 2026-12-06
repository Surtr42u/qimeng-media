package scanner

import (
	"context"
	"database/sql"
	"testing"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// TestExplicitSourceAndCharactersImmuneToRescanAndSelfHeal 锁定 Phase 5 D-12 核心红线：
// source_origin='explicit' 的资产在文件变更重扫、EnrichAsset（改名/移动重富化）、
// RecomputeEnrichment（词表变更重算）与 SelfHealEnrichmentIfNeeded（引擎自愈）中
// 永不被覆盖；同库 source_origin='inferred' 资产正常刷新且写入正确 source_name。
func TestExplicitSourceAndCharactersImmuneToRescanAndSelfHeal(t *testing.T) {
	ctx := context.Background()
	probe := newProbeStub(nil, nil)
	env := newTestEnv(t, probe.call)

	const explicitFile = "守望先锋_天使 1.jpg"
	const inferredFile = "守望先锋_黑百合 2.jpg"
	env.writeFile(t, explicitFile, 100)
	env.writeFile(t, inferredFile, 100)

	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("首扫失败: %v", err)
	}
	explicitAsset := env.assetByPath(t, explicitFile)
	inferredAsset := env.assetByPath(t, inferredFile)

	// 校验推断落库自带 source_name。
	inferredChars, err := env.q.ListAssetCharacters(ctx, inferredAsset.AssetID)
	if err != nil {
		t.Fatalf("ListAssetCharacters 失败: %v", err)
	}
	if len(inferredChars) != 1 || inferredChars[0].SourceName != "守望先锋" || inferredChars[0].CharacterName != "黑百合" {
		t.Fatalf("首扫推断角色 = %+v, want [{守望先锋 黑百合}]", inferredChars)
	}

	// 将 explicitAsset 人工锁定为 explicit（故意与文件名「守望先锋_天使」不同，检验防覆盖）。
	nowStr := store.FormatTimestamp(env.s.now())
	if _, err := env.q.UpdateAssetSourceWithOrigin(ctx, db.UpdateAssetSourceWithOriginParams{
		Source:       sql.NullString{String: "胜利女神", Valid: true},
		SourceOrigin: store.SourceOriginExplicit,
		UpdatedAt:    nowStr,
		AssetID:      explicitAsset.AssetID,
	}); err != nil {
		t.Fatalf("标记 explicit 失败: %v", err)
	}
	if err := env.q.DeleteAssetCharacters(ctx, explicitAsset.AssetID); err != nil {
		t.Fatalf("清理旧角色失败: %v", err)
	}
	if err := env.q.AddAssetCharacter(ctx, db.AddAssetCharacterParams{
		AssetID:       explicitAsset.AssetID,
		SourceName:    "胜利女神",
		CharacterName: "红莲",
		CreatedAt:     store.NullTimestamp(nowStr),
		Origin:        store.OriginClient,
	}); err != nil {
		t.Fatalf("写入显式角色失败: %v", err)
	}

	// 1) 文件 size 变更触发重扫（ingestNormalFile + UpsertAsset DO UPDATE）：explicit 必须纹丝不动。
	env.writeFile(t, explicitFile, 250)
	if _, err := env.s.Scan(ctx, env.lib); err != nil {
		t.Fatalf("变更重扫失败: %v", err)
	}
	assertExplicitPreserved(t, env, explicitAsset.AssetID, "重扫")

	// 2) EnrichAsset（模拟移动/改名重富化）：explicit 必须跳过不覆盖。
	if err := env.s.EnrichAsset(ctx, env.lib.ID, explicitAsset.AssetID); err != nil {
		t.Fatalf("EnrichAsset 失败: %v", err)
	}
	assertExplicitPreserved(t, env, explicitAsset.AssetID, "EnrichAsset")

	// 3) RecomputeEnrichment + SelfHealEnrichmentIfNeeded：explicit 不被覆盖，inferred 正常补回。
	if err := env.q.DeleteAssetCharacters(ctx, inferredAsset.AssetID); err != nil {
		t.Fatalf("清空 inferred 角色失败: %v", err)
	}
	if err := env.s.RecomputeEnrichment(ctx, env.lib.ID); err != nil {
		t.Fatalf("RecomputeEnrichment 失败: %v", err)
	}
	assertExplicitPreserved(t, env, explicitAsset.AssetID, "RecomputeEnrichment")
	if got := characterNames(t, env, inferredAsset.AssetID); len(got) != 1 || got[0] != "黑百合" {
		t.Fatalf("RecomputeEnrichment 应正常刷新 inferred 资产, got %v", got)
	}

	if err := env.s.SelfHealEnrichmentIfNeeded(ctx); err != nil {
		t.Fatalf("SelfHealEnrichmentIfNeeded 失败: %v", err)
	}
	assertExplicitPreserved(t, env, explicitAsset.AssetID, "SelfHeal")
}

func assertExplicitPreserved(t *testing.T, env *testEnv, assetID, stage string) {
	t.Helper()
	ctx := context.Background()
	got, err := env.q.GetAsset(ctx, assetID)
	if err != nil {
		t.Fatalf("%s: GetAsset 失败: %v", stage, err)
	}
	if got.SourceOrigin != store.SourceOriginExplicit {
		t.Fatalf("%s: source_origin = %q, want %q", stage, got.SourceOrigin, store.SourceOriginExplicit)
	}
	if !got.Source.Valid || got.Source.String != "胜利女神" {
		t.Fatalf("%s: source = %+v, want 胜利女神", stage, got.Source)
	}
	chars, err := env.q.ListAssetCharacters(ctx, assetID)
	if err != nil {
		t.Fatalf("%s: ListAssetCharacters 失败: %v", stage, err)
	}
	if len(chars) != 1 || chars[0].SourceName != "胜利女神" || chars[0].CharacterName != "红莲" {
		t.Fatalf("%s: characters = %+v, want [{胜利女神 红莲}]", stage, chars)
	}
}
