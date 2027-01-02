// assets_filters.go：资产列表筛选的参数归一层（游标编解码、可空参数
// 封装、JSON 集合序列化、assetFilters 结构与 applyFilters 反射落值）。
// 从 assets.go 按职责拆出：筛选语义的唯一组装来源是 newAssetFilters，
// 三种查询（Asc/Desc/Count）共享同一份字段集，避免「改一漏二」漂移。
package httpapi

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/search"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// dateToBoundSkew 把按日粒度传入的 DateTo（含当日）转为时间戳上界的
// 补偿量：当日终点 24h 再回退 1ms（FormatTimestamp 为毫秒粒度），使
// [DateFrom, DateTo] 闭区间覆盖当日全部毫秒。
const dateToBoundSkew = 24*time.Hour - time.Millisecond

// ---- 游标 ----
//
// cursor 是对客户端不透明的 base64(JSON{"k": sort_key, "i": asset_id})。
// k/i 即上一页最后一行在当前排序下的 (sort_key, asset_id)——keyset 的
// 全部信息；排序键与方向不编进游标（翻页中途改排序 = 新查询新游标，
// 服务端不做跨排序续读）。

type pageCursor struct {
	K string `json:"k"`
	I string `json:"i"`
}

func encodeCursor(k, id string) string {
	// pageCursor 是两个 string 字段的定形结构体，Marshal 无失败路径
	// （不存在不可序列化类型/循环引用），失败分支无法构造——同下方
	// jsonValue 对 Marshal 的结论。
	b, _ := json.Marshal(pageCursor{K: k, I: id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeCursor(s string) (pageCursor, error) {
	var c pageCursor
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}

// parseRequestCursor 从请求参数解析分页游标；缺省/空串 = 首页（零游标），
// 非法游标写 400 INVALID_CURSOR 并返回 ok=false，调用方必须立即 return。
// 收在筛选文件是因为游标与筛选同属「查询入参归一」，handler 只关心结果。
func parseRequestCursor(w http.ResponseWriter, cursor *string) (pageCursor, bool) {
	if cursor == nil || *cursor == "" {
		return pageCursor{}, true
	}
	c, err := decodeCursor(*cursor)
	if err != nil {
		writeErr(w, http.StatusBadRequest, codeInvalidCursor, "分页游标不合法")
		return pageCursor{}, false
	}
	return c, true
}

// normalizeDirectoryParam 归一目录过滤参数（文件管理页目录树「文件行」
// 数据源）：空串=库根（与 GET /dirs 的 DirTree 根节点 path="" 语义对齐）；
// 非空过 NormalizeRelPath（SECURITY 红线 1：一切来自请求的库内相对路径
// 统一入口，move 的 targetDir 同此先例），失败 400 INVALID_PARAM。
// nil=缺省不过滤；返回的非 nil 指针含空串=库根，供 newAssetFilters 落值。
func normalizeDirectoryParam(w http.ResponseWriter, directory *string) (*string, bool) {
	if directory == nil {
		return nil, true
	}
	dir := *directory
	if dir != "" {
		norm, err := filing.NormalizeRelPath(dir)
		if err != nil {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "目录路径不合法")
			return nil, false
		}
		dir = norm
	}
	return &dir, true
}

// tzOffsetMinMinutes / tzOffsetMaxMinutes 是客户端时区偏移的合法域
// （UTC−14:00 ~ +14:00，IANA 时区库的极端值；openapi schema 的
// minimum/maximum 生成器不做运行期校验，服务端兜底 400）。
const (
	tzOffsetMinMinutes = -14 * 60
	tzOffsetMaxMinutes = 14 * 60
	recentDaysMin      = 1
	recentDaysMax      = 365
)

// parseInboxAssetParams 校验 Phase 5 D-18 新增的收件箱/巡检筛选参数（sourceOrigin 与 recentDays），
// 返回按当前时刻折算的 addedSince UTC RFC3339-ms 下界；越界或未知枚举写 400 INVALID_PARAM。
func parseInboxAssetParams(w http.ResponseWriter, params gen.GetApiV1AssetsParams, now time.Time) (string, bool) {
	if params.SourceOrigin != nil {
		v := string(*params.SourceOrigin)
		if v != store.SourceOriginInferred && v != store.SourceOriginExplicit {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "sourceOrigin 只允许 inferred 或 explicit")
			return "", false
		}
	}
	if params.RecentDays == nil {
		return "", true
	}
	days := *params.RecentDays
	if days < recentDaysMin || days > recentDaysMax {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "recentDays 须在 1..365 之间")
		return "", false
	}
	cutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
	return store.FormatTimestamp(cutoff), true
}

