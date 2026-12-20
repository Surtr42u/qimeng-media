package mediawrite

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"

	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/thumbnail"
)

func TestDuplicateIgnoresExactGroupPruningAndThirdAsset(t *testing.T) {
	svc, libID, _, pngBytes := uploadFixture(t)
	ctx := context.Background()

	upload := func(name string) string {
		t.Helper()
		a, err := svc.Direct(ctx, DirectUpload{
			LibraryID:     libID,
			Filename:      name,
			ContentLength: int64(len(pngBytes)),
			Body:          bytes.NewReader(pngBytes),
		})
		if err != nil {
			t.Fatalf("上传 %s 失败: %v", name, err)
		}
		return a.AssetID
	}

	a1 := upload("dup_a.png")
	a2 := upload("dup_b.png")
	fileSize := int64(len(pngBytes))

	list, err := svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Limit: 20})
	if err != nil || list.TotalGroups != 1 || list.ReclaimableBytes != fileSize {
		t.Fatalf("初始同指纹分组异常: list=%+v err=%v", list, err)
	}

	// 1) 反序传入成对忽略 -> 规范化落库并隐藏整组。
	res, err := svc.CreateDuplicateIgnores(ctx, CreateDuplicateIgnoresRequest{
		Scope: store.DuplicateIgnoreScopeExact,
		Pairs: []DuplicateIgnorePairInput{{AssetIDA: a2, AssetIDB: a1}},
	})
	if err != nil || res.CreatedOrUpdated != 1 {
		t.Fatalf("创建成对忽略失败: res=%+v err=%v", res, err)
	}
	list, err = svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Limit: 20})
	if err != nil || list.TotalGroups != 0 || list.ReclaimableBytes != 0 || len(list.Groups) != 0 {
		t.Fatalf("忽略 (a1,a2) 后应隐藏组: list=%+v err=%v", list, err)
	}

	// 2) 新增第 3 份相同文件 -> a3 与 a1/a2 均未忽略，整组重新浮现且重算可释放字节数。
	a3 := upload("dup_c.png")
	list, err = svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Limit: 20})
	if err != nil || list.TotalGroups != 1 || len(list.Groups) != 1 || len(list.Groups[0].Items) != 3 || list.ReclaimableBytes != 2*fileSize {
		t.Fatalf("新增第 3 份重复应全部保留并重算字节: list=%+v err=%v", list, err)
	}

	// 3) 整组展开忽略 [a1, a2, a3] -> 展开为 3 对，全部隐藏。
	res, err = svc.CreateDuplicateIgnores(ctx, CreateDuplicateIgnoresRequest{
		Scope:    store.DuplicateIgnoreScopeExact,
		AssetIDs: []string{a1, a2, a3},
	})
	if err != nil || res.CreatedOrUpdated != 3 {
		t.Fatalf("整组展开忽略应写入 3 对: res=%+v err=%v", res, err)
	}
	list, err = svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Limit: 20})
	if err != nil || list.TotalGroups != 0 || len(list.Groups) != 0 {
		t.Fatalf("整组展开忽略后应隐藏: list=%+v err=%v", list, err)
	}

	// 4) 新增第 4 份 a4，并仅忽略 (a1,a4) 与 (a2,a4) -> 仅 (a3,a4) 未忽略，组内只剩 2 项且 reclaimableBytes=1*fileSize。
	a4 := upload("dup_d.png")
	if _, err := svc.CreateDuplicateIgnores(ctx, CreateDuplicateIgnoresRequest{
		Scope: store.DuplicateIgnoreScopeExact,
		Pairs: []DuplicateIgnorePairInput{
			{AssetIDA: a1, AssetIDB: a4},
			{AssetIDA: a2, AssetIDB: a4},
		},
	}); err != nil {
		t.Fatalf("忽略 (a1,a4)/(a2,a4) 失败: %v", err)
	}
	list, err = svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Limit: 20})
	if err != nil || list.TotalGroups != 1 || len(list.Groups) != 1 || len(list.Groups[0].Items) != 2 || list.ReclaimableBytes != fileSize {
		t.Fatalf("剪枝后应仅剩参与未忽略边的 2 项并重算字节: list=%+v err=%v", list, err)
	}
	gotIDs := map[string]bool{
		list.Groups[0].Items[0].AssetID: true,
		list.Groups[0].Items[1].AssetID: true,
	}
	if !gotIDs[a3] || !gotIDs[a4] {
		t.Fatalf("剪枝后应仅保留 a3/a4, got=%v", gotIDs)
	}

	// 5) 撤销 (a1,a2) 后重新出现。
	if err := svc.DeleteDuplicateIgnore(ctx, store.DuplicateIgnoreScopeExact, a2, a1); err != nil {
		t.Fatalf("撤销忽略失败: %v", err)
	}
	list, err = svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Limit: 20})
	if err != nil || list.TotalGroups != 1 || len(list.Groups[0].Items) != 4 {
		t.Fatalf("撤销 (a1,a2) 后 4 项均参与未忽略边: list=%+v err=%v", list, err)
	}
}

