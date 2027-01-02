package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	gmsqlite "github.com/golang-migrate/migrate/v4/database/sqlite"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	// 纯 Go SQLite 驱动（无 CGO，交叉编译无痛，adr/0003）。blank import：
	// 向 database/sql 注册 "sqlite" 驱动名。
	_ "modernc.org/sqlite"

	// 全文搜索 q 谓词与文件名自然排序的自定义 SQL 函数（browse/facets/authors/
	// name_suggestions 查询用）必须在任何连接打开前注册：modernc 驱动按连接初始
	// 化函数表，blank import 触发 init()。缺少它们会令对应查询报 no such function。
	_ "qimeng-media/server/internal/store/natsort"
	_ "qimeng-media/server/internal/store/searchtoken"

	"qimeng-media/server/migrations"
)

// TimestampLayout 是全库统一的时间戳格式（详见 migrations/0001_init.up.sql 文件头）：
// UTC + RFC3339 固定毫秒。统一格式的根本原因：同格式 TEXT 的字典序 == 时间序，
// keyset 分页 (created_at, asset_id) 复合排序的正确性直接依赖这一性质。
// 所有写库代码（本包之外的 scanner/httpapi 等）都必须经由这两个函数生成
// 时间字符串，禁止各处手拼格式。
const (
	TimestampLayout = "2006-01-02T15:04:05.000Z07:00"
	DayLayout       = "2006-01-02" // 「日」字段格式，服务器本地时区日界
)

// TimestampEpoch 是 asset_tags.created_at 的「不可考→视为最旧」哨兵
// （migration 0004 的列默认值；ADR-0032 记档其与 NULL 哨兵的语义等价性）。
// 唯一消费点：导入补证裁决（legacy_import.sql 的 epoch→透传值 heal）——
// 字符串必须与 0004 DEFAULT 逐字节一致，迁移侧改动须同步此处，反之亦然。
const TimestampEpoch = "1970-01-01T00:00:00.000Z"

// FormatTimestamp 把时间格式化为全库统一时间戳（UTC + 毫秒）。
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format(TimestampLayout)
}