// parseTzOffsetMinutes 归一 tzOffsetMinutes（协议 GET /assets，2026-10-10 加）。
// 缺省 0 = UTC：dateFrom/dateTo 的既有「按 UTC 日解释」口径原样保留，老客户端
// 不带本参数时行为逐字节不变（向后兼容是加参数而非改参数的前提）；显式传入时
// 按**客户端本地日历日**解释 dateFrom/dateTo，并决定 dateCounts 的日界分桶。
// 越界 400 INVALID_PARAM。
func parseTzOffsetMinutes(w http.ResponseWriter, params gen.GetApiV1AssetsParams) (int, bool) {
	if params.TzOffsetMinutes == nil {
		return 0, true
	}
	v := *params.TzOffsetMinutes
	if v < tzOffsetMinMinutes || v > tzOffsetMaxMinutes {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "时区偏移不合法")
		return 0, false
	}
	return v, true
}

// tzModifier 把已校验的时区偏移编成 SQLite 日期修饰符文本（browse.sql
// CountAssetsByLocalDay 的 tz_modifier 参数，形如 '+480 minutes'）。
// 为什么传修饰符文本而不是分钟数：SQLite 的 date() 第二参就是字符串修饰符，
// 传数字还得在 SQL 里拼 printf；文本由 Go 侧从整数构造，无注入面。
func tzModifier(offsetMinutes int) string {
	return fmt.Sprintf("%+d minutes", offsetMinutes)
}

// tzDuration 把时区偏移分钟数转成 time.Duration（dateFrom/dateTo 的本地日
// 换算与 tzModifier 同源，两处口径必须同值——故都从同一个已校验整数出发）。
func tzDuration(offsetMinutes int) time.Duration {
	return time.Duration(offsetMinutes) * time.Minute
}

// localDayString 抹平 sqlc 为 date() 表达式生成的 interface{} 列（SQLite
// TEXT → Go string；modernc 驱动对 BLOB 返回 []byte，防御性一并接住）。
// 空串 = 该行日界不可解析（date() 返回 NULL，SQL 侧已过滤，此处兜底跳过）。
func localDayString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

// ---- 可空参数封装 ----
// sqlc 对混合类型筛选参数生成 interface{} 字段；统一在这里把三种可空
// 形态（字符串/整数/布尔）装进 sql.Null*，零值 Valid=false = 筛选未启用。

func nullStr(s string) any {
	return sql.NullString{String: s, Valid: s != ""}
}

func nullInt(n *int) any {
	if n == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*n), Valid: true}
}

func nullBool(b *bool) any {
	if b == nil {
		return sql.NullBool{}
	}
	return sql.NullBool{Bool: *b, Valid: true}
}

// jsonString 把字符串集合编成 SQL json_each 消费的 JSON 数组文本；
// 空集返回 NULL（筛选未启用）。
func jsonString(items []string) any {
	return jsonValue(items)
}

