package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

type detailSourceCharResp struct {
	Source           string   `json:"source"`
	SourceOrigin     string   `json:"sourceOrigin"`
	Characters       []string `json:"characters"`
	CharacterEntries []struct {
		SourceName    string `json:"sourceName"`
		CharacterName string `json:"characterName"`
	} `json:"characterEntries"`
}

func putSourceCharacters(t *testing.T, env *testEnv, assetID, body string, wantStatus int) detailSourceCharResp {
	t.Helper()
	resp := env.do(t, http.MethodPut, "/api/v1/assets/"+assetID+"/source-characters", body)
	defer closeBody(resp)
	if resp.StatusCode != wantStatus {
		t.Fatalf("PUT source-characters 状态码 = %d, want %d", resp.StatusCode, wantStatus)
	}
	var out detailSourceCharResp
	if wantStatus == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatalf("解析详情响应失败: %v", err)
		}
	}
	return out
}

// TestPutAssetSourceCharactersAndListDetail 覆盖 PUT /api/v1/assets/{assetId}/source-characters：
// 显式标注与别名归一、跨出处同名角色保留、列表/详情 sourceOrigin、清空出处保锁定、
// resetToInferred 回退重推断，以及 404/400 边界拒绝。
func TestPutAssetSourceCharactersAndListDetail(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	now := store.FormatTimestamp(time.Now())

	asset, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: uuid.NewString(), LibraryID: env.libID, RelPath: "守望先锋_天使 9.jpg",
		FileName: "守望先锋_天使 9.jpg", MediaType: "image", SizeBytes: 10,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("插入常规资产失败: %v", err)
	}

	// 1) 显式标注：ow -> 守望先锋，Dmon -> D.Mon，同时挂跨出处同名角色「红莲」。
	detail := putSourceCharacters(t, env, asset.AssetID, `{
		"source": "ow",
		"characters": ["Dmon"],
		"characterEntries": [
			{"sourceName": "胜利女神", "characterName": "红莲"},
			{"sourceName": "崩坏", "characterName": "红莲"}
		]
	}`, http.StatusOK)
	if detail.Source != "守望先锋" || detail.SourceOrigin != store.SourceOriginExplicit {
		t.Fatalf("显式标注 source/origin = (%q, %q), want (守望先锋, explicit)", detail.Source, detail.SourceOrigin)
	}
	if len(detail.Characters) != 2 || len(detail.CharacterEntries) != 3 {
		t.Fatalf("期望兼容去重 characters=2 / characterEntries=3，得到 %+v / %+v", detail.Characters, detail.CharacterEntries)
	}
	assertListSourceOrigin(t, env, asset.AssetID, store.SourceOriginExplicit)

	// 2) 显式清空出处：归「其他」且保持 explicit 锁定。
	cleared := putSourceCharacters(t, env, asset.AssetID, `{"source": null, "characters": []}`, http.StatusOK)
	if cleared.Source != sourceOtherLabel || cleared.SourceOrigin != store.SourceOriginExplicit || len(cleared.CharacterEntries) != 0 {
		t.Fatalf("显式清空结果异常: %+v", cleared)
	}

	// 3) 重置回 inferred：解除锁定并按文件名「守望先锋_天使 9.jpg」立即重推断。
	reset := putSourceCharacters(t, env, asset.AssetID, `{"resetToInferred": true}`, http.StatusOK)
	if reset.SourceOrigin != store.SourceOriginInferred || reset.Source != "守望先锋" {
		t.Fatalf("重置后 source/origin = (%q, %q), want (守望先锋, inferred)", reset.Source, reset.SourceOrigin)
	}
	if len(reset.CharacterEntries) != 1 || reset.CharacterEntries[0].CharacterName != "天使" || reset.CharacterEntries[0].SourceName != "守望先锋" {
		t.Fatalf("重置后 characterEntries = %+v, want [{守望先锋 天使}]", reset.CharacterEntries)
	}

	// 4) 边界拒绝：不存在资产 404、空角色名 400、COS 库资产 400。
	putSourceCharacters(t, env, uuid.NewString(), `{"source":"守望先锋"}`, http.StatusNotFound)
	putSourceCharacters(t, env, asset.AssetID, `{"characterEntries":[{"characterName":"  "}]}`, http.StatusBadRequest)
	assertCosAssetRejected(t, env, now)
}