// NullTimestamp 把时间戳字符串包成可空 TEXT 参数（ADR-0032 溯源列专用）：
// 业务写入恒传非空值（Valid=true）；空串只应出现在存量行/哨兵语义场景
// （NULL = 不可考，migration 0016），禁止用它携带业务时间。
func NullTimestamp(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// FormatDay 把时间格式化为「日」字段（YYYY-MM-DD，本地时区）。
// 点赞每日重置、每日展示计数都以用户所在日历日为界（DOMAIN_RULES §5/§1.4）。
func FormatDay(t time.Time) string {
	return t.Local().Format(DayLayout)
}

// Open 打开（必要时创建）SQLite 数据库并应用连接级 PRAGMA 与事务模式。
//
// 二者都通过 DSN 参数下发——它们是「每个连接」生效的，database/sql 连接池
// 新建连接时靠 DSN 自动带上，比在 Open 后手写 "PRAGMA ..." 语句可靠
// （后者只作用于恰好执行它的那一条连接）：
//
//   - journal_mode(WAL)：读写不互斥（adr/0003 选 SQLite 的前提——单机
//     数万 QPS 读的前提就是 WAL）；WAL 本身持久化在库文件里，但每个新连接
//     重复声明无害且幂等。
//   - synchronous(FULL)：每事务提交同步 WAL，优先保留已提交的收藏、事件和
//     手工编辑（ADR-0048）。旧 NORMAL 在断电/系统崩溃时可能丢已提交事务；
//     这些用户数据不能靠重扫原件补回。FULL 增加提交 IO，扫描/导入仍使用
//     原有批次事务；存储设备必须正确兑现同步，不能据此宣称原件与 DB 跨系统
//     原子提交或已通过真实断电验收。官方语义与本机合成成本见 ADR。
//   - busy_timeout(15000)：写锁被占时等待 15 秒再返回 SQLITE_BUSY，而不是
//     立刻失败——单进程多协程（扫描器+API）写碰撞靠它吸收。15 秒口径：
//     TXT 重建/备份事件回放是大事务，持锁可达秒级，旧值 5 秒在手机闪存+
//     全量扫描并发下不够（2026-09-15 单机形态首扫 6341 文件期间 scanner
//     入库连续 SQLITE_BUSY(5)，靠轮询补扫才救回）。
//   - _txlock=immediate：事务起步即取写锁。deferred 下「先读后写」的大事务
//     （TXT 重建、备份事件回放）升级写锁时可能撞 SQLITE_BUSY_SNAPSHOT(517)
//     ——读期间 WAL 已被其他写者推进，busy_timeout 对该错误不生效、立即
//     失败（同日实证：「重放 TXT 重建关联失败 database is locked (517)」
//     三连，作者关联全数丢失）。immediate 把写竞态变成排队等待，根治该
//     失败模式；单用户场景写并发本就有限，排队代价可忽略。
//   - foreign_keys(1)：SQLite 默认关闭外键约束，必须逐连接显式开启，
//     否则 migration 里精心设计的 CASCADE 全部形同虚设。
//   - cache_size(-32000)：页缓存 32MiB/连接（负值=KiB），面向主流 NAS（如
//     UGREEN DXP4800 Plus ≥8GiB DDR5）与日常 PC，可覆盖更大比例的热点库页与
//     B-tree seek（8 连接峰值 256MiB、4 空闲连接稳态 128MiB），在 8GiB+ 内存
//     下占比仍低，显著降低推荐冷算/翻页回盘开销。
//   - journal_size_limit(67108864)：将 WAL checkpoint 后的静态磁盘上限收敛在 64MiB，
//     防止大批量扫描/导入后 -wal 文件长期保持高水位膨胀；不影响 WAL/FULL 持久性契约。
//
// busyTimeoutMS SQLite busy_timeout（毫秒）：写锁被占时的等待上限，
// 与上方 Open 注释「等待 15 秒」联动——调整须两处同步。
const busyTimeoutMS = 15000

// pageCacheKiB SQLite 页缓存上限（KiB，负值=KiB 口径），语义见 Open 注释
// cache_size 条目。与库体量及 NAS/PC 内存预算联动。
const pageCacheKiB = 32000

// journalSizeLimitBytes 限制 WAL 在 checkpoint 完成后的保留磁盘体积上限（64 MiB）。
const journalSizeLimitBytes = 64 << 20

// 连接池上限与空闲回收（2026-10-17 加固，2026-12 面向 ≥8GiB NAS/PC 回调）：
// 为什么需要：DSN 的 cache_size(-32000) 是**每连接**私有页缓存，连接池设为
// maxOpen=8 / maxIdle=4 可让 facets 六路只读查询满并发零排队并留出并发写入
// 余量；ConnMaxIdleTime 放宽至 10 分钟，避免短暂停顿阅读期间把热态 SQLite
// 页缓存过早驱逐，长时间完全空闲后再自动归还多余连接页缓存给 OS
// （仅对落盘库生效，避免 :memory: 内存库因全部连接回收而丢失状态）。
const (
	maxOpenConns     = 8
	maxIdleConns     = 4
	readMaxOpenConns = 8
	readMaxIdleConns = 4
	connMaxIdleTime  = 10 * time.Minute
	// dbFileMode 是 SQLite 主库、-wal/-shm 伴生文件与热备快照文件的统一权限
	// （仅服务端属主可读写，防止同机/NAS 多用户环境下库内容与凭据哈希暴露）。
	dbFileMode fs.FileMode = 0o600
)

// isInMemoryDBPath 判断传入 Open 的路径是否为 SQLite 内存库（无落盘文件，跳过 chmod）。
// 仅识别空路径、":memory:"、"file::memory:"（可附 ? 查询串）以及 URI 查询参数中的
// 精确项 "mode=memory"，避免把目录或文件名偶然含 "mode=memory" 的普通文件误判为内存库。
func isInMemoryDBPath(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return true
	}
	base, query, hasQuery := strings.Cut(trimmed, "?")
	if base == ":memory:" || base == "file::memory:" {
		return true
	}
	if !hasQuery {
		return false
	}
	query, _, _ = strings.Cut(query, "#")
	for _, part := range strings.Split(query, "&") {
		if part == "mode=memory" {
			return true
		}
	}
	return false
}

// tightenFilePermission 将指定路径权限收紧为 dbFileMode（0600）；
// 文件不存在时静默忽略，文件系统不支持或报错时记录 Warn 降级而不阻断流程
// （兼容 Windows 与部分忽略 POSIX 权限位的 NAS 挂载卷）。
func tightenFilePermission(path string) {
	if err := os.Chmod(path, dbFileMode); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("store: 收紧数据库文件权限失败（已降级继续）", "path", path, "mode", dbFileMode, "error", err)
	}
}