// jsonValue 把任意可 JSON 序列化的集合值编成 SQL json_each 消费的 JSON
// 文本；nil 或空集返回 NULL（筛选未启用）。多值筛选（sources/works）与
// 组合筛选（characters 的「组合的数组」）共用。
func jsonValue(v any) any {
	if v == nil {
		return sql.NullString{}
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Slice && rv.Len() == 0 {
		return sql.NullString{}
	}
	b, err := json.Marshal(v)
	if err != nil {
		// []string / [][]string 的 Marshal 不会失败；防御性兜底为 NULL。
		return sql.NullString{}
	}
	return sql.NullString{String: string(b), Valid: true}
}

// assetFilters 是从 openapi 查询参数归一出的筛选集，供三种查询
// （Asc/Desc/Count）共享——填写逻辑只写一份，避免三处漂移。
type assetFilters struct {
	LibraryID      any
	MediaType      any
	SourcesJson    any
	SourceIsOther  int64
	IncludeCos     int64
	CosOnly        int64
	CosWorksJson   any
	CharactersJson any
	AuthorID       any
	TagIdsJson     any
	TagMode        any
	Favorite       any
	Liked          any
	MtimeFrom      any
	MtimeTo        any
	YearFrom       any
	YearTo         any
	ViewRange      any
	PlayRange      any
	SizeRange      any
	QFtsMatch      any
	QJson          any
	// Directory 目录过滤（openapi GET /assets directory）：*请*用
	// sql.NullString{Valid:true} 直接落值，禁止走 nullStr——nullStr 把
	// "" 映射 NULL，而本参数的 "" 是合法值（=库根）；缺省（nil）才是
	// 不过滤。归一化在 handler 侧完成后传入 newAssetFilters。
	Directory     any
	MissingAuthor any
	SourceOrigin  any
	AddedSince    any
}

// newAssetFilters 把 openapi 参数映射成筛选集。语义备注：
//   - source/character/work 多值（协议 2026-09-09）：数组内 OR、与其余
//     筛选维 AND；source="其他" 翻译成 source_is_other 标志（NULL 出处
//     的资产桶），避免 SQL 里出现非 ASCII 字面量（sqlc 解析器对多字节
//     文本敏感，见 browse.sql 文件头）；单值=单元素数组向后兼容；
//   - character 每元素 'a+b' 拆成组合（组内全部命中），数组编成「组合
//     的数组」（组合间 OR）；facets 端点的 character 是单值参数，其
//     SQL（facets.sql）保持扁平数组形态，两文件谓词注释互指勿混；
//   - includeCos 默认 false = 排除 COS 作者关联文件（DOMAIN_RULES §6）；
//     收藏流特例见下方 favorite 分支（2026-09-05 用户拍板）；
//   - dateFrom/dateTo 是本地日历日，换算成与 mtime 存储格式同构的
//     UTC 毫秒时间戳文本再做字典序比较（dateTo 含当日全天）。「本地」由
//     tzOffsetMinutes 参数决定：缺省 0 = UTC（既有口径），显式传入时按
//     客户端本地日界——服务端只认偏移量，不猜客户端时区；
//   - directory 由 handler 预校验归一（filing.NormalizeRelPath）后传入：
//     nil=缺省不过滤；非 nil 含空串=库根（目录语义允许空，与资产路径
//     必须非空不同——同 filing.go move 的 targetDir 先例）。
//
// 超函数警戒线（>100 行）理由：20 余个协议参数到筛选字段的直线展开
// （每参数一段独立 if + null*/json 封装），分支间零嵌套、无同构段落可
// 抽；单一组装来源（文件头注释：三种查询共享同一份字段集）必须集中在
// 一处，按参数维度拆小函数只会把字段集打散、重新引入「改一漏二」漂移。
func newAssetFilters(params gen.GetApiV1AssetsParams, directory *string, tzOffsetMinutes int) assetFilters {
	var f assetFilters
	if params.LibraryId != nil {
		f.LibraryID = nullStr(*params.LibraryId)
	}
	if params.MediaType != nil {
		f.MediaType = nullStr(string(*params.MediaType))
	}
	if params.Source != nil {
		// 多值 source（协议 2026-09-09）：数组内 OR。'其他' 桶翻译成
		// source_is_other 旗（见上），归一见 parseSourcesParam。
		f.SourcesJson, f.SourceIsOther = parseSourcesParam(*params.Source)
	}
	if params.IncludeCos != nil && *params.IncludeCos {
		f.IncludeCos = 1
	}
	// COS 分区三态开关（browse.sql 注释）：include_cos=1 不限制（all）；
	// cos_only=1 只要 COS（cos）；两者皆 0 排除 COS（regular，历史默认口径）。
	// cos_only 协议默认 false = 常规分区，必须恒传 0/1——三态谓词里
	// cos_only 为 NULL 会让非 COS 行落到三值逻辑 NULL 被整行排除。
	// cosOnly 与 includeCos 同真时 cosOnly 优先（协议注释口径）。
	f.CosOnly = 0
	if params.CosOnly != nil && *params.CosOnly {
		f.CosOnly = 1
		f.IncludeCos = 0
	}
	// 收藏流缺省「全部」（2026-09-05 用户拍板 1A）：favorite=true 且调用方
	// 未显式传分区参数 → 含 COS（收藏页与 /history 同步改为常规∪COS）。
	// 协议侧 /assets includeCos schema default 保持 false（非收藏流缺省排除
	// 不变，DOMAIN_RULES §6 隔离口径只对首页推荐等流保留），此分支为收藏流
	// 特例；/history 的缺省全部是协议 schema default=true，两处口径不同勿混。
	if params.Favorite != nil && *params.Favorite &&
		params.IncludeCos == nil && params.CosOnly == nil {
		f.IncludeCos = 1
	}
	if params.Work != nil {
		// COS 作品名多值（协议 2026-09-09）：数组内 OR（migration 0008，
		// `作者/作品/文件` 的第二段，COS 分区下的「角色」维度，DOMAIN_RULES §6）。
		// 归一见 parseWorksParam。
		f.CosWorksJson = parseWorksParam(*params.Work)
	}
	if params.Character != nil && len(*params.Character) > 0 {
		// 角色多值（协议 2026-09-09）：每个元素是旧单值表达式（'a+b' 组合
		// 出镜，组内 AND），数组内 OR——归一见 parseCharacterCombosParam。
		f.CharactersJson = parseCharacterCombosParam(*params.Character)
	}
	if params.AuthorId != nil {
		f.AuthorID = nullStr(*params.AuthorId)
	}
	if params.TagIds != nil && len(*params.TagIds) > 0 {
		if groups := mediawrite.ExpandTagFilterGroups(nil, *params.TagIds); len(groups) > 0 {
			f.TagIdsJson = jsonValue(groups)
		}
	}
	f.TagMode = "fuzzy"
	if params.TagMode != nil && *params.TagMode == gen.Exact {
		f.TagMode = "exact"
	}
	if params.Favorite != nil {
		f.Favorite = nullBool(params.Favorite)
	}
	if params.Liked != nil {
		f.Liked = nullBool(params.Liked)
	}
	if params.DateFrom != nil {
		// 协议日期是「客户端本地日历日」的裸日期，openapi_types.Date 解析为
		// 当日 UTC 零点——减去客户端偏移即该本地日零点的真实 UTC 时刻。
		f.MtimeFrom = nullStr(store.FormatTimestamp(params.DateFrom.Time.UTC().Add(-tzDuration(tzOffsetMinutes))))
	}
	if params.DateTo != nil {
		// dateTo 含当日全天：本地零点 + 24h − 1ms（dateToBoundSkew 同口径）。
		f.MtimeTo = nullStr(store.FormatTimestamp(
			params.DateTo.Time.UTC().Add(-tzDuration(tzOffsetMinutes)).Add(dateToBoundSkew)))
	}
	if params.YearFrom != nil {
		f.YearFrom = nullInt(params.YearFrom)
	}
	if params.YearTo != nil {
		f.YearTo = nullInt(params.YearTo)
	}
	if params.ViewRange != nil {
		f.ViewRange = nullStr(string(*params.ViewRange))
	}
	if params.PlayRange != nil {
		f.PlayRange = nullStr(string(*params.PlayRange))
	}
	if params.SizeRange != nil {
		f.SizeRange = nullStr(string(*params.SizeRange))
	}
	if params.Q != nil {
		// 全文搜索：词法与语义（空格分词、多词 AND）见 search.ParseQuery；
		// FTS5 trigram 短语预筛由 search.BuildFTSMatch 构造，qimeng_search_token 复核精确语义。
		tokens := search.ParseQuery(*params.Q)
		f.QJson = jsonString(tokens)
		f.QFtsMatch = nullStr(search.BuildFTSMatch(tokens))
	}
	if directory != nil {
		// 空串=库根，必须 Valid（rel_path=file_name 的尾段不变量，
		// browse.sql directory 谓词注释）；绝不能过 nullStr（"" → NULL）。
		f.Directory = sql.NullString{String: *directory, Valid: true}
	}
	if params.MissingAuthor != nil {
		f.MissingAuthor = nullBool(params.MissingAuthor)
	}
	if params.SourceOrigin != nil {
		f.SourceOrigin = nullStr(string(*params.SourceOrigin))
	}
	return f
}

// allTagsCache 按库修订号缓存全量标签树（供 GET /assets?tagIds= 子树展开复用），
// 并在标签/库写操作后同步失效（附带 gen 代次校验防在途慢读回填陈旧快照），
// 免除每次按标签筛选都全表读取 tags。
type allTagsCache struct {
	mu     sync.Mutex
	loaded bool
	rev    int64
	gen    uint64
	tags   []db.Tag
}

func newAllTagsCache() *allTagsCache {
	return &allTagsCache{}
}

func (c *allTagsCache) get(rev int64) ([]db.Tag, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded || c.rev != rev {
		return nil, false
	}
	return c.tags, true
}

func (c *allTagsCache) generation() uint64 {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *allTagsCache) set(rev int64, gen uint64, tags []db.Tag) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return
	}
	c.rev = rev
	c.tags = tags
	c.loaded = true
}

