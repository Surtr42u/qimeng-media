package mediawrite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/subtitle"
)

func createExtraLibrary(t *testing.T, svc *Service, name, kind string) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if _, err := svc.q.CreateLibrary(context.Background(), db.CreateLibraryParams{
		ID: id, Name: name, RootPath: dir, Kind: kind,
		CreatedAt: store.FormatTimestamp(time.Now()),
	}); err != nil {
		t.Fatalf("创建测试库 %s(%s) 失败: %v", name, kind, err)
	}
	return id, dir
}

func TestListDuplicateGroupsAndCrossKindFlag(t *testing.T) {
	svc, normalLib, _, body := uploadFixture(t)
	ctx := context.Background()
	cosLib, _ := createExtraLibrary(t, svc, "coslib", "cos")

	a1, err := svc.Direct(ctx, DirectUpload{
		LibraryID: normalLib, Filename: "n1.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Direct(ctx, DirectUpload{
		LibraryID: cosLib, Directory: "CoserA/Work1", Filename: "c1.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1) 1 条 normal + 1 条 cos：crossKind=true 且 mergeable=false（仅只读提示）。
	list1, err := svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListDuplicateGroups 失败: %v", err)
	}
	if list1.TotalGroups != 1 || len(list1.Groups) != 1 {
		t.Fatalf("重复组数异常: %+v", list1)
	}
	g := list1.Groups[0]
	if !g.CrossKind || g.Mergeable || len(g.Items) != 2 {
		t.Fatalf("跨 kind 组标记异常: crossKind=%v mergeable=%v items=%d", g.CrossKind, g.Mergeable, len(g.Items))
	}

	// 2) 再加 1 条 normal 副本：同 normal 有 2 条，变为 crossKind=true 且 mergeable=true。
	_, err = svc.Direct(ctx, DirectUpload{
		LibraryID: normalLib, Filename: "n2.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	list2, err := svc.ListDuplicateGroups(ctx, DuplicateGroupFilter{Kind: "normal", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if list2.TotalGroups != 1 || !list2.Groups[0].Mergeable || !list2.Groups[0].CrossKind || len(list2.Groups[0].Items) != 3 {
		t.Fatalf("新增同 kind 副本后分组标记异常: %+v", list2.Groups[0])
	}
	if list2.Groups[0].ContentSHA256 != sha256Hex(body) || list2.Groups[0].Items[0].AssetID != a1.AssetID {
		t.Fatalf("分组哈希或首条资产异常: %+v", list2.Groups[0])
	}
}

func TestMergeDuplicatesFullConservationAndViewEvents(t *testing.T) {
	svc, libID, root, body := uploadFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 10, 12, 0, 0, 0, time.UTC)

	keep, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Directory: "keepdir", Filename: "keep_work.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	dup, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Directory: "dupdir", Filename: "dup_work.png",
		ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 准备关联与事件数据：
	// - 标签：keep 有 tagA，dup 有 tagA(重复) + tagB(新增)
	// - 作者：dup 有常规作者「画师乙」（检验作者 TXT 同步给 keep 并清掉 dup 孤立行）
	// - 角色/点赞/收藏(dup 早于 keep)/时间轴标签(同点同名为重复，另有一条独有)/daily_shown(同日求和)/last_position_seconds(取大)
	// - view_events：同会话同日 open 碰撞（带 portable_event_identity 外键！）+ 非碰撞 open + dwell + day IS NULL 历史事件
	tagA, _ := svc.q.CreateTag(ctx, db.CreateTagParams{ID: uuid.NewString(), Name: "TagA", CreatedAt: store.FormatTimestamp(now)})
	tagB, _ := svc.q.CreateTag(ctx, db.CreateTagParams{ID: uuid.NewString(), Name: "TagB", CreatedAt: store.FormatTimestamp(now)})
	_ = svc.q.AddAssetTag(ctx, db.AddAssetTagParams{AssetID: keep.AssetID, TagID: tagA.ID, CreatedAt: store.FormatTimestamp(now), Origin: "client"})
	_ = svc.q.AddAssetTag(ctx, db.AddAssetTagParams{AssetID: dup.AssetID, TagID: tagA.ID, CreatedAt: store.FormatTimestamp(now), Origin: "client"})
	_ = svc.q.AddAssetTag(ctx, db.AddAssetTagParams{AssetID: dup.AssetID, TagID: tagB.ID, CreatedAt: store.FormatTimestamp(now), Origin: "client"})

	tx, err := svc.conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&authorattach.Service{}).Apply(ctx, svc.q.WithTx(tx), now, authorattach.AttachRequest{
		AssetID: dup.AssetID, FinalName: "dup_work.png", AuthorName: "画师乙",
	}); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	_, _ = svc.conn.ExecContext(ctx, `INSERT INTO asset_characters (asset_id, character_name, origin) VALUES (?, '天使', 'scanner')`, dup.AssetID)
	_, _ = svc.conn.ExecContext(ctx, `INSERT INTO likes (asset_id, day, created_at) VALUES (?, '2026-08-09', ?), (?, '2026-08-10', ?)`,
		keep.AssetID, store.FormatTimestamp(now), dup.AssetID, store.FormatTimestamp(now))
	earlyFav := store.FormatTimestamp(now.Add(-48 * time.Hour))
	lateFav := store.FormatTimestamp(now)
	_, _ = svc.conn.ExecContext(ctx, `INSERT INTO favorites (asset_id, created_at) VALUES (?, ?), (?, ?)`,
		keep.AssetID, lateFav, dup.AssetID, earlyFav)
	_, _ = svc.conn.ExecContext(ctx, `INSERT INTO timeline_tags (id, asset_id, time_millis, name, color, created_at) VALUES (?, ?, 5000, '高光', '', ?), (?, ?, 5000, '高光', '', ?), (?, ?, 12000, '结尾', '', ?)`,
		uuid.NewString(), keep.AssetID, lateFav, uuid.NewString(), dup.AssetID, lateFav, uuid.NewString(), dup.AssetID, lateFav)
	_, _ = svc.conn.ExecContext(ctx, `INSERT INTO daily_shown (asset_id, day, count) VALUES (?, '2026-08-10', 3), (?, '2026-08-10', 4)`,
		keep.AssetID, dup.AssetID)
	_, _ = svc.conn.ExecContext(ctx, `UPDATE assets SET last_position_seconds = 12.5 WHERE asset_id = ?`, keep.AssetID)
	_, _ = svc.conn.ExecContext(ctx, `UPDATE assets SET last_position_seconds = 45.0 WHERE asset_id = ?`, dup.AssetID)

	dayStr := store.FormatDay(now)
	tsStr := store.FormatTimestamp(now)
	// client_event_id 为 NULL 会经 0019 触发器自动插入 portable_event_identity 行，精准验证 FK 无误。
	_, err = svc.conn.ExecContext(ctx, `
INSERT INTO view_events (asset_id, kind, started_at, seconds, session_id, client_event_id, day) VALUES
(?, 'open',  ?, NULL, 'sess-collide', NULL, ?),
(?, 'open',  ?, NULL, 'sess-collide', NULL, ?),
(?, 'open',  ?, NULL, 'sess-unique',  NULL, ?),
(?, 'dwell', ?, 30,   'sess-collide', NULL, ?),
(?, 'open',  ?, NULL, 'sess-legacy',  NULL, NULL)`,
		keep.AssetID, tsStr, dayStr,
		dup.AssetID, tsStr, dayStr, // 与 keep 同会话同日碰撞，应折叠
		dup.AssetID, tsStr, dayStr, // 独立会话，应保留迁移
		dup.AssetID, tsStr, dayStr, // dwell 必保留累加
		dup.AssetID, tsStr, // day IS NULL 历史事件必保留
	)
	if err != nil {
		t.Fatalf("预置 view_events 失败: %v", err)
	}

	// 外挂字幕：zh.ass 正常迁移到 keepdir/keep_work.zh.ass；en.srt 冲突保留并记 warnings。
	dupSubDir, _ := subtitle.Dir(root, filepath.Join(root, "dupdir", "dup_work.png"))
	keepSubDir, _ := subtitle.Dir(root, filepath.Join(root, "keepdir", "keep_work.png"))
	_ = os.MkdirAll(dupSubDir, 0o755)
	_ = os.MkdirAll(keepSubDir, 0o755)
	_ = os.WriteFile(filepath.Join(dupSubDir, "dup_work.zh.ass"), []byte("zh-from-dup"), 0o644)
	_ = os.WriteFile(filepath.Join(dupSubDir, "dup_work.en.srt"), []byte("en-from-dup"), 0o644)
	_ = os.WriteFile(filepath.Join(keepSubDir, "keep_work.en.srt"), []byte("en-on-keep"), 0o644)

	res, err := svc.MergeDuplicates(ctx, MergeDuplicatesRequest{
		KeepAssetID:    keep.AssetID,
		MergeAssetIDs:  []string{dup.AssetID},
		IdempotencyKey: "merge-key-1",
	})
	if err != nil {
		t.Fatalf("MergeDuplicates 失败: %v", err)
	}
	if res.Replayed || res.KeepAssetID != keep.AssetID || len(res.MergedAssetIDs) != 1 || len(res.TrashedItems) != 1 {
		t.Fatalf("合并回执异常: %+v", res)
	}
	if len(res.MigratedSubtitles) != 1 || res.MigratedSubtitles[0] != "keep_work.zh.ass" {
		t.Fatalf("字幕迁移结果异常: %+v", res.MigratedSubtitles)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "keep_work.en.srt") {
		t.Fatalf("字幕冲突告警缺失: %+v", res.Warnings)
	}

	// 验证副本已删除并安然落入回收站，file_intents 空表。
	if _, err := svc.q.GetAsset(ctx, dup.AssetID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("副本 DB 行应已删除: err=%v", err)
	}
	if entries, err := svc.ListTrash(); err != nil || len(entries) != 1 || entries[0].ID != res.TrashedItems[0].TrashID {
		t.Fatalf("副本未入回收站: entries=%+v err=%v", entries, err)
	}
	if cnt, err := store.CountFileIntents(ctx, svc.conn); err != nil || cnt != 0 {
		t.Fatalf("合并后 file_intents 应为空表: cnt=%d err=%v", cnt, err)
	}

	// 验证全部关联与统计守恒：
	var tagCnt, likeCnt, tlCnt, shownCnt int
	var favAt string
	var pos float64
	_ = svc.conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM asset_tags WHERE asset_id = ?`, keep.AssetID).Scan(&tagCnt)
	_ = svc.conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM likes WHERE asset_id = ?`, keep.AssetID).Scan(&likeCnt)
	_ = svc.conn.QueryRowContext(ctx, `SELECT created_at FROM favorites WHERE asset_id = ?`, keep.AssetID).Scan(&favAt)
	_ = svc.conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM timeline_tags WHERE asset_id = ?`, keep.AssetID).Scan(&tlCnt)
	_ = svc.conn.QueryRowContext(ctx, `SELECT count FROM daily_shown WHERE asset_id = ? AND day = '2026-08-10'`, keep.AssetID).Scan(&shownCnt)
	_ = svc.conn.QueryRowContext(ctx, `SELECT last_position_seconds FROM assets WHERE asset_id = ?`, keep.AssetID).Scan(&pos)
	if tagCnt != 2 || likeCnt != 2 || favAt != earlyFav || tlCnt != 2 || shownCnt != 7 || pos != 45.0 {
		t.Fatalf("关联守恒断言失败: tag=%d like=%d fav=%s tl=%d shown=%d pos=%v", tagCnt, likeCnt, favAt, tlCnt, shownCnt, pos)
	}

	// 验证重算后的 asset_daily_stats：3 次非重复 open（1 keep + 1 unique + 1 legacy），30s dwell。
	var views, browseSec int64
	if err := svc.conn.QueryRowContext(ctx, `SELECT view_count, browse_seconds FROM asset_daily_stats WHERE asset_id = ? AND day = ?`, keep.AssetID, dayStr).Scan(&views, &browseSec); err != nil {
		t.Fatalf("查询重算日统计失败: %v", err)
	}
	if views != 3 || browseSec != 30 {
		t.Fatalf("重算日统计不符: views=%d browseSec=%d, want views=3 browseSec=30", views, browseSec)
	}

	// 验证作者 TXT 作品行已同步为 keep_work.png 且清掉了孤立 dup_work.png。
	sources, err := authorattach.LoadSources(ctx, svc.q)
	if err != nil {
		t.Fatal(err)
	}
	var allTXT strings.Builder
	for _, s := range sources {
		allTXT.WriteString(s.Content)
	}
	if !strings.Contains(allTXT.String(), "keep_work.png") || strings.Contains(allTXT.String(), "dup_work.png") {
		t.Fatalf("作者 TXT 作品行同步异常: %s", allTXT.String())
	}

	// 验证幂等重放与参数冲突。
	replayed, err := svc.MergeDuplicates(ctx, MergeDuplicatesRequest{
		KeepAssetID:    keep.AssetID,
		MergeAssetIDs:  []string{dup.AssetID},
		IdempotencyKey: "merge-key-1",
	})
	if err != nil || !replayed.Replayed || replayed.MergeID != res.MergeID {
		t.Fatalf("幂等重放异常: %+v err=%v", replayed, err)
	}
	_, err = svc.MergeDuplicates(ctx, MergeDuplicatesRequest{
		KeepAssetID:    dup.AssetID,
		MergeAssetIDs:  []string{keep.AssetID},
		IdempotencyKey: "merge-key-1",
	})
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != IdempotencyConflict {
		t.Fatalf("幂等参数冲突应返回 IdempotencyConflict, got %v", err)
	}
}

func TestMergeDuplicatesRejectsCrossKindAndHashMismatch(t *testing.T) {
	svc, normalLib, _, body := uploadFixture(t)
	ctx := context.Background()
	cosLib, _ := createExtraLibrary(t, svc, "coslib", "cos")

	n1, err := svc.Direct(ctx, DirectUpload{
		LibraryID: normalLib, Filename: "n1.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	c1, err := svc.Direct(ctx, DirectUpload{
		LibraryID: cosLib, Directory: "CoserB/Set1", Filename: "c1.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	otherBody := makeLargePNG(t)
	nOther, err := svc.Direct(ctx, DirectUpload{
		LibraryID: normalLib, Filename: "diff.png", ContentLength: int64(len(otherBody)), Body: bytes.NewReader(otherBody),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1) 跨 normal/cos 合并必须拒绝 409 CROSS_LIBRARY_KIND_MERGE_FORBIDDEN。
	_, err = svc.MergeDuplicates(ctx, MergeDuplicatesRequest{KeepAssetID: n1.AssetID, MergeAssetIDs: []string{c1.AssetID}})
	var failure *Failure
	if !errors.As(err, &failure) || failure.Kind != CrossLibraryKindMergeForbidden {
		t.Fatalf("跨 kind 合并应返回 CrossLibraryKindMergeForbidden, got %v", err)
	}

	// 2) 不同哈希资产合并必须拒绝 409 CONTENT_HASH_MISMATCH。
	_, err = svc.MergeDuplicates(ctx, MergeDuplicatesRequest{KeepAssetID: n1.AssetID, MergeAssetIDs: []string{nOther.AssetID}})
	if !errors.As(err, &failure) || failure.Kind != ContentHashMismatch {
		t.Fatalf("不同哈希合并应返回 ContentHashMismatch, got %v", err)
	}

	// 3) 合并自身拒绝 InvalidMergeInput。
	_, err = svc.MergeDuplicates(ctx, MergeDuplicatesRequest{KeepAssetID: n1.AssetID, MergeAssetIDs: []string{n1.AssetID}})
	if !errors.As(err, &failure) || failure.Kind != InvalidMergeInput {
		t.Fatalf("合并自身应返回 InvalidMergeInput, got %v", err)
	}
}

func TestRecoverReplaceAndDedupMergeIntents(t *testing.T) {
	svc, libID, root, origPNG := uploadFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 12, 9, 0, 0, 0, time.UTC)

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "crash.png", ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 模拟 Replace 窗口 B 崩溃：旧原件已移入回收站、新文件已转正至 crash_new.png、DB 仍停留在 crash.png(v1)。
	trashFile, metaFile, err := filing.TrashPathFor(svc.cfg.DataDir, "crash.png", now, asset.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(trashFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "crash.png"), trashFile); err != nil {
		t.Fatal(err)
	}
	if err := writeTrashMeta(metaFile, filing.TrashMeta{
		AssetID: asset.AssetID, LibraryID: libID, OriginalPath: "crash.png", MediaType: "image", DeletedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	trashID := filepath.Base(filepath.Dir(filepath.Dir(trashFile))) + "_" + asset.AssetID
	newPNG := makeLargePNG(t)
	if err := os.WriteFile(filepath.Join(root, "crash_new.png"), newPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	payloadBytes, _ := json.Marshal(replaceIntentPayload{
		PreviousTrashID: trashID, NewSHA256: sha256Hex(newPNG), ExpectedVersion: 1,
	})
	intent := svc.newIntent(store.FileIntentReplace, libID, asset.AssetID, "crash.png", "crash_new.png", "", string(payloadBytes))
	if err := store.CreateFileIntent(ctx, svc.conn, intent); err != nil {
		t.Fatal(err)
	}

	rep, err := svc.RecoverFileIntents(ctx)
	if err != nil || rep.RolledBack != 1 {
		t.Fatalf("Replace 崩溃恢复应回滚还原旧原件: rep=%+v err=%v", rep, err)
	}
	gotDisk, err := os.ReadFile(filepath.Join(root, "crash.png"))
	if err != nil || !bytes.Equal(gotDisk, origPNG) {
		t.Fatalf("崩溃恢复未还原旧原件: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "crash_new.png")); !os.IsNotExist(err) {
		t.Fatalf("崩溃恢复应移除未提交新文件: err=%v", err)
	}
	if cnt, err := store.CountFileIntents(ctx, svc.conn); err != nil || cnt != 0 {
		t.Fatalf("恢复后 file_intents 应为空: cnt=%d err=%v", cnt, err)
	}
}

func TestRestoreTrashAfterReplaceAssignsNewAssetID(t *testing.T) {
	svc, libID, _, origPNG := uploadFixture(t)
	ctx := context.Background()

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "photo.png", ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatal(err)
	}
	newPNG := makeLargePNG(t)
	repRes, err := svc.ReplaceAssetContent(ctx, ReplaceAssetRequest{
		AssetID: asset.AssetID, ExpectedContentVersion: 1, ContentLength: int64(len(newPNG)), Body: bytes.NewReader(newPNG),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 恢复替换产生的旧版本回收站条目：不应撞 assets.asset_id 主键报 500，而应以独立新 ID 恢复副本。
	if err := svc.RestoreTrash(ctx, repRes.PreviousTrashID); err != nil {
		t.Fatalf("恢复替换旧版本失败: %v", err)
	}
	if entries, err := svc.ListTrash(); err != nil || len(entries) != 0 {
		t.Fatalf("恢复后回收站应清空: entries=%d err=%v", len(entries), err)
	}
	assets, err := svc.q.ListAssetsByLibrary(ctx, libID)
	if err != nil || len(assets) != 2 {
		t.Fatalf("恢复旧版本后应保留现役资产并新增 1 条独立副本: got %d err=%v", len(assets), err)
	}
}

// TestRecoverSameHashReplaceWindowA 验证 #99 P1 #1：
// 同内容哈希替换在窗口 A（旧原件已入回收站、staging 未转正、DB 仍是 v1）崩溃时，
// 绝不能因旧资产 content_sha256 == NewSHA256 而误判已提交，必须从回收站还原旧原件并清理暂存与意图。
func TestRecoverSameHashReplaceWindowA(t *testing.T) {
	svc, libID, root, origPNG := uploadFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 13, 10, 0, 0, 0, time.UTC)

	asset, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "samehash.png", ContentLength: int64(len(origPNG)), Body: bytes.NewReader(origPNG),
	})
	if err != nil {
		t.Fatal(err)
	}

	trashFile, metaFile, err := filing.TrashPathFor(svc.cfg.DataDir, "samehash.png", now, asset.AssetID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(trashFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "samehash.png"), trashFile); err != nil {
		t.Fatal(err)
	}
	if err := writeTrashMeta(metaFile, filing.TrashMeta{
		AssetID: asset.AssetID, LibraryID: libID, OriginalPath: "samehash.png", MediaType: "image", DeletedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	trashID := filepath.Base(filepath.Dir(filepath.Dir(trashFile))) + "_" + asset.AssetID
	stagingName := UploadTmpPrefix + "window-a.tmp"
	if err := os.WriteFile(filepath.Join(root, stagingName), origPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	// NewSHA256 与旧原件完全一致，ExpectedVersion=1 而 DB content_version 仍为 1。
	payloadBytes, _ := json.Marshal(replaceIntentPayload{
		PreviousTrashID: trashID, NewSHA256: sha256Hex(origPNG), ExpectedVersion: 1,
	})
	intent := svc.newIntent(store.FileIntentReplace, libID, asset.AssetID, "samehash.png", "samehash.png", stagingName, string(payloadBytes))
	if err := store.CreateFileIntent(ctx, svc.conn, intent); err != nil {
		t.Fatal(err)
	}

	rep, err := svc.RecoverFileIntents(ctx)
	if err != nil || rep.RolledBack != 1 {
		t.Fatalf("同指纹替换窗口 A 恢复应回滚旧原件而非误判已提交: rep=%+v err=%v", rep, err)
	}
	gotDisk, err := os.ReadFile(filepath.Join(root, "samehash.png"))
	if err != nil || !bytes.Equal(gotDisk, origPNG) {
		t.Fatalf("窗口 A 恢复后旧原件未还原到原位: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, stagingName)); !os.IsNotExist(err) {
		t.Fatalf("窗口 A 恢复后暂存文件未清理: err=%v", err)
	}
	if cnt, err := store.CountFileIntents(ctx, svc.conn); err != nil || cnt != 0 {
		t.Fatalf("恢复后 file_intents 应为空: cnt=%d err=%v", cnt, err)
	}
}

// TestMergeDuplicatesConcurrentIdempotencyFallback 验证 #99 P2 #3：
// 当并发同幂等键重试落入锁前 loadAndValidateMergeMetas 时，副本已被前序请求删除（AssetMissing），
// 补查 tryReplayMerge 后应准确重放 200 replayed=true（参数冲突返 409 IdempotencyConflict），绝不误返 404。
func TestMergeDuplicatesConcurrentIdempotencyFallback(t *testing.T) {
	svc, libID, _, body := uploadFixture(t)
	ctx := context.Background()

	keep, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "k.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}
	dup, err := svc.Direct(ctx, DirectUpload{
		LibraryID: libID, Filename: "d.png", ContentLength: int64(len(body)), Body: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatal(err)
	}

	const key = "concurrent-merge-idem"
	first, err := svc.MergeDuplicates(ctx, MergeDuplicatesRequest{
		KeepAssetID: keep.AssetID, MergeAssetIDs: []string{dup.AssetID}, IdempotencyKey: key,
	})
	if err != nil {
		t.Fatalf("首次合并失败: %v", err)
	}

	// 验证即使绕过首次预查直接走到 loadAndValidateMergeMetas（dup 已被删），锁前/锁内兜底均不会返 AssetMissing。
	if _, _, lerr := svc.loadAndValidateMergeMetas(ctx, keep.AssetID, []string{dup.AssetID}); lerr == nil {
		t.Fatalf("前置条件：dup 应已被删除")
	}
	// 并发两路同时重试同一幂等键，均应稳定返回 Replayed=true 且绝不报 404。
	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			res, rerr := svc.MergeDuplicates(ctx, MergeDuplicatesRequest{
				KeepAssetID: keep.AssetID, MergeAssetIDs: []string{dup.AssetID}, IdempotencyKey: key,
			})
			if rerr != nil {
				errCh <- rerr
				return
			}
			if !res.Replayed || res.MergeID != first.MergeID {
				errCh <- errors.New("并发重试未正确重放既有合并回执")
				return
			}
			errCh <- nil
		}()
	}
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("并发幂等重试失败: %v", err)
		}
	}
}
