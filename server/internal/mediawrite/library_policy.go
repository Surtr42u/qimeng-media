// library_policy.go：库级媒体类型白名单解析、规范化与魔数门禁（Phase 5 D-18）。
//
// libraries.allowed_media_types 存空串表示不限制；非空存规范化 JSON 字符串数组
// （兼容逗号分隔手工/旧配置读回）。写入前按文件头魔数强制校验，拦截时返回
// LibraryMediaTypeDisallowedError 并附带当前已启用且允许该类型的候选目标库列表。
package mediawrite

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/store/db"
)

// canonicalMediaCategories 固定输出顺序，保证序列化结果与测试断言确定性。
var canonicalMediaCategories = []string{
	filing.MediaCategoryImage,
	filing.MediaCategoryAnimatedImage,
	filing.MediaCategoryVideo,
}

// SuggestedLibrary 描述库级白名单拒绝时建议的可接收目标库摘要。
type SuggestedLibrary struct {
	ID                string
	Name              string
	Kind              string
	AllowedMediaTypes []string
}

// LibraryMediaTypeDisallowedError 表示文件头嗅探到的媒体大类不在目标库白名单内。
type LibraryMediaTypeDisallowedError struct {
	LibraryID          string
	DetectedMediaType  string
	AllowedMediaTypes  []string
	SuggestedLibraries []SuggestedLibrary
}

func (e *LibraryMediaTypeDisallowedError) Error() string {
	return fmt.Sprintf("目标库 %s 不允许写入 %s（允许：%s）",
		e.LibraryID, e.DetectedMediaType, strings.Join(e.AllowedMediaTypes, ","))
}

// ParseAllowedMediaTypes 解析库表 allowed_media_types 列文本为去重规范切片；
// 空串表示不限制（返回 nil）。同时兼容 JSON 数组与逗号分隔文本。
func ParseAllowedMediaTypes(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var items []string
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
			return nil
		}
	} else {
		items = strings.Split(trimmed, ",")
	}
	normalized, _, err := NormalizeAllowedMediaTypes(items)
	if err != nil || len(normalized) == 0 {
		return nil
	}
	return normalized
}

// NormalizeAllowedMediaTypes 校验并规范化媒体类型白名单：
//   - 仅接受 image / animated_image / video；
//   - 去重并按 canonicalMediaCategories 顺序排列；
//   - 空列表对应落库空串（不限制），非空列表序列化为紧凑 JSON 数组。
func NormalizeAllowedMediaTypes(raw []string) ([]string, string, error) {
	if len(raw) == 0 {
		return []string{}, "", nil
	}
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		v := strings.TrimSpace(item)
		switch v {
		case filing.MediaCategoryImage, filing.MediaCategoryAnimatedImage, filing.MediaCategoryVideo:
			seen[v] = true
		default:
			return nil, "", fail(InvalidAllowedMediaTypes, fmt.Sprintf("不支持的媒体类型 %q", item), nil)
		}
	}
	out := make([]string, 0, len(seen))
	for _, cat := range canonicalMediaCategories {
		if seen[cat] {
			out = append(out, cat)
		}
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, "", fail(InternalFailure, "序列化允许媒体类型白名单", err)
	}
	return out, string(encoded), nil
}

// allowsMediaCategory 判断规范白名单是否允许给定媒体大类（空白名单 = 不限制）。
func allowsMediaCategory(allowed []string, category string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, item := range allowed {
		if item == category {
			return true
		}
	}
	return false
}

// checkLibraryAllowedMediaType 校验魔数嗅探结果是否符合目标库白名单；不符时查全量启用库
// 装配建议列表（同 kind 优先，其次按名称升序），供前端/AI 一键切库重试。
func (s *Service) checkLibraryAllowedMediaType(ctx context.Context, lib db.Library, detectedCategory string) error {
	allowed := ParseAllowedMediaTypes(lib.AllowedMediaTypes)
	if allowsMediaCategory(allowed, detectedCategory) {
		return nil
	}
	suggested := s.suggestLibrariesForCategory(ctx, lib, detectedCategory)
	return &LibraryMediaTypeDisallowedError{
		LibraryID:          lib.ID,
		DetectedMediaType:  detectedCategory,
		AllowedMediaTypes:  allowed,
		SuggestedLibraries: suggested,
	}
}

// precheckSessionAllowedExtension 在分片上传创建会话阶段做扩展名前置拦截：
// `.webp` 可能是静图或动图，仅在两者均被禁时前置拒绝（最终仍在 complete 时按魔数终检）；
// 其余扩展名大类唯一，命中禁令即早拒，避免浪费网络上传全量分片。
func (s *Service) precheckSessionAllowedExtension(ctx context.Context, lib db.Library, fileName, extMediaType string) error {
	allowed := ParseAllowedMediaTypes(lib.AllowedMediaTypes)
	if len(allowed) == 0 {
		return nil
	}
	if strings.EqualFold(path.Ext(fileName), ".webp") {
		if allowsMediaCategory(allowed, filing.MediaCategoryImage) || allowsMediaCategory(allowed, filing.MediaCategoryAnimatedImage) {
			return nil
		}
		return s.checkLibraryAllowedMediaType(ctx, lib, filing.MediaCategoryImage)
	}
	return s.checkLibraryAllowedMediaType(ctx, lib, extMediaType)
}

func (s *Service) suggestLibrariesForCategory(ctx context.Context, rejected db.Library, category string) []SuggestedLibrary {
	libs, err := s.q.ListLibraries(ctx)
	if err != nil {
		s.logger.Warn("查询建议目标库列表失败（降级为空建议）", "err", err, "libraryId", rejected.ID)
		return nil
	}
	out := make([]SuggestedLibrary, 0, len(libs))
	for _, l := range libs {
		if l.ID == rejected.ID || l.Enabled != 1 {
			continue
		}
		allowed := ParseAllowedMediaTypes(l.AllowedMediaTypes)
		if !allowsMediaCategory(allowed, category) {
			continue
		}
		out = append(out, SuggestedLibrary{
			ID:                l.ID,
			Name:              l.Name,
			Kind:              l.Kind,
			AllowedMediaTypes: allowed,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		sameI := out[i].Kind == rejected.Kind
		sameJ := out[j].Kind == rejected.Kind
		if sameI != sameJ {
			return sameI
		}
		return out[i].Name < out[j].Name
	})
	return out
}