func (c *allTagsCache) invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loaded = false
	c.tags = nil
	c.gen++
}

func (s *Server) listAllTagsCached(ctx context.Context) ([]db.Tag, error) {
	var rev int64
	if s.rev != nil {
		if r, err := s.rev.Get(ctx); err == nil {
			rev = r
		}
	}
	if tags, ok := s.allTagsCache.get(rev); ok {
		return tags, nil
	}
	gen := s.allTagsCache.generation()
	allTags, err := s.readQueries().ListAllTags(ctx)
	if err != nil {
		return nil, err
	}
	s.allTagsCache.set(rev, gen, allTags)
	return allTags, nil
}

// expandTagFilterGroups 在列表/计数/日期桶查询之前，将请求的 tagIds 经内存标签树
// 展开为二维 JSON 数组 [["root","child1"],["tag2"]]（ADR-0060 子树筛选语义）。
// 未传 tagIds 时保持 f.TagIdsJson 为 nil（不触发额外查库，也不破坏 fileDate 窄路径）。
func (s *Server) expandTagFilterGroups(ctx context.Context, tagIDs *[]string, f *assetFilters) error {
	if tagIDs == nil || len(*tagIDs) == 0 {
		return nil
	}
	allTags, err := s.listAllTagsCached(ctx)
	if err != nil {
		return err
	}
	groups := mediawrite.ExpandTagFilterGroups(allTags, *tagIDs)
	if len(groups) == 0 {
		f.TagIdsJson = nil
		return nil
	}
	f.TagIdsJson = jsonValue(groups)
	return nil
}