func assertListSourceOrigin(t *testing.T, env *testEnv, assetID, wantOrigin string) {
	t.Helper()
	listResp := env.do(t, http.MethodGet, "/api/v1/assets", "")
	defer closeBody(listResp)
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /assets 状态码 = %d, want 200", listResp.StatusCode)
	}
	var page struct {
		Items []struct {
			ID           string `json:"id"`
			SourceOrigin string `json:"sourceOrigin"`
		} `json:"items"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&page); err != nil {
		t.Fatalf("解析列表响应失败: %v", err)
	}
	for _, it := range page.Items {
		if it.ID == assetID {
			if it.SourceOrigin != wantOrigin {
				t.Fatalf("GET /assets sourceOrigin = %q, want %q", it.SourceOrigin, wantOrigin)
			}
			return
		}
	}
	t.Fatalf("GET /assets 未找到资产 %s", assetID)
}

func assertCosAssetRejected(t *testing.T, env *testEnv, now string) {
	t.Helper()
	ctx := context.Background()
	cosRoot := filepath.Join(env.dataDir, "cos-sc-test")
	if err := os.MkdirAll(cosRoot, 0o755); err != nil {
		t.Fatalf("建 COS 目录失败: %v", err)
	}
	cosLib, err := env.q.CreateLibrary(ctx, db.CreateLibraryParams{
		ID: uuid.NewString(), Name: "COS标注拒绝库", RootPath: cosRoot,
		Kind: "cos", CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("建 COS 库失败: %v", err)
	}
	cosAsset, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
		AssetID: uuid.NewString(), LibraryID: cosLib.ID, RelPath: "作者/作品/1.jpg",
		FileName: "1.jpg", MediaType: "image", SizeBytes: 10,
		Mtime: now, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("插 COS 资产失败: %v", err)
	}
	putSourceCharacters(t, env, cosAsset.AssetID, `{"source":"守望先锋"}`, http.StatusBadRequest)
}

// TestFacetsCharacterSourceDisambiguation 锁定 Phase 5 D-12：同一角色名跨 ≥2 个出处时，
// GET /api/v1/assets/facets 返回独立角色桶并各自携带 sourceName 供客户端消歧。
func TestFacetsCharacterSourceDisambiguation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	a1 := env.assetIDByPath(t, "a.jpg")
	a2 := env.assetIDByPath(t, "b.jpg")
	now := store.NullTimestamp(store.FormatTimestamp(time.Now()))

	for _, p := range []db.AddAssetCharacterParams{
		{AssetID: a1, SourceName: "胜利女神", CharacterName: "红莲", CreatedAt: now, Origin: store.OriginClient},
		{AssetID: a2, SourceName: "崩坏", CharacterName: "红莲", CreatedAt: now, Origin: store.OriginClient},
	} {
		if err := env.q.AddAssetCharacter(ctx, p); err != nil {
			t.Fatalf("AddAssetCharacter 失败: %v", err)
		}
	}

	raw := getFacets(t, env, "?partition=regular")
	var resp struct {
		Characters []struct {
			Key        string `json:"key"`
			Name       string `json:"name"`
			SourceName string `json:"sourceName"`
			FileCount  int    `json:"fileCount"`
			Kind       string `json:"kind"`
		} `json:"characters"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("解析 facets 响应失败: %v", err)
	}
	gotSources := map[string]int{}
	for _, b := range resp.Characters {
		if b.Kind == "character" && b.Name == "红莲" && b.Key == "红莲" {
			gotSources[b.SourceName] = b.FileCount
		}
	}
	if gotSources["胜利女神"] != 1 || gotSources["崩坏"] != 1 || len(gotSources) != 2 {
		t.Fatalf("跨出处同名角色 facets = %+v, want 胜利女神:1 与 崩坏:1", resp.Characters)
	}
}
