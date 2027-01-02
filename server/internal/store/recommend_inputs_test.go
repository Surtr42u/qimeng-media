package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"qimeng-media/server/internal/store/db"
)

// Canonical fixture is shared with db-level raw-query benchmarks.
//
//go:embed db/testdata/recommend_workload.sql
var recommendReadWorkload string

func BenchmarkRecommendationInputLoading(b *testing.B) {
	conn, q := openTestDB(b)
	if _, err := conn.Exec(recommendReadWorkload); err != nil {
		b.Fatal(err)
	}
	for _, scenario := range []struct {
		name, media string
		count       int
	}{
		{"wide", "", 20000}, {"video_1pct", "video", 200}, {"image_99pct", "image", 19800}, {"empty", "missing", 0}, {"half", "video", 10000},
	} {
		if scenario.name == "half" {
			if _, err := conn.Exec(`UPDATE assets SET media_type=CASE WHEN CAST(substr(asset_id,2) AS INTEGER)%2=0 THEN 'video' ELSE 'image' END`); err != nil {
				b.Fatal(err)
			}
		}
		media := sql.NullString{String: scenario.media, Valid: scenario.media != ""}
		for _, baseline := range []bool{true, false} {
			name := "adaptive"
			if baseline {
				name = "baseline"
			}
			b.Run(scenario.name+"/"+name, func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					var input RecommendationInputs
					var err error
					if baseline {
						input.Rows, err = q.ListAssetsRecommendInput(context.Background(), db.ListAssetsRecommendInputParams{Day: "2026-01-01", MediaType: media, CosOnly: int64(0)})
						if err != nil {
							b.Fatal(err)
						}
						rawTags, tagErr := q.ListAllAssetTagDetails(context.Background())
						if tagErr != nil {
							b.Fatal(tagErr)
						}
						input.TagsByAsset, input.TagDetailsByAsset = groupRecommendationTagDetails(rawTags, nil)
					} else {
						input, err = LoadRecommendationInputs(context.Background(), q, "2026-01-01", media, 0)
					}
					if err != nil {
						b.Fatal(err)
					}
					if len(input.Rows) != scenario.count {
						b.Fatalf("candidates=%d", len(input.Rows))
					}
					for _, row := range input.Rows {
						if len(input.TagsByAsset[row.AssetID]) != 2 || len(input.TagDetailsByAsset[row.AssetID]) != 2 {
							b.Fatal("标签缺失")
						}
					}
					tags := 0
					for _, details := range input.TagDetailsByAsset {
						tags += len(details)
					}
					b.ReportMetric(float64(tags), "tag-rows/op")
				}
			})
		}
	}
}

type recommendReadTrace struct {
	*sql.DB
	mu    sync.Mutex
	names []string
	stale bool
}

func (r *recommendReadTrace) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	r.mu.Lock()
	r.names = append(r.names, strings.SplitN(query, "\n", 2)[0])
	r.mu.Unlock()
	return r.DB.QueryContext(ctx, query, args...)
}

func (r *recommendReadTrace) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	r.mu.Lock()
	r.names = append(r.names, strings.SplitN(query, "\n", 2)[0])
	r.mu.Unlock()
	if r.stale && strings.HasPrefix(query, "-- name: CountRecommendScope") {
		return r.DB.QueryRowContext(ctx, `SELECT 4,0`)
	}
	return r.DB.QueryRowContext(ctx, query, args...)
}

