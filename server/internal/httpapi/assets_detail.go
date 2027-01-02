// assets_detail.go：资产详情端点（GET /assets/{assetId}）。
//
// 详情 = 基础行 + 并行关联/统计/元数据查询 + 签名直链组装。
// 关联（标签/作者/角色）与统计（view_events 覆盖索引单次聚合、likes 单次聚合、
// favorites、cos_work/content_sha256/content_version 单行主键查询）全部相互独立，
// 经 errgroup 在只读连接池并发执行，将原 12 次串行 SQL 压减为 1 次主查询 + 1 轮并行查询。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"

	"golang.org/x/sync/errgroup"

	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// detailQueryConcurrency 限制单次资产详情并发读连接数，与只读连接池匹配。
const detailQueryConcurrency = 6

type assetRefs struct {
	tags        []gen.AssetDetailTag
	authors     []gen.AssetDetailAuthor
	charNames   []string
	charEntries []gen.AssetCharacterEntry
}

// provenanceMillis 关联行时间戳 → Unix 毫秒指针（ADR-0032 详情面读取）。
// 不可考哨兵归一为 nil（协议 null/缺省=不可考）：asset_authors.created_at
// 的 NULL（0016 存量行）、asset_tags.created_at 的 epoch（0004 既有哨兵，
// UnixMilli=0）。口径对齐 DOMAIN_RULES §10「≤0 = 缺省/不可考」——解析失败
// 同样不伪造，绝不落 1970 纪元字面量。
func provenanceMillis(ts sql.NullString) *int64 {
	if !ts.Valid {
		return nil
	}
	t := parseStoreTime(ts.String)
	if t.IsZero() {
		return nil
	}
	if ms := t.UnixMilli(); ms > 0 {
		return &ms
	}
	return nil
}

// assetStats 承载详情页的统计聚合值。
type assetStats struct {
	viewCount  int    // 浏览数（open 事件计数）
	playCount  int    // 播放数（play 事件计数）
	lastViewed string // 最近浏览时间（空串=从未浏览）
	seconds    int64  // 累计停留秒数
	likeCount  int64  // 点赞数
	likedToday int64  // 当日已赞（likes 表当日行存在性，1=已赞；与点赞端点 HasLikedOnDay 同口径）
	isFav      int64  // 收藏态（1=已收藏；消费侧转 bool）
}