// tightenDBPermissions 收紧 SQLite 主库文件及已存在的 -wal/-shm 伴生文件权限至 0600。
func tightenDBPermissions(path string) {
	if isInMemoryDBPath(path) {
		return
	}
	for _, target := range []string{path, path + "-wal", path + "-shm"} {
		tightenFilePermission(target)
	}
}

func Open(path string) (*sql.DB, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(%d)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_pragma=foreign_keys(1)&_pragma=cache_size(-%d)&_pragma=journal_size_limit(%d)&_pragma=temp_store(MEMORY)&_txlock=immediate",
		path, busyTimeoutMS, pageCacheKiB, journalSizeLimitBytes)
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("store: 打开数据库 %s: %w", path, err)
	}
	// 连接池上限与空闲回收（见上方常量注释）。
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)
	if !isInMemoryDBPath(path) {
		db.SetConnMaxIdleTime(connMaxIdleTime)
	}
	// sql.Open 是惰性的：立即 Ping 触发真实连接，把 DSN/路径错误暴露在此处
	// 而不是推迟到第一次查询（那时定位困难）。
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("store: 连接数据库 %s: %w", path, errors.Join(err, db.Close()))
	}
	tightenDBPermissions(path)
	return db, nil
}

// OpenReadOnly 以只读连接池打开已存在的落盘 SQLite 数据库，供高频只读接口（facets/
// suggestions/stats/assets/recommendations 等）与写连接池隔离，避免多路并发聚合占满
// 写池导致写事务排队或相互饥饿。
//
// 内存库路径（:memory: / mode=memory）返回 (nil, nil)，由调用方回落复用可写连接。
func OpenReadOnly(path string) (*sql.DB, error) {
	if isInMemoryDBPath(path) {
		return nil, nil
	}
	dsn := fmt.Sprintf("%s&_pragma=query_only(1)&_pragma=busy_timeout(%d)&_pragma=cache_size(-%d)&_pragma=temp_store(MEMORY)",
		sqliteReadOnlyURI(path), busyTimeoutMS, pageCacheKiB)
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("store: 只读打开数据库 %s: %w", path, err)
	}
	db.SetMaxOpenConns(readMaxOpenConns)
	db.SetMaxIdleConns(readMaxIdleConns)
	db.SetConnMaxIdleTime(connMaxIdleTime)
	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("store: 只读连接数据库 %s: %w", path, errors.Join(err, db.Close()))
	}
	return db, nil
}

// Migrate 把嵌入的 migration 全部应用到当前库（幂等，已迁移的版本自动跳过）。
// migration 文件由 server/migrations 包 embed 进二进制（单文件部署，Docker
// 镜像无需 COPY SQL 文件）；演进只能新增 migration 文件（AI_README_FIRST「迁移唯一」）。
func Migrate(db *sql.DB) error {
	m, err := newMigrator(db)
	if err != nil {
		return err
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("store: 迁移到最新版本: %w", err)
	}
	return nil
}

// MigrateDown 回退最近 steps 个 migration。仅供测试与灾备使用——
// 生产库禁止回退（down 会 DROP 表）。steps=1 即回退一个版本。
func MigrateDown(db *sql.DB, steps int) error {
	m, err := newMigrator(db)
	if err != nil {
		return err
	}
	if err := m.Steps(-steps); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("store: 回退 %d 个迁移: %w", steps, err)
	}
	return nil
}

// newMigrator 组装 golang-migrate 实例：
//   - source = iofs（embed FS）；数据库驱动复用 Open 打开的 *sql.DB
//     （WithInstance 模式，连接上已带 WAL/foreign_keys 等 PRAGMA），
//     避免第二次独立开连接造成 PRAGMA 状态不一致。
func newMigrator(db *sql.DB) (*migrate.Migrate, error) {
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("store: 读取内嵌 migrations: %w", err)
	}
	driver, err := gmsqlite.WithInstance(db, &gmsqlite.Config{})
	if err != nil {
		return nil, fmt.Errorf("store: 初始化迁移驱动: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "sqlite", driver)
	if err != nil {
		return nil, fmt.Errorf("store: 组装迁移器: %w", err)
	}
	return m, nil
}
