package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// TestAssetsSortNameNaturalOrderPagination 端到端验证 GET /api/v1/assets?sort=name
// 按自然序排列（数字自然序、前导零确定性、组图半/全角页码、ASCII 大小写不敏感）
// 且经真实 JSON/base64 Keyset 游标在 ASC/DESC 两方向翻页不漏行、不重复。
func TestAssetsSortNameNaturalOrderPagination(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	now := store.FormatTimestamp(env.clock.Now())

	seedNames := []string{
		"朱诺 10.jpg",
		"朱诺 2.jpg",
		"朱诺 1 (10).jpg",
		"朱诺 1 (2).jpg",
		"朱诺 1（10）.jpg",
		"朱诺 1（2）.jpg",
		"01.jpg",
		"1.jpg",
		"A10.jpg",
		"a2.jpg",
		"b1.jpg",
	}
	for i, name := range seedNames {
		if _, err := env.q.UpsertAsset(ctx, db.UpsertAssetParams{
			AssetID:   uuid.NewString(),
			LibraryID: env.libID,
			RelPath:   "natsort/" + name,
			FileName:  name,
			MediaType: "image",
			SizeBytes: int64(1024 + i),
			Mtime:     now,
			CreatedAt: now,
			UpdatedAt: now,
		}); err != nil {
			t.Fatalf("写入合成资产 %q 失败: %v", name, err)
		}
	}

	wantAsc := []string{
		"01.jpg",
		"1.jpg",
		"a2.jpg",
		"A10.jpg",
		"b1.jpg",
		"朱诺 1 (2).jpg",
		"朱诺 1 (10).jpg",
		"朱诺 1（2）.jpg",
		"朱诺 1（10）.jpg",
		"朱诺 2.jpg",
		"朱诺 10.jpg",
	}
	wantDesc := slices.Clone(wantAsc)
	slices.Reverse(wantDesc)

	collectAll := func(order string, limit int) []string {
		t.Helper()
		var got []string
		cursor := ""
		for pageNum := 0; pageNum < 20; pageNum++ {
			q := fmt.Sprintf("/api/v1/assets?libraryId=%s&directory=natsort&sort=name&order=%s&limit=%d",
				url.QueryEscape(env.libID), order, limit)
			if cursor != "" {
				q += "&cursor=" + url.QueryEscape(cursor)
			}
			resp := env.do(t, http.MethodGet, q, "")
			var page gen.AssetPage
			if err := decodeBody(resp, &page); err != nil {
				closeBody(resp)
				t.Fatalf("解析第 %d 页失败: %v", pageNum+1, err)
			}
			closeBody(resp)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("order=%s 第 %d 页期望 200，得到 %d", order, pageNum+1, resp.StatusCode)
			}
			for _, it := range deref(page.Items) {
				if it.FileName == nil {
					t.Fatal("返回条目缺少 fileName")
				}
				got = append(got, *it.FileName)
			}
			if page.NextCursor == nil || *page.NextCursor == "" {
				break
			}
			cursor = *page.NextCursor
		}
		return got
	}

	for _, limit := range []int{2, 4, 20} {
		if got := collectAll("asc", limit); !slices.Equal(got, wantAsc) {
			t.Fatalf("ASC limit=%d:\ngot  = %q\nwant = %q", limit, got, wantAsc)
		}
		if got := collectAll("desc", limit); !slices.Equal(got, wantDesc) {
			t.Fatalf("DESC limit=%d:\ngot  = %q\nwant = %q", limit, got, wantDesc)
		}
	}
}