func TestRecommendationInputPlanPreservesAllCandidates(t *testing.T) {
	conn, q := openTestDB(t)
	lib := newLibrary(t, q)
	for i := 0; i < 4; i++ {
		media := "image"
		if i == 0 {
			media = "video"
		}
		if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{AssetID: fmt.Sprintf("synthetic-%d", i), LibraryID: lib,
			RelPath: fmt.Sprintf("%d.jpg", i), FileName: fmt.Sprintf("%d.jpg", i), MediaType: media, SizeBytes: 1024,
			Mtime: "2026-01-01", CreatedAt: "2026-01-01", UpdatedAt: "2026-01-01"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(`INSERT INTO tags(id,scope,name,parent_id,hidden,created_at) VALUES('p','video','Root',NULL,0,'2026-01-01'),('a','video','Alpha','p',0,'2026-01-01');
		INSERT INTO asset_tags(asset_id,tag_id,created_at) SELECT asset_id,'a','2026-01-01' FROM assets;
		INSERT INTO asset_characters(asset_id,source_name,character_name) VALUES('synthetic-0','SrcA','Char0');
		INSERT INTO authors(id,display_name,type,followed,created_at) VALUES('au_reg','RegAuthor','regular',1,'2026-01-01');
		INSERT INTO asset_authors(asset_id,author_id) VALUES('synthetic-0','au_reg');
		INSERT INTO view_events(asset_id,kind,session_id,started_at,seconds,day) VALUES
			('synthetic-0','open','s1','2026-01-01T08:00:00.000Z',NULL,'2026-01-01'),
			('synthetic-0','dwell','s1','2026-01-01T08:00:05.000Z',45,'2026-01-01'),
			('synthetic-0','open','legacy','2025-01-01T08:00:00.000Z',NULL,NULL);`); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		media string
		count int
		plan  string
		stale bool
	}{
		{"", 4, "ListAssetsRecommendInput", false}, {"video", 1, "ListAssetsRecommendCandidateInput", false},
		{"image", 3, "ListAssetsRecommendInput", false}, {"missing", 0, "ListAssetsRecommendCandidateInput", false},
		{"image", 3, "ListAssetsRecommendCandidateInput", true},
	} {
		t.Run(fmt.Sprintf("%s/stale=%v", scenario.media, scenario.stale), func(t *testing.T) {
			trace := &recommendReadTrace{DB: conn, stale: scenario.stale}
			media := sql.NullString{String: scenario.media, Valid: scenario.media != ""}
			input, err := LoadRecommendationInputs(context.Background(), db.New(trace), "2026-01-01", media, 0)
			if err != nil {
				t.Fatal(err)
			}
			if len(input.Rows) != scenario.count {
				t.Fatalf("candidate count %d", len(input.Rows))
			}
			if !slices.Contains(trace.names, "-- name: "+scenario.plan+" :many") {
				t.Fatal("选择错误计划", trace.names)
			}
			// 宽流默认不增加 CountRecommendScope 观测查询（主查询 + 4 组特征/事件查询 = 5）。
			if scenario.media == "" && len(trace.names) != 5 {
				t.Fatal("普通宽流不能增加观测查询", trace.names)
			}
			expected, err := q.ListAssetsRecommendInput(context.Background(), db.ListAssetsRecommendInputParams{Day: "2026-01-01", MediaType: media, CosOnly: int64(0)})
			if err != nil {
				t.Fatal(err)
			}
			if len(expected) != len(input.Rows) || (len(expected) > 0 && !reflect.DeepEqual(expected, input.Rows)) {
				t.Fatal("输入字段/顺序改变")
			}
			for _, row := range input.Rows {
				if !slices.Equal(input.TagsByAsset[row.AssetID], []string{"Alpha"}) {
					t.Fatal("标签改变")
				}
				details := input.TagDetailsByAsset[row.AssetID]
				if len(details) != 1 || details[0].TagID != "a" || details[0].Scope != "video" || details[0].ParentID != "p" {
					t.Fatalf("标签详情不符: %+v", details)
				}
			}
			if scenario.media == "" || scenario.media == "video" {
				if !slices.Equal(input.CharactersByAsset["synthetic-0"], []string{"Char0"}) {
					t.Fatalf("角色缺失: %+v", input.CharactersByAsset)
				}
				authors := input.AuthorsByAsset["synthetic-0"]
				if len(authors) != 1 || authors[0].AuthorID != "au_reg" || authors[0].AuthorType != "regular" || !authors[0].Followed {
					t.Fatalf("作者特征不符: %+v", authors)
				}
				dated := input.DatedEventsByAsset["synthetic-0"]
				if len(dated) != 1 || dated[0].Day != "2026-01-01" || dated[0].ViewCount != 1 || dated[0].BrowseSeconds != 45 {
					t.Fatalf("带日事件汇总不符（legacy NULL day 不应混入）: %+v", dated)
				}
			}
		})
	}
}

func TestRecommendationInputsIsolateCosAndRegularFeatures(t *testing.T) {
	conn, q := openTestDB(t)
	lib := newLibrary(t, q)
	if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{
		AssetID: "reg-1", LibraryID: lib, RelPath: "reg.jpg", FileName: "reg.jpg", MediaType: "image",
		SizeBytes: 100, Mtime: "2026-01-01", Source: sql.NullString{String: "SrcReg", Valid: true}, CreatedAt: "2026-01-01", UpdatedAt: "2026-01-01",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertAsset(context.Background(), db.UpsertAssetParams{
		AssetID: "cos-1", LibraryID: lib, RelPath: "cos.jpg", FileName: "cos.jpg", MediaType: "image",
		SizeBytes: 100, Mtime: "2026-01-01", CosWork: sql.NullString{String: "WorkCos", Valid: true}, CreatedAt: "2026-01-01", UpdatedAt: "2026-01-01",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`
		INSERT INTO authors(id,display_name,type,followed,created_at) VALUES
			('au_reg','RegA','regular',0,'2026-01-01'),
			('cos_c1','CosA','cos',1,'2026-01-01');
		INSERT INTO asset_authors(asset_id,author_id) VALUES ('reg-1','au_reg'),('cos-1','cos_c1');
		INSERT INTO tags(id,scope,name,created_at) VALUES ('t_reg','image','RegTag','2026-01-01'),('t_cos','image','CosTag','2026-01-01');
		INSERT INTO asset_tags(asset_id,tag_id,created_at) VALUES ('reg-1','t_reg','2026-01-01'),('cos-1','t_cos','2026-01-01');
		INSERT INTO view_events(asset_id,kind,session_id,started_at,day) VALUES
			('reg-1','open','s1','2026-01-01T10:00:00.000Z','2026-01-01'),
			('cos-1','open','s2','2026-01-01T10:00:00.000Z','2026-01-01');
	`); err != nil {
		t.Fatal(err)
	}

	regIn, err := LoadRecommendationInputs(context.Background(), q, "2026-01-01", sql.NullString{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(regIn.Rows) != 1 || regIn.Rows[0].AssetID != "reg-1" {
		t.Fatalf("常规流候选不符: %+v", regIn.Rows)
	}
	if _, leaked := regIn.TagDetailsByAsset["cos-1"]; leaked {
		t.Fatal("常规流特征表泄露了 COS 标签")
	}
	if _, leaked := regIn.AuthorsByAsset["cos-1"]; leaked {
		t.Fatal("常规流作者表泄露了 COS 作者")
	}
	if _, leaked := regIn.DatedEventsByAsset["cos-1"]; leaked {
		t.Fatal("常规流事件表泄露了 COS 事件")
	}

	cosIn, err := LoadRecommendationInputs(context.Background(), q, "2026-01-01", sql.NullString{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(cosIn.Rows) != 1 || cosIn.Rows[0].AssetID != "cos-1" || !cosIn.Rows[0].CosWork.Valid || cosIn.Rows[0].CosWork.String != "WorkCos" {
		t.Fatalf("COS 流候选或 CosWork 不符: %+v", cosIn.Rows)
	}
	if _, leaked := cosIn.TagDetailsByAsset["reg-1"]; leaked {
		t.Fatal("COS 流特征表泄露了常规标签")
	}
	if _, leaked := cosIn.AuthorsByAsset["reg-1"]; leaked {
		t.Fatal("COS 流作者表泄露了常规作者")
	}
	if _, leaked := cosIn.DatedEventsByAsset["reg-1"]; leaked {
		t.Fatal("COS 流事件表泄露了常规事件")
	}
}

func TestRecommendationInputEmptyDatabase(t *testing.T) {
	_, q := openTestDB(t)
	media := sql.NullString{String: "video", Valid: true}
	scope, err := q.CountRecommendScope(context.Background(), db.CountRecommendScopeParams{MediaType: media, CosOnly: int64(1)})
	if err != nil || scope.TotalAssets != 0 || scope.CandidateAssets != 0 {
		t.Fatalf("空库规模必须为整数零: %+v %v", scope, err)
	}
	input, err := LoadRecommendationInputs(context.Background(), q, "2026-01-01", media, 1)
	if err != nil || len(input.Rows) != 0 || len(input.TagsByAsset) != 0 || len(input.TagDetailsByAsset) != 0 ||
		len(input.CharactersByAsset) != 0 || len(input.AuthorsByAsset) != 0 || len(input.DatedEventsByAsset) != 0 {
		t.Fatalf("空库装载失败: %+v %v", input, err)
	}
}
