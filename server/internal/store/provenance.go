package store

// provenance.go：关联/作者类记录的溯源词表单源（ADR-0032，migration 0016）。
//
// 每一行 asset_authors/asset_tags/asset_characters/authors 记录携带
// 「何时（created_at）+ 经何通道（origin）」证据；origin 取值即下方受控
// 词表。为什么在 store 包：四个写入侧包（httpapi/authorattach/scanner 与
// 导入查询）都依赖 store（FormatTimestamp 已是先例），此处放常量不引入
// 新依赖方向；词表校验（导入端兜底）同文件单点维护。
//
// 语义细则（逐字遵守 DOMAIN_RULES §10「关联溯源与行级合并裁决」）：
//   - origin 记录「写入本行的通道」，不随备份搬运失真（导出透传原始值）；
//   - OriginLegacy 是迁移回填专用哨兵（0016 DEFAULT），写入端永不主动写；
//   - 备份透传值经 NormalizeOrigin 校验，非法/缺省兜底 OriginImport。

// 写入通道受控词表（ADR-0032 决策 2）。协议侧详情视图 description 双写同步：
// api/openapi.yaml AssetDetailTag/AssetDetailAuthor 的 origin 字段说明须与此词表
// 一致（import / local-sync 为历史已退役通道留存值，存量行原样保留）。
const (
	// OriginClient：HTTP 客户端端点写入（PUT /assets/{id}/tags、
	// PUT /assets/{id}/authors、上传挂靠）。web/app 命中同一端点，服务端
	// 不做 User-Agent 猜测——设备级区分留待协议级客户端标识（ADR-0032）。
	OriginClient = "client"
	// OriginTXT：TXT 片段统一重建（POST /authors/import-txt 手动通道）。
	OriginTXT = "txt"
	// OriginImport：历史便携备份导入通道留存值（Phase 1 已退役入口，存量行原样保留）。
	OriginImport = "import"
	// OriginLocalSync：历史本机同步通道留存值（Phase 1 已退役入口，存量行原样保留）。
	OriginLocalSync = "local-sync"
	// OriginScanner：扫描器派生（推断角色行、COS 作者关联）。
	OriginScanner = "scanner"
	// OriginLegacy：0016 迁移回填存量行=不可考。写入端永不主动写此值。
	OriginLegacy = "legacy"
)

// 资产出处/角色真相来源受控词表（migration 0028 assets.source_origin CHECK 约束，Phase 5 D-12）。
// 协议侧与 api/openapi.yaml SourceOrigin 枚举双写同步：修改任一侧须同步另一侧。
const (
	// SourceOriginInferred：扫描/词表/命名规约自动推断，随重扫、改名与引擎自愈刷新。
	SourceOriginInferred = "inferred"
	// SourceOriginExplicit：人工或 AI 显式标注真相，重扫、改名与引擎自愈永不覆盖；
	// 仅在显式重置回 inferred 后恢复自动推断。
	SourceOriginExplicit = "explicit"
)

// validOrigins 词表全集（含 OriginLegacy：备份导出可原样透传对端不可考行，
// 导入侧对 'legacy' 同样按词表放行——透传不撒谎）。
var validOrigins = map[string]bool{
	OriginClient: true, OriginTXT: true, OriginImport: true,
	OriginLocalSync: true, OriginScanner: true, OriginLegacy: true,
}

// NormalizeOrigin 把备份透传的 origin 校验归一：空串/未携带/非法值一律兜底
// OriginImport（DOMAIN_RULES §10 导入裁决 ①：词表校验）。
func NormalizeOrigin(raw *string) string {
	if raw == nil {
		return OriginImport
	}
	if validOrigins[*raw] {
		return *raw
	}
	return OriginImport
}
