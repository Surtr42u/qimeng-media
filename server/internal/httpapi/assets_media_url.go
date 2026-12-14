// assets_media_url.go：媒体直链/缩略图 URL 与 sqlc 标量抹平小助手。
// 从 assets.go 按职责拆出：签名 URL 生成与库内标量→协议字段的转换
// 被列表/详情/推荐/统计多端点共用，与「GET /assets handler」无绑定。
package httpapi

import (
	"database/sql"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"qimeng-media/server/internal/auth"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/thumbnail"
)

// mediaURLExpiry 计算签名直链 exp 的窗口对齐上界（ADR-0027）。
//
// exp = 下一个窗口上界 + ttl，窗长与直链有效期同值（一个旋钮，URL 每日至多
// 轮换 4 次）：
//   - 同一窗口内（对齐 Unix 纪元整点）所有响应生成相同 exp → URL 字符串
//     逐字节恒定，浏览器 HTTP 缓存与 ETag/304 终于能命中。旧实现
//     exp=now+TTL 逐响应轮换，同资产同尺寸的 URL 每次响应都不同，击穿全部
//     HTTP 缓存（Web 端零补偿全量重下；Android 端被迫自建剥签名键栈）。
//   - 有效期恒 ∈ (ttl, 2*ttl]：最短仍是一个完整 ttl，绝不出现"取到即近
//     过期"的 URL（纯取窗口上界不叠加 ttl 的备选方案会在窗口尾产出几分钟
//     内过期的 URL，已否决，见 ADR-0027）。
//   - 纯函数（只依赖 now 与 ttl）：进程重启/并发请求结果确定，无需状态。
//
// ttl 必须传实际生效的直链有效期（Server.ttl，配置 token_ttl，缺省
// DefaultTokenTTL）而不是硬编码 DefaultTokenTTL——窗口必须跟随配置值，
// 否则配置长 TTL 时签出的 URL 会在 TTL 内提前过期，违反上界不变量。
// time.Truncate 按绝对时间（Unix 纪元零点）对齐，与时区无关，无需转换。
func mediaURLExpiry(now time.Time, ttl time.Duration) int64 {
	boundary := now.Add(ttl).Truncate(ttl)
	return boundary.Add(ttl).Unix()
}

// signedMediaURL 生成带 exp/sig 的签名直链（auth 包协议）。
// path 必须与校验侧 r.URL.Path 同形态——纯路径（不含查询串），uuid 与
// hex 签名字符集不含需转义的字符，两形态天然一致。查询参数（如 thumb
// 的 size）不参与签名：size 属于缓存选择而非授权面，签名始终只锚定路径。
// exp 走窗口对齐（mediaURLExpiry，ADR-0027）：签名消息构造与验签侧
// （auth 包）零改动，只改 exp 数值的取法。
func (s *Server) signedMediaURL(path string) string {
	expAt := time.Unix(mediaURLExpiry(s.now(), s.ttl), 0)
	exp, sig := auth.SignMediaURL(path, expAt, s.secret)
	return path + "?exp=" + strconv.FormatInt(exp, 10) + "&sig=" + sig
}

// canonicalThumbQuerySize 是 Phase 2a 单档 1024px 下服务端统一签发的 size 查询值
// （沿用 OpenAPI 默认枚举值 md，不改协议）：列表网格、排行榜与详情的 thumbUrl / thumbUrlMd
// 全部下发完全相同的 URL，确保浏览器与 Android Coil 跨页 100% 复用同一份缓存且老包零闪烁。
const canonicalThumbQuerySize = "md"

// thumbURL 生成缩略图签名直链（size 作为普通查询参数附在签名之后）。
// 过渡期（D-05 Phase 2a）服务端统一以 canonicalThumbQuerySize 下发；客户端即使传
// sm/md/lg 或省略 size，服务端也在 thumbSize 归一化层映射到同一 1024px 单档缓存。
func (s *Server) thumbURL(assetID, size string, content ...string) string {
	url := s.signedMediaURL(mediaPathThumb+assetID) + "&size=" + size
	if len(content) > 0 {
		url += "&v=" + content[0]
	}
	return url
}

// origURL 生成原件签名直链；contentVersion > 0 时追加 &v=<contentVersion>，
// 使无损替换后同一签名窗口内 URL 随版本号轮换、避免浏览器陈旧缓存。
// 签名只锚定路径（ADR-0027），&v= 仅用于版本驱逐，不改变响应头短 TTL 边界。
func (s *Server) origURL(assetID string, contentVersion int64) string {
	url := s.signedMediaURL(mediaPathOrig + assetID)
	if contentVersion > 0 {
		url += "&v=" + strconv.FormatInt(contentVersion, 10)
	}
	return url
}

// thumbSize 把 openapi size 枚举（sm/md/lg 或缺省）全部归一到唯一规范尺寸
// （Generator.CanonicalSize()，默认 1024px，D-05 Phase 2a）：确保同一资产无论请求
// 哪个历史档位都命中同一份磁盘缓存、同一单飞组与同一格表示预算。
func (s *Server) thumbSize(_ gen.GetMediaThumbAssetIdParamsSize) thumbnail.Size {
	return s.thumbs.CanonicalSize()
}

// parseStoreTime 解析库内时间戳文本；失败返回零值（脏数据不炸接口）。
func parseStoreTime(s string) time.Time {
	t, err := time.Parse(store.TimestampLayout, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// sourceOtherLabel 「其他」出处桶的用户面名称（DOMAIN_RULES §4：未匹配出处的
// 归「其他」）。GET /assets 与 GET /assets/facets 的 source 参数用它回传
// source_is_other 标志，displaySource 用它兜底 NULL 显示——三处同一常量，
// 改词必须三处同步（代码卫生约束第 2/3 条）。
const sourceOtherLabel = "其他"

// displaySource 把 NULL 出处显示为"其他"（DOMAIN_RULES §4 分区语义）。
func displaySource(src sql.NullString) string {
	if src.Valid && src.String != "" {
		return src.String
	}
	return sourceOtherLabel
}

// uuidOrNil 解析资产 ID；库中主键由服务端生成，解析失败属数据损坏——
// 零 UUID 兜底让响应仍可序列化。
func uuidOrNil(s string) openapi_types.UUID {
	u, err := uuid.Parse(s)
	if err != nil {
		return openapi_types.UUID{}
	}
	// openapi_types.UUID 是 uuid.UUID 的类型别名（oapi-codegen uuid.TYPE），unconvert 判定直返即可
	return u
}

// dirOf 取库内相对路径的目录部分（'/' 分隔；根目录文件返回空串）。
func dirOf(rel string) string {
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return ""
}

// toString 抹平 sqlc interface{} 列（sort_key 恒为 TEXT 非空——
// 分支全部指向 NOT NULL 列或 printf 输出，见 browse.sql）。
func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// toInt 抹平 sqlc interface{} 标量（SUM/MAX 的整型返回）。
func toInt(v any) int {
	switch n := v.(type) {
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}

// ptr 是小型取址助手（Go 无泛型字面量取址，逐处 var 太啰嗦）。
func ptr[T any](v T) *T { return &v }