func TestDuplicateIgnoresSimilarThirdAssetAndContentVersionAutoInvalidation(t *testing.T) {
	svc, libID, _, smallPNG := uploadFixture(t)
	svc.thumbs = thumbnail.NewGenerator(svc.cfg.DataDir, nil, thumbnail.Options{})
	t.Cleanup(svc.thumbs.Close)
	ctx := context.Background()
	largePNG := makeLargePNG(t)

	// 准备 2 份不同内容但视觉相似的资产。
	s1, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "sim_1.png", ContentLength: int64(len(largePNG)), Body: bytes.NewReader(largePNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "sim_2.png", ContentLength: int64(len(smallPNG)), Body: bytes.NewReader(smallPNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	seedPerceptualHashForAsset(t, svc, s1.AssetID, 0x1111000000000000, 0x2222000000000000)
	seedPerceptualHashForAsset(t, svc, s2.AssetID, 0x1111000000000001, 0x2222000000000001)

	simList, err := svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 20, MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil || simList.TotalGroups != 1 {
		t.Fatalf("初始相似分组异常: list=%+v err=%v", simList, err)
	}

	// 1) 忽略 (s1, s2) 后相似候选清零，有效忽略列表返回 1 条。
	if _, err := svc.CreateDuplicateIgnores(ctx, CreateDuplicateIgnoresRequest{
		Scope: store.DuplicateIgnoreScopeSimilar,
		Pairs: []DuplicateIgnorePairInput{{AssetIDA: s1.AssetID, AssetIDB: s2.AssetID}},
	}); err != nil {
		t.Fatalf("创建相似忽略失败: %v", err)
	}
	simList, err = svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 20, MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil || simList.TotalGroups != 0 {
		t.Fatalf("忽略 (s1,s2) 后相似组应为空: list=%+v err=%v", simList, err)
	}
	ignores, err := svc.ListDuplicateIgnores(ctx, DuplicateIgnoreListFilter{Scope: store.DuplicateIgnoreScopeSimilar})
	if err != nil || ignores.Total != 1 || len(ignores.Items) != 1 {
		t.Fatalf("有效忽略列表应含 1 条: %+v err=%v", ignores, err)
	}

	// 2) 新增第 3 份相似图 s3 -> 仍能与未忽略的 s1 成组（不把新图一起藏掉）。
	var s3Buf bytes.Buffer
	if err := png.Encode(&s3Buf, image.NewRGBA(image.Rect(0, 0, 6, 6))); err != nil {
		t.Fatal(err)
	}
	s3Bytes := s3Buf.Bytes()
	s3, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "sim_3.png", ContentLength: int64(len(s3Bytes)), Body: bytes.NewReader(s3Bytes),
	})
	if err != nil {
		t.Fatal(err)
	}
	seedPerceptualHashForAsset(t, svc, s3.AssetID, 0x1111000000000003, 0x2222000000000003)

	simList, err = svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 20, MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil || simList.TotalGroups != 1 || len(simList.Groups) != 1 {
		t.Fatalf("新增第 3 份相似图应被检出: list=%+v err=%v", simList, err)
	}
	foundS3 := false
	for _, it := range simList.Groups[0].Items {
		if it.AssetID == s3.AssetID {
			foundS3 = true
		}
	}
	if !foundS3 {
		t.Fatalf("相似组应包含新增资产 s3: %+v", simList.Groups[0].Items)
	}

	// 3) 对 s2 执行无损替换（递增 content_version 1 -> 2）-> 原忽略记录自动失效并从忽略列表退出。
	repRes, err := svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID:                s2.AssetID,
		ExpectedContentVersion: 1,
		Filename:               "sim_2_replaced.png",
		ContentLength:          int64(len(smallPNG)),
		Body:                   bytes.NewReader(smallPNG),
	})
	if err != nil || repRes.ContentVersion != 2 {
		t.Fatalf("无损替换 s2 失败: res=%+v err=%v", repRes, err)
	}
	ignores, err = svc.ListDuplicateIgnores(ctx, DuplicateIgnoreListFilter{Scope: store.DuplicateIgnoreScopeSimilar})
	if err != nil || ignores.Total != 0 || len(ignores.Items) != 0 {
		t.Fatalf("替换升 content_version 后忽略记录应自动失效: %+v err=%v", ignores, err)
	}
	// 刷新 s2 感知哈希后，(s1, s2) 重新成组（s1/s2/s3 同在组内）。
	seedPerceptualHashForAsset(t, svc, s2.AssetID, 0x1111000000000001, 0x2222000000000001)
	simList, err = svc.ListSimilarDuplicateGroups(ctx, SimilarDuplicateFilter{
		Limit: 20, MaxDhashDistance: 8, MaxPhashDistance: 10,
	})
	if err != nil || simList.TotalGroups != 1 || len(simList.Groups[0].Items) != 3 {
		t.Fatalf("忽略自动失效后 (s1,s2,s3) 应全部重新出现: list=%+v err=%v", simList, err)
	}
}

