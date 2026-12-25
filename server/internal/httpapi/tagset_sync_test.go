// tagset_sync_test.go：运行时标签组改动时间（assets.tag_set_updated_at）随动测试：
// 替换式 PUT、单关联解绑、删除标签级联清关联。
package httpapi

import (
	"net/http"
	"testing"
	"time"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// seedAssetWithTag 库内侧造数：资产 + 已挂标签 +
// 标签组改动时间置为毫秒 tagSetMs（0 = 保持 "" 哨兵，模拟未知/旧数据）。
func seedAssetWithTag(t *testing.T, e *testEnv, assetID, fileName, tagName string, tagSetMs int64) string {
	t.Helper()
	now := e.clock.Now().Format(time.RFC3339Nano)
	if _, err := e.q.UpsertAsset(t.Context(), db.UpsertAssetParams{
		AssetID: assetID, LibraryID: e.libID,
		RelPath: "sync/" + fileName, FileName: fileName,
		MediaType: "image", SizeBytes: 10, Mtime: now, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("造资产失败: %v", err)
	}
	tagID := "tag-" + tagName
	if _, err := e.q.CreateScopedTag(t.Context(), db.CreateScopedTagParams{ID: tagID, Scope: "image", Name: tagName, CreatedAt: now}); err != nil {
		t.Fatalf("造标签失败: %v", err)
	}
	if err := e.q.AddAssetTag(t.Context(), db.AddAssetTagParams{AssetID: assetID, TagID: tagID, CreatedAt: now}); err != nil {
		t.Fatalf("挂标签失败: %v", err)
	}
	if tagSetMs > 0 {
		if err := e.q.TouchAssetTagSet(t.Context(), db.TouchAssetTagSetParams{
			AssetID: assetID, TagSetUpdatedAt: store.FormatTimestamp(time.UnixMilli(tagSetMs)),
		}); err != nil {
			t.Fatalf("置标签组时间失败: %v", err)
		}
	}
	return tagID
}

// tagSetTimeRaw 查标签组改动时间原值（"" = 未知哨兵）。
func tagSetTimeRaw(t *testing.T, e *testEnv, assetID string) string {
	t.Helper()
	var raw string
	if err := e.conn.QueryRow(`SELECT tag_set_updated_at FROM assets WHERE asset_id = ?`, assetID).Scan(&raw); err != nil {
		t.Fatalf("查标签组时间失败: %v", err)
	}
	return raw
}

// TestTagSync_handlerMutationsBumpTime：运行时标签组变更路径全部随动——
// 替换式 PUT、单关联解绑、删除标签级联清关联。先置哨兵时间，变更后断言
// 离开哨兵（不依赖测试时钟推进）。
func TestTagSync_handlerMutationsBumpTime(t *testing.T) {
	e := newTestEnv(t)
	assetID := "01900000-0000-7000-8000-00000000ca05"
	seedAssetWithTag(t, e, assetID, "h.jpg", "哨兵前", 0)
	const sentinel = "2000-01-01T00:00:00Z"
	setSentinel := func() {
		t.Helper()
		if err := e.q.TouchAssetTagSet(t.Context(), db.TouchAssetTagSetParams{AssetID: assetID, TagSetUpdatedAt: sentinel}); err != nil {
			t.Fatalf("置哨兵失败: %v", err)
		}
	}

	// 替换式 PUT：同资产新建+挂另一标签
	if _, err := e.q.CreateScopedTag(t.Context(), db.CreateScopedTagParams{ID: "tag-put", Scope: "image", Name: "PUT标签", CreatedAt: sentinel}); err != nil {
		t.Fatalf("造 PUT 标签失败: %v", err)
	}
	setSentinel()
	resp := e.do(t, http.MethodPut, "/api/v1/assets/"+assetID+"/tags", `{"tagIds":["tag-put"]}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT 标签应 204，got %d", resp.StatusCode)
	}
	if raw := tagSetTimeRaw(t, e, assetID); raw == sentinel {
		t.Error("PUT 替换后标签组时间未随动")
	}

	// 单关联解绑：先重置哨兵，DELETE 单标签
	setSentinel()
	resp = e.do(t, http.MethodDelete, "/api/v1/assets/"+assetID+"/tags/PUT标签", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE 单标签应 204，got %d", resp.StatusCode)
	}
	if raw := tagSetTimeRaw(t, e, assetID); raw == sentinel {
		t.Error("单解绑后标签组时间未随动")
	}

	// 删除标签级联清关联：重挂回再从池里删
	if err := e.q.AddAssetTag(t.Context(), db.AddAssetTagParams{AssetID: assetID, TagID: "tag-哨兵前", CreatedAt: sentinel}); err != nil {
		t.Fatalf("重挂标签失败: %v", err)
	}
	setSentinel()
	resp = e.do(t, http.MethodDelete, "/api/v1/tags/tag-哨兵前", "")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE 池标签应 204，got %d", resp.StatusCode)
	}
	if raw := tagSetTimeRaw(t, e, assetID); raw == sentinel {
		t.Error("删除标签级联清关联后标签组时间未随动")
	}
}