func (s *Server) fetchAssetDetailData(ctx context.Context, assetID string) (assetRefs, assetStats, error) {
	rq := s.readQueries()
	day := store.FormatDay(s.now())

	var (
		tagRows    []db.ListAssetTagRefsRow
		authorRows []db.ListAssetAuthorRefsRow
		charRows   []db.ListAssetCharactersRow
		st         assetStats
	)

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(detailQueryConcurrency)

	g.Go(func() error {
		rows, err := rq.ListAssetTagRefs(gctx, assetID)
		if err != nil {
			return fmt.Errorf("查询资产标签: %w", err)
		}
		tagRows = rows
		return nil
	})
	g.Go(func() error {
		rows, err := rq.ListAssetAuthorRefs(gctx, assetID)
		if err != nil {
			return fmt.Errorf("查询资产作者: %w", err)
		}
		authorRows = rows
		return nil
	})
	g.Go(func() error {
		rows, err := rq.ListAssetCharacters(gctx, assetID)
		if err != nil {
			return fmt.Errorf("查询资产角色: %w", err)
		}
		charRows = rows
		return nil
	})
	// 单趟扫描 view_events 覆盖索引（0032 idx_view_events_recommend_cover）同时产出
	// viewCount / playCount / lastViewedAt / totalBrowseSeconds，取代原 3 次独立查询。
	g.Go(func() error {
		ev, err := rq.SummarizeAssetViewEvents(gctx, assetID)
		if err != nil {
			return fmt.Errorf("聚合资产事件: %w", err)
		}
		st.viewCount = int(ev.ViewCount)
		st.playCount = int(ev.PlayCount)
		st.lastViewed = ev.LastViewedAt
		st.seconds = ev.BrowseSeconds
		return nil
	})
	// 单趟扫描 likes 主键前缀同时产出累计点赞数与当日是否已赞，取代原 2 次独立查询。
	g.Go(func() error {
		lk, err := rq.SummarizeAssetLikes(gctx, db.SummarizeAssetLikesParams{
			Day:     day,
			AssetID: assetID,
		})
		if err != nil {
			return fmt.Errorf("统计点赞数: %w", err)
		}
		st.likeCount = lk.LikeCount
		st.likedToday = lk.LikedToday
		return nil
	})
	g.Go(func() error {
		v, err := rq.IsFavorite(gctx, assetID)
		if err != nil {
			return fmt.Errorf("查询收藏态: %w", err)
		}
		st.isFav = v
		return nil
	})

	if err := g.Wait(); err != nil {
		return assetRefs{}, assetStats{}, err
	}

	tags := make([]gen.AssetDetailTag, 0, len(tagRows))
	for _, t := range tagRows {
		fc := 0 // 关联文件数：标签池级统计属 /tags 端点职责，详情处无意义
		id, name := t.ID, t.Name
		scope := gen.TagScope(t.Scope)
		hidden := t.Hidden != 0
		var parentID *string
		if t.ParentID.Valid && t.ParentID.String != "" {
			pid := t.ParentID.String
			parentID = &pid
		}
		// Origin 恒透传（列 NOT NULL，含 legacy 哨兵=不可考，前端词表映射
		// 决定是否展示）；时间经 provenanceMillis 归一不可考哨兵。
		tags = append(tags, gen.AssetDetailTag{
			Id: &id, Name: &name, Scope: &scope, ParentId: parentID, Hidden: &hidden, FileCount: &fc,
			Origin:          ptr(t.Origin),
			CreatedAtMillis: provenanceMillis(sql.NullString{String: t.CreatedAt, Valid: true}),
		})
	}
	authors := make([]gen.AssetDetailAuthor, 0, len(authorRows))
	for _, a := range authorRows {
		fc := 0
		id, name := a.ID, a.DisplayName
		at := gen.AssetDetailAuthorType(a.Type)
		authors = append(authors, gen.AssetDetailAuthor{
			Id: &id, DisplayName: &name, Type: &at, FileCount: &fc,
			Origin:          ptr(a.Origin),
			CreatedAtMillis: provenanceMillis(a.CreatedAt),
		})
	}
	charNames := make([]string, 0, len(charRows))
	charEntries := make([]gen.AssetCharacterEntry, 0, len(charRows))
	seenChar := make(map[string]struct{}, len(charRows))
	for _, c := range charRows {
		if _, dup := seenChar[c.CharacterName]; !dup {
			seenChar[c.CharacterName] = struct{}{}
			charNames = append(charNames, c.CharacterName)
		}
		entry := gen.AssetCharacterEntry{CharacterName: c.CharacterName}
		if c.SourceName != "" {
			entry.SourceName = ptr(c.SourceName)
		}
		charEntries = append(charEntries, entry)
	}
	return assetRefs{
		tags:        tags,
		authors:     authors,
		charNames:   charNames,
		charEntries: charEntries,
	}, st, nil
}