// splitCharacters 按 '+'/'x'/'&'/空格 分隔拆多角色表达
// （DOMAIN_RULES §4：分隔符天然支持）。
func splitCharacters(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool {
		return r == '+' || r == 'x' || r == 'X' || r == '&' || r == ' '
	})
	out := make([]string, 0, len(f))
	for _, v := range f {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ---- 多值筛选参数的共享归一（GET /assets 与 GET /history 同名参数同语义，
// 2026-10 收敛原先两处逐字复制的解析段；facets 的同名参数是单值形态、
// 谓词形状不同，不适用）----
//
// parseSourcesParam 多值 source：'其他'（sourceOtherLabel）桶翻译成
// source_is_other 旗（NULL 出处资产桶，避免 SQL 出现非 ASCII 字面量），
// 其余非空出处名进 JSON 数组（IN json_each）；空串过滤。返回
// (sourcesJson, sourceIsOther)，恒有效（空集 = NULL 筛选未启用 + 0）。
func parseSourcesParam(in []string) (sourcesJson any, sourceIsOther int64) {
	var sources []string
	for _, src := range in {
		if src == sourceOtherLabel {
			sourceIsOther = 1
		} else if src != "" {
			sources = append(sources, src)
		}
	}
	return jsonString(sources), sourceIsOther
}

// parseWorksParam 多值 work（COS 作品名）：非空元素进 JSON 数组（数组内
// OR，migration 0008 cos_work 列），空集 = NULL（筛选未启用）。
func parseWorksParam(in []string) any {
	var works []string
	for _, w := range in {
		if w != "" {
			works = append(works, w)
		}
	}
	return jsonString(works)
}

// parseCharacterCombosParam 多值 character：每元素是旧单值表达式（'a+b'
// 组合出镜，组内 AND），数组内 OR——编成「组合的数组」（jsonValue）。
// 调用方负责 nil/空数组守卫（空数组时 jsonValue 产 NULL，语义同未启用）。
func parseCharacterCombosParam(in []string) any {
	combos := make([][]string, 0, len(in))
	for _, c := range in {
		combos = append(combos, splitCharacters(c))
	}
	return jsonValue(combos)
}

//
// 17 个筛选字段只有一个组装来源（newAssetFilters），但 sqlc 为三种查询
// 生成了三个独立结构体（ListAssetsFilteredAsc/Desc、CountAssetsFiltered），
// 筛选字段一一同名同型。这里按 assetFilters 的字段名反射落进目标结构体，
// 取代三份逐字段复制的 applyFiltersAsc/Desc/Count：协议加一个筛选参数
// 只需改 newAssetFilters 与 SQL，不再有"改一漏二"的静默漂移。
// 目标结构体缺字段（三胞胎不同步）或类型不匹配会在运行期立即 panic
// ——编程错误当场暴露（测试兜底），好过漏赋值悄悄丢筛选条件。

func applyFilters(dst any, f assetFilters) {
	dv := reflect.ValueOf(dst).Elem()
	fv := reflect.ValueOf(f)
	ft := fv.Type()
	for i := 0; i < fv.NumField(); i++ {
		name := ft.Field(i).Name
		df := dv.FieldByName(name)
		if !df.IsValid() {
			panic(fmt.Sprintf("httpapi: 筛选目标结构体缺少字段 %s（sqlc 三参数结构不同步）", name))
		}
		df.Set(fv.Field(i)) // 类型不一致时 Set 直接 panic（编程错误，测试兜底）
	}
}