func TestDuplicateIgnoresValidation(t *testing.T) {
	svc, libID, _, pngBytes := uploadFixture(t)
	ctx := context.Background()
	a1, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "v1.png", ContentLength: int64(len(pngBytes)), Body: bytes.NewReader(pngBytes),
	})
	if err != nil {
		t.Fatal(err)
	}

	var failure *Failure
	if _, err := svc.CreateDuplicateIgnores(ctx, CreateDuplicateIgnoresRequest{Scope: "bad", AssetIDs: []string{a1.AssetID, "x"}}); !errors.As(err, &failure) || failure.Kind != InvalidMergeInput {
		t.Fatalf("非法 scope 应返回 InvalidMergeInput, got %v", err)
	}
	if _, err := svc.CreateDuplicateIgnores(ctx, CreateDuplicateIgnoresRequest{Scope: store.DuplicateIgnoreScopeExact, AssetIDs: []string{a1.AssetID}}); !errors.As(err, &failure) || failure.Kind != InvalidMergeInput {
		t.Fatalf("单资产 assetIds 应返回 InvalidMergeInput, got %v", err)
	}
	if _, err := svc.CreateDuplicateIgnores(ctx, CreateDuplicateIgnoresRequest{
		Scope: store.DuplicateIgnoreScopeExact,
		Pairs: []DuplicateIgnorePairInput{{AssetIDA: a1.AssetID, AssetIDB: "non-existent-id"}},
	}); !errors.As(err, &failure) || failure.Kind != AssetMissing {
		t.Fatalf("不存在资产应返回 AssetMissing, got %v", err)
	}
}