// GetApiV1AssetsAssetId 资产详情：组装全部关联数据与签名直链。
func (s *Server) GetApiV1AssetsAssetId(w http.ResponseWriter, r *http.Request, assetID gen.AssetId) {
	s.touchForeground()
	row, err := s.readQueries().GetAssetWithLibrary(r.Context(), assetID.String())
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, codeNotFound, "资产不存在")
		return
	}
	if err != nil {
		s.logger.Error("查询资产失败", "err", err)
		writeErr(w, http.StatusInternalServerError, codeInternal, "内部错误")
		return
	}
	ctx := r.Context()

	refs, st, err := s.fetchAssetDetailData(ctx, row.AssetID)
	if err != nil {
		s.internalErr(w, "查询资产详情关联数据", err)
		return
	}

	// 签名直链（exp 默认 6h；orig 永不发转码副本，thumb 用大图档）。
	// gen.AssetDetail 是 allOf 展平后的单层结构，先把 Summary 基础字段
	// 复制过来再补扩展字段。
	base := buildSummary(s, row.AssetID, row.FileName, row.MediaType, row.SizeBytes,
		row.Mtime, row.CreatedAt, row.Source, st.isFav > 0, st.likeCount, nil, nil)
	detail := gen.AssetDetail{
		// AssetSummary 基础字段（allOf 展开）
		AddedAt:      base.AddedAt,
		FileName:     base.FileName,
		Id:           base.Id,
		IsFavorite:   base.IsFavorite,
		LikeCount:    base.LikeCount,
		LikedToday:   ptr(st.likedToday > 0),
		MediaType:    base.MediaType,
		ModifiedAt:   base.ModifiedAt,
		SizeBytes:    base.SizeBytes,
		Source:       base.Source,
		SourceOrigin: sourceOriginPtr(row.SourceOrigin),
		// AssetDetail 扩展字段
		LibraryId:          ptr(row.LibraryID),
		Authors:            &refs.authors,
		Characters:         &refs.charNames,
		CharacterEntries:   &refs.charEntries,
		Tags:               &refs.tags,
		Directory:          ptr(dirOf(row.RelPath)),
		RelPath:            ptr(row.RelPath),
		ViewCount:          ptr(st.viewCount),
		PlayCount:          ptr(st.playCount),
		TotalBrowseSeconds: ptr(int(st.seconds)),
	}
	// cosWork（AssetSummary 继承字段）：由 GetAssetWithLibrary 直接投影，免二次查库。
	if row.CosWork.Valid && row.CosWork.String != "" {
		w := row.CosWork.String
		detail.CosWork = &w
	}
	s.fillAssetDetailMedia(row, st, &detail)
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) fillAssetDetailMedia(row db.GetAssetWithLibraryRow, st assetStats, detail *gen.AssetDetail) {
	// 外挂字幕（2026-11-28 协议新增）：仅视频资产、且「5  字幕」目录存在匹配
	// 文件时返回；零字幕保持字段缺省（协议 null = 无外挂字幕，客户端内嵌轨行为
	// 不变）。目录约定与选轨规则见 internal/subtitle 与 GET /media/sub/{assetId}。
	if row.MediaType == scanner.MediaTypeVideo {
		if subs := s.assetSubtitles(row); len(subs) > 0 {
			detail.Subtitles = &subs
		}
	}
	if row.ContentSha256.Valid && row.ContentSha256.String != "" {
		detail.ContentSha256 = ptr(row.ContentSha256.String)
	}
	if row.ContentVersion > 0 {
		detail.ContentVersion = ptr(row.ContentVersion)
	}
	var contentVersion int64
	if detail.ContentVersion != nil {
		contentVersion = *detail.ContentVersion
	}
	orig := s.origURL(row.AssetID, contentVersion)
	detail.OrigUrl = &orig
	version := s.thumbs.RepresentationVersion(row.SizeBytes, row.Mtime)
	thumb := s.thumbURL(row.AssetID, version)
	detail.ThumbUrl = &thumb
	if row.DurationMs.Valid {
		detail.DurationMs = ptr(row.DurationMs.Int64)
	}
	if row.Width.Valid {
		detail.Width = ptr(int(row.Width.Int64))
	}
	if row.Height.Valid {
		detail.Height = ptr(int(row.Height.Int64))
	}
	if row.LastPositionSeconds.Valid {
		detail.LastPositionSeconds = ptr(row.LastPositionSeconds.Float64)
	}
	if row.VideoCodec.Valid {
		detail.VideoCodec = ptr(row.VideoCodec.String)
	}
	if row.AudioCodec.Valid {
		detail.AudioCodec = ptr(row.AudioCodec.String)
	}
	if st.lastViewed != "" {
		if t := parseStoreTime(st.lastViewed); !t.IsZero() {
			ms := t.UnixMilli()
			detail.LastViewedAt = &ms
		}
	}
}
