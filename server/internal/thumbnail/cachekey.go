package thumbnail

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strconv"
)

// Size 缩略图最长边像素数。进缓存键：同一资产每个尺寸一份独立缓存，
// 列表网格与详情预览各自命中、互不失效。
type Size int

// 预设档位与单档规范像素（D-05 策略 v5）。
// 为什么仍以像素值进缓存键：像素值是缩略图的真实身份，调整配置像素 = 新键 = 新文件
// （旧文件自然成为孤儿，交给对账清理），HTTP ETag 的 immutable 语义保持简洁。
// 自策略 v5 起全库统一生成唯一 1024px 单档（SizeDefault）；SizeSmall/SizeGrid/SizePreview
// 保留为历史档位常量用于旧布局清理与历史缓存对账——Generator 会在归一化层把所有
// 尺寸映射到 CanonicalSize()（默认 SizeDefault=1024），不重复落盘或占用多份预算。
const (
	SizeSmall   Size = 256  // 历史小网格档（原 size=sm，v5 起归一化至 SizeDefault，保留供旧布局清理）
	SizeGrid    Size = 512  // 历史网格档（原 size=md，v5 起归一化至 SizeDefault，保留供旧布局清理）
	SizePreview Size = 1024 // 历史大图档（原 size=lg，v5 起与 SizeDefault 一致，保留供旧布局清理）
	SizeDefault Size = 1024 // v5 单档规范像素（LongSide 未配置时的唯一落盘像素）
)

// thumbsDirName 是 dataDir 下缩略图缓存根目录名。
const thumbsDirName = "thumbs"

// cacheKeyStrategyVersion 是缩略图内容策略版本段：参与缓存键哈希输入。
// 为什么需要它（DOMAIN_RULES §11："抽帧位置策略变更后旧缩略图缓存必须
// 失效重建"）：键内嵌版本 = 升级即换键 = 旧文件自然变孤儿（交给对账清理，
// 符合"永不因数量上限删除有效缓存"），无需启动时全量删除。
// 契约：任何改变抽帧/缩放产物内容的策略变更（阈值、候选序列、封面优先级、
// WebP 质量、单档像素策略等）都必须再升版本段并同步 cachekey_test 的黄金向量。
// 版本沿革：
//   - v2（2026-08-29 抽帧策略：内嵌封面优先→35% 代表帧→黑白扩散）
//   - v3（2026-10-01 静图 EXIF 方向显式转正，§11「静图方向」）
//   - v4（2026-10-04 静图降级档 mjpeg 质量 jpegQuality 4→2、webpQuality 80→90）
//   - v5（2026-12-01 D-05 单档 1024px 统一生成 + WebP 质量 85 平衡清晰度与单档体积，
//     sm/md/lg 统一归一至单档缓存与单飞预算）
const cacheKeyStrategyVersion = "v5"

// CacheKey 计算缩略图缓存键：SHA-256(策略 + ":" + assetID + ":" + size [+ ":" + 表示版本]) 的
// hex 编码（DOMAIN_RULES §11，ADR-0040）。生产路径恒传表示版本，缺省仅用于旧布局清理。
// 缓存存数据目录；版本段是哈希输入的前缀，键形态仍为 hex。
// 为什么插 ":" 分隔符：防止纯拼接的边界歧义——理论上 assetID="a"+size 串 "bc"
// 与 assetID="ab"+size 串 "c" 会撞键；固定分隔符彻底排除（版本段同理）。
// 键的稳定性由单测黄金向量锁定：键是磁盘缓存与 HTTP 缓存头的公共名字，
// 算法意外变更会让全库缩略图一夜之间变成孤儿——升级版本段是唯一的有意变更。
func CacheKey(assetID string, size Size, version ...string) string {
	input := cacheKeyStrategyVersion + ":" + assetID + ":" + strconv.Itoa(int(size))
	if len(version) > 0 {
		input += ":" + version[0]
	}
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])
}

// CanonicalSize 返回当前 Generator 生效的唯一缩略图长边像素（默认 SizeDefault=1024px；
// 若显式配置了 Options.LongSide>0 则使用配置值）。所有历史档位（sm/md/lg）都归一至此尺寸。
func (g *Generator) CanonicalSize() Size {
	if g.longSide > 0 {
		return Size(g.longSide)
	}
	return SizeDefault
}

// RepresentationVersion 与扫描器 size+mtime 变更检测同口径，包含策略、
// 输出格式和配置像素；不是原件字节哈希，相同 size/mtime 的外部篡改不在检测范围。
func (g *Generator) RepresentationVersion(sizeBytes int64, mtime string) string {
	return CacheKey(strconv.FormatInt(sizeBytes, 10)+":"+mtime+":"+g.stillFormat.Ext(), g.CanonicalSize())
}

// PolicyVersion 供预取变更检测；策略/格式/配置升级即改变。
func (g *Generator) PolicyVersion() string { return g.RepresentationVersion(0, "") }

// VersionedPath 按资产分目录，删除资产能清理所有内容版本而无需全站遍历。
// 传入的 size 统一归一至 CanonicalSize()，保证 sm/md/lg 落在同一物理文件。
func (g *Generator) VersionedPath(assetID string, size Size, version string) string {
	canonical := g.normalizeSize(size)
	key := CacheKey(assetID, canonical, version)
	return filepath.Join(g.dataDir, thumbsDirName, CacheKey(assetID, 0), key+g.stillFormat.Ext())
}

// StoredRelPath 返回扫描元数据对应的当前规范缩略图在 dataDir/thumbs/ 下的 POSIX 相对路径
// （形如 "<assetHash>/<fileKey><ext>"），供全量孤儿对账构造有效缓存集合。
func (g *Generator) StoredRelPath(assetID string, sizeBytes int64, mtime string) string {
	version := g.RepresentationVersion(sizeBytes, mtime)
	key := CacheKey(assetID, g.CanonicalSize(), version)
	return CacheKey(assetID, 0) + "/" + key + g.stillFormat.Ext()
}

// ThumbPath 返回缓存键对应的文件路径：dataDir/thumbs/{key[:2]}/{key}{ext}。
// ext 由调用方按生效的静图格式传入（StillFormat.Ext()，webp/.webp 与
// jpeg/.jpg 两档，格式裁决见 stillformat.go）；磁盘扩展名 = 输出封装格式 =
// httpapi ServeContent 推断的 Content-Type，三者必须同源。
// 为什么加 {key[:2]} 一层子目录：媒体库动辄数万资产 × 多档尺寸，单目录海量小文件
// 在常见文件系统上会查找退化；hex 键前两位天然均匀散列成 256 个子目录。
// 为什么不做 LRU/数量上限清理【逐字遵守 DOMAIN_RULES §11：永不因数量上限删除
// 有效缓存】：缩略图是几十 KB 级小文件，NAS 场景存储成本远低于重新抽帧的计算成本；
// 孤儿（资产已删但缩略图还在）由后续对账任务清理，本期只负责键计算与目录布局。
// 约定：key 必须是 CacheKey 的产物（64 位 hex），短键传入属编程错误。
func ThumbPath(dataDir string, key string, ext string) string {
	return filepath.Join(dataDir, thumbsDirName, key[:2], key+ext)
}
