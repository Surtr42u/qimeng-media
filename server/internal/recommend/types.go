package recommend

import "time"

// TagDetail 是推荐 v2 使用的单条层级标签特征（按 scope 分池做 TF-IDF 与父子折减）。
type TagDetail struct {
	TagID    string
	Scope    string // "video" 或 "image"
	Name     string
	ParentID string // 空串表示一级（根）标签
}

// AuthorRef 是推荐 v2 使用的单条作者关联特征（常规与 COS 区分类型，并携带关注态）。
type AuthorRef struct {
	AuthorID   string
	AuthorType string // "regular" 或 "cos"
	Followed   bool
}

// DatedEvent 是推荐 v2 使用的按本地日历日汇总的行为记录（仅 day IS NOT NULL）。
type DatedEvent struct {
	Day           string // YYYY-MM-DD
	ViewCount     int
	PlayCount     int
	BrowseSeconds int64
}

// Item 是推荐/排行算法的单个资产输入。
//
// 推荐字段来自推荐输入装载；排行仅填必要热度键、mtime 与 Window。
// 算法内对输入切片及其嵌套切片严格只读，绝不改写。
type Item struct {
	AssetID     string
	FileName    string
	MediaType   string
	CreatedAt   time.Time // 首次入库时间（新鲜度基准，0001 「首次入库不更新」）
	ModifiedAt  time.Time // 文件 mtime（rank 同分解法排序键）
	IsFavorite  bool      // 显式收藏信号（推荐 v2 显式门控输入）
	Source      string    // 出处规范名（空串表示无出处）
	CosWork     string    // COS 作品子目录名（仅 COS 资产非空）
	Stats       Stats
	Tags        []string     // 兼容简写标签名；若 TagDetails 为空则按媒体作用域回退为根标签
	TagDetails  []TagDetail  // 层级标签详情（含 ID/scope/parentID）
	Characters  []string     // 关联角色名列表
	Authors     []AuthorRef  // 关联作者列表（常规或 COS，含关注态）
	DatedEvents []DatedEvent // 带精确日历日的行为汇总（与 Stats 差值构成 legacy 历史底色）
	LikeCount   int
	ShownToday  int          // 今日已被推荐展示次数（dailyPenalty 输入，零点后查询侧自然归零）
	Window      WindowCounts // 周期窗口内行为计数（排行输入，DOMAIN_RULES §2；推荐流不消费）
}

// WindowCounts 是周期窗口内的行为计数（排行热度输入，DOMAIN_RULES §2
// 2026-09-18 窗口化口径）：由查询层按「资产×日」数据（asset_daily_stats
// 物化表 + likes 的资产×日行，day ≥ cutoffDay）聚合后填进 Item.Window，
// Rank 只消费不计算（保持纯函数）。零值 = 窗口内无活动，period 榜单
// 据此准入过滤。
type WindowCounts struct {
	ViewCount int
	PlayCount int
	LikeCount int
}

// Heat 窗口热度总分（view + play + like）。
func (w WindowCounts) Heat() int { return w.ViewCount + w.PlayCount + w.LikeCount }

// Stats 是行为聚合（view/play/dwell 生命周期总量与最近浏览时间）。
type Stats struct {
	ViewCount     int
	PlayCount     int
	BrowseSeconds int64
	LastViewedAt  *time.Time // nil = 从未浏览
}

// Mode 是推荐 v2 的三个语义预设模式（ADR-0060）。
type Mode string

const (
	// ModeSmart 智能推荐（默认）：近期+长期兴趣动态均衡 + 经典回温 + 适度未看探索 + 防连刷。
	ModeSmart Mode = "smart"
	// ModeFocused 精准对味：强化近期高回看/长停留对应的标签子集、角色、作者与作品亲和。
	ModeFocused Mode = "focused"
	// ModeExplore 探索发现：大幅降低已常看权重，优先挖掘未看冷门、久别老内容与新入库。
	ModeExplore Mode = "explore"
)

// Valid 判定模式取值是否合法。
func (m Mode) Valid() bool {
	return m == ModeSmart || m == ModeFocused || m == ModeExplore
}

// Weights 承载推荐偏好：v2 以 Mode 为核心驱动，9 个历史浮点字段仅作旧客户端与
// 存量 kv_settings 过渡兼容（由 MapLegacyWeightsToMode 平滑映射到 Mode）。
type Weights struct {
	Mode          Mode
	TagRelevance  float64
	TagCollection float64
	Engagement    float64
	Recency       float64
	LikeScore     float64
	Discovery     float64
	Freshness     float64
	BrowseDepth   float64
	MaxRandom     float64
}

// Params 是一次推荐调用的参数。Now 由调用方注入（服务端用统一的
// s.now()，测试用固定时间），保证算法在任意时间点可回放。
type Params struct {
	Limit int      // <=0 = 返回全部（调用方缺省语义：库全量）
	Seed  int      // 0=稳定基础序（跳过同分桶打散）；>0=确定性打散（刷新语义）
	Mode  Mode     // 可选显式模式；合法时优先于 Prefs
	Prefs *Weights // 兼容偏好载体；Mode 为空时从中解析模式，nil 表示 ModeSmart
	Now   time.Time
}

// 媒体类型与标签作用域常量（与 migrations/0001、0031 CHECK 约束一致）。
const (
	mediaTypeVideo         = "video"
	mediaTypeImage         = "image"
	mediaTypeAnimatedImage = "animated_image"

	tagScopeVideo = "video"
	tagScopeImage = "image"

	authorTypeCos = "cos"
)

func scopeForMediaType(mediaType string) string {
	if mediaType == mediaTypeVideo {
		return tagScopeVideo
	}
	return tagScopeImage
}
