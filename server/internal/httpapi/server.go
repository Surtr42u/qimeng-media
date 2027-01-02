// server.go：Server依赖与生命周期装配；请求管线见middleware.go。
// 包职责说明见 doc.go。
package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"qimeng-media/server/internal/aiauth"
	"qimeng-media/server/internal/applog"
	"qimeng-media/server/internal/authorattach"
	"qimeng-media/server/internal/authoredit"
	"qimeng-media/server/internal/authorimport"
	"qimeng-media/server/internal/backup"
	"qimeng-media/server/internal/bgbudget"
	"qimeng-media/server/internal/buildinfo"
	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/creatorprofile"
	"qimeng-media/server/internal/diagbundle"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/hashbackfill"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/libraryrevision"
	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/phashbackfill"
	"qimeng-media/server/internal/recommendfeed"
	"qimeng-media/server/internal/research"
	"qimeng-media/server/internal/safego"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
	"qimeng-media/server/internal/thumbnail"
	"qimeng-media/server/internal/thumbnailwarmup"
	"qimeng-media/server/internal/uploadsess"
)

// DefaultTokenTTL 是签名媒体直链的默认有效期（6h，docs/SECURITY.md 红线 5），
// 唯一来源在 config.DefaultTokenTTL——此处仅导出别名供 Deps 消费方引用。
const DefaultTokenTTL = config.DefaultTokenTTL

// 媒体直链路径前缀：签名协议的组成部分（auth.SignMediaURL 按 path 逐字节
// 签名），改任一前缀 = 存量直链全部失效 + 三端全炸。生成侧（signedMediaURL
// 调用点）与分发侧（topRouter 免 Bearer 判定）必须引用这里的常量，禁止手抄
// 字符串——字符串一致性靠单一来源保证，不靠人肉（AI_README_FIRST 代码卫生 4）。
const (
	// mediaPathPrefix 直链家族总前缀（topRouter 免 Bearer 判定用）。
	mediaPathPrefix = "/media/"
	// mediaPathOrig 原图/原视频直链前缀。
	mediaPathOrig = "/media/orig/"
	// mediaPathThumb 缩略图直链前缀（thumbURL 生成侧）。
	mediaPathThumb = "/media/thumb/"
	// mediaPathSub 外挂字幕直链前缀（assetSubtitles 生成侧）。
	mediaPathSub = "/media/sub/"
)

// readyzTimeout 就绪探针的数据库 Ping 上限：探针必须快速失败，
// 不能拖垮编排系统秒级周期的探活。
const readyzTimeout = 3 * time.Second

// dirPerm handler 侧新建目录的统一权限（MkdirAll 调用点原各自手抄
// 0o755；库内目录按「所有者可写、其他人可读」的 NAS 单用户口径）。
const dirPerm = 0o755

// Deps 是组装 httpapi.Server 的全部外部依赖（依赖注入只在 main 发生，
// 业务包之间禁止互相 new——ARCHITECTURE §5）。
type Deps struct {
	TXT *authorimport.Service
	// Writes 是媒体写入编排服务；生产组合根显式提供，缺省仅兼容隔离测试装配。
	Writes *mediawrite.Service
	// Conn 原始数据库连接（readyz 的 PingContext、事务兜底用）。
	Conn *sql.DB
	// Queries 是 sqlc 生成的类型安全查询集。
	Queries *db.Queries
	// ReadConn 可选只读数据库连接池（store.OpenReadOnly）；nil 时回落复用 Conn。
	ReadConn *sql.DB
	// ReadQueries 可选只读 sqlc 查询集；nil 时若 ReadConn 非空则自动构造，否则回落复用 Queries。
	ReadQueries *db.Queries
	// Bus 事件总线（SSE 的消息源；扫描进度/库变更经它推送）。
	Bus *events.Bus
	// Cfg 服务端配置（本层只读：缩略图数据目录等）。
	Cfg *config.Config
	// Thumbs 缩略图编排器（懒生成端点用）。
	Thumbs *thumbnail.Generator
	// Scanner 扫描器；nil 时落到 noScanner 占位。
	Scanner Scanner
	// SysStatus 系统快照采集函数（sysmon.Collector.Snapshot 的装配期适配，
	// 挂载点与版本号由 main 决定）；nil 时 /system/status 返回 503，
	// 与 noScanner 同语义：显式错误优于隐式 nil panic。
	SysStatus func(ctx context.Context) (sysmon.SystemStatus, error)
	// Backup 备份快照管理器（调度/轮转/文件管理在 backup 包）；nil 时
	// /backups* 四端点返回 503（与 SysStatus 同语义：显式优于隐式 panic）。
	Backup *backup.Manager
	// Metrics 是 Prometheus 文本输出 handler（sysmon.Default.Handler()）；
	// nil 时 /metrics 返回 503。
	Metrics http.HandlerFunc
	// MediaSecret 是媒体直链 HMAC 密钥（换密钥 = 吊销全部存量直链）。
	MediaSecret []byte
	// TokenTTL 直链有效期；<=0 用 DefaultTokenTTL。注意命名的 Token 指
	// 签名 URL 里的 exp 凭据，与 Bearer token 无关（Bearer 无过期时间，
	// 只有显式重置一条吊销路径）。
	TokenTTL time.Duration
	// Now 时钟注入（测试传固定时钟验证签名过期，不依赖真实时间 sleep）。
	Now func() time.Time
	// Logger 结构化日志；nil 用 slog.Default。
	Logger *slog.Logger
	// LogStore 结构化日志落盘与内存诊断存储（OBS-4）；nil 时 /system/logs 返回空列表且不计慢请求。
	LogStore *applog.RotatingStore
	// DiagBundles 客户端自动诊断包独立磁盘轮转存储（BL-DIAG-1）；nil 时 New 按 DataDir 自动构造或降级内存。
	DiagBundles *diagbundle.Store
	// Version 服务版本（SSE hello 帧回显）。
	Version string
	// Attach 上传挂靠编排服务（authorattach.Service，ADR-0019）；nil 时
	// New 内部用自身 Logger 构造缺省实例——Service 无外部依赖，缺省即
	// 生产实现，既有测试调用点零改动。
	Attach *authorattach.Service
	// Mirror 作者总表镜像写入器；nil 时同上构造缺省实例（尽力而为投影，
	// 失败只告警）。组合根（main）显式装配是规范形态（ADR-0019 DI 在 main）。
	Mirror *authorattach.MirrorWriter
	// AuthorEdit 作者编辑用例服务（authoredit.Service，Q1 事务下沉）：在
	// 单事务内编排 authorattach 原语并在提交成功后刷新镜像。nil 时 New
	// 内部用同源 Conn/Queries/Attach/Mirror/Now/Logger 构造缺省实例——
	// 服务只依赖注入的原语，缺省即生产实现，不创建第二套权威状态；
	// 生产 main 显式装配是规范形态。
	AuthorEdit      *authoredit.Service
	CreatorProfiles *creatorprofile.Service
	// Revision 库内容修订号服务（GET /api/v1/library/revision 与 bump 链
	// 的唯一读写通道，libraryrevision 包）；nil 时 New 内部用 deps.Queries
	// 构造缺省实例并引导基线——Service 只依赖 store，缺省即生产实现。
	Revision *libraryrevision.Service
	// Research 媒体研究流水线服务（internal/research，ADR-0053）；nil 时
	// New 内部按 deps.Cfg.Research 构造缺省实例（生产 main 显式装配）。
	Research *research.Service
	// AIAuth 独立 AI 客户端凭据（internal/aiauth，ADR-0057 P1）；nil 时
	// New 用同源 Conn/Queries/Now/Logger 构造并加载缺省实例——缺省即生产
	// 形态（表由 migration 0025 建立），不创建第二套凭据状态。
	AIAuth *aiauth.Service
	// BgBudget 进程内后台 I/O 让路调度器（Phase 4 D-08）：前台媒体/浏览接口无锁
	// 刷新 P0 活跃时间并透传给缩略图预热服务；nil 时跳过（隔离测试零影响）。
	BgBudget *bgbudget.Budget
	// HashBackfill 存量 SHA-256 后台补算器（Phase 5 P5-3）：供 /system/status 与
	// /system/hash-backfill 读取运行态；nil 时退化为只读 DB 统计（running=false）。
	HashBackfill *hashbackfill.Worker
	// PhashBackfill 感知哈希（dHash/pHash）后台补算器（Phase 6 P6-1）：供 /system/status、
	// /system/phash-backfill 与 /duplicates/similar 读取运行态；nil 时退化为只读统计。
	PhashBackfill *phashbackfill.Worker
}

// Server 实现 gen.ServerInterface，并持有跨 handler 共享的状态。
type Server struct {
	writes    *mediawrite.Service
	conn      *sql.DB
	q         *db.Queries
	readConn  *sql.DB
	readQ     *db.Queries
	bus       *events.Bus
	cfg       *config.Config
	thumbs    *thumbnail.Generator
	scanner   Scanner
	sysStatus func(ctx context.Context) (sysmon.SystemStatus, error)
	traffic   applicationTraffic
	backup    *backup.Manager
	metrics   http.HandlerFunc
	secret    []byte
	ttl       time.Duration
	now       func() time.Time
	logger    *slog.Logger
	logStore  *applog.RotatingStore

	authState        *authState
	authLimit        *authLimiter
	clientLogsMu     sync.Mutex
	clientLogsLimit  *clientLogLimiter
	diagBundles      *diagbundle.Store
	diagBundlesLimit *clientLogLimiter
	sse              *events.Handler
	scanStates       *scanStateMap // 库扫描态（内存跟踪；库表无此列，scanner 接线后回写）
	// recommendCache 推荐流响应缓存（recommend_cache.go，2026-09-18 性能批）。
	recommendCache     *recommendCache
	dailyShown         *recommendfeed.DailyShownWriter
	recommendPrefs     *recommendPrefsCache
	suggestionsCache   *weightedSuggestionsCache
	statsOverviewCache *statsOverviewCache
	facetsCache        *facetsCache
	allTagsCache       *allTagsCache
	// dirs 目录树缓存（dirs_cache.go，审计 R3 2026-09-20 性能批）。
	dirs *dirsCache
	// startedAt 进程装配时刻（≈启动时刻）：缩略图开机回填静默窗的时间基准
	//（thumbnail_warmup.go waitForBootQuietWindow）。
	startedAt time.Time
	// spa 是 Web SPA 构建产物处理器（nil = 静态目录不可用，回退内嵌验收页）。
	// topRouter 的免鉴权判定依赖它是否存在（见 topRouter.ServeHTTP 注释）。
	spa     *spaHandler
	handler http.Handler // New() 组装完成的完整路由（Handler() 返回它）
	// attach 上传挂靠编排服务（Deps.Attach 的落位；nil 兜底见 New）。
	attach *authorattach.Service
	// mirror 作者总表镜像写入器（Deps.Mirror 的落位）。
	mirror *authorattach.MirrorWriter
	// authorEdit 作者编辑用例服务（Deps.AuthorEdit 的落位）：作者管理/
	// 来源区/资产作者替换/词表预填的事务宿主（Q1 事务下沉）。
	authorEdit      *authoredit.Service
	creatorProfiles *creatorprofile.Service
	// rev 库内容修订号服务（Deps.Revision 的落位；handler 与 bump 链共用）。
	rev *libraryrevision.Service
	// research 媒体研究流水线服务（Deps.Research 的落位；默认关闭时仍存在，
	// 由 research.Service 自己回报 enabled=false）。
	research *research.Service
	// aiAuth 独立 AI 客户端凭据与审计（Deps.AIAuth 的落位；Bearer 分的
	// 第二类身份，scope 强制与写审计见 aiclient.go）。
	aiAuth *aiauth.Service
	// uploads 断点续传上传会话管理器（uploadsess 包，ADR-0028；New 内按
	// Cfg.DataDir 构造，时钟/日志与 Server 同源注入）。
	uploads *uploadsess.Manager
	// txt 为跨入口共用作者导入服务。
	txt           *authorimport.Service
	thumbWarmup   *thumbnailwarmup.Service
	bgBudget      *bgbudget.Budget
	hashBackfill  *hashbackfill.Worker
	phashBackfill *phashbackfill.Worker
	// instanceID 与 version 服务 GET /api/v1/instance（启动期一次性落库并缓存，无每次请求 DB 读）。
	instanceID string
	version    string
}

// New 组装 HTTP 服务。返回 *Server；main 用 Handler() 拿到带完整
// 路由与鉴权链的 http.Handler 交给 http.Server，同时保留 Server 上的
// 组装期钩子（如扫描适配器接 FinishScan）。
// 超函数警戒线（>100 行）理由：构造器直线装配（Deps 校验→默认值
// 兜底→子系统初始化→路由挂载），每子系统一段、无嵌套分支；拆分会把
// 半组装的 Server 状态跨函数传递。
// 装配顺序涵盖密钥/镜像/业务宿主/后台订阅，保留显式依赖，不另造容器状态。
func New(deps Deps) (*Server, error) {
	if deps.Conn == nil || deps.Queries == nil {
		return nil, errors.New("httpapi: Deps.Conn 与 Deps.Queries 必填")
	}
	if deps.Bus == nil {
		return nil, errors.New("httpapi: Deps.Bus 必填")
	}
	if deps.Cfg == nil {
		return nil, errors.New("httpapi: Deps.Cfg 必填")
	}
	if deps.Thumbs == nil {
		return nil, errors.New("httpapi: Deps.Thumbs 必填")
	}
	sc := deps.Scanner
	if sc == nil {
		sc = noScanner{}
	}
	ttl := deps.TokenTTL
	if ttl <= 0 {
		ttl = DefaultTokenTTL
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}
	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}
	attach := deps.Attach
	if attach == nil {
		attach = &authorattach.Service{Logger: logger}
	}
	mirror := deps.Mirror
	if mirror == nil {
		mirror = &authorattach.MirrorWriter{Logger: logger}
	}
	// 作者编辑用例缺省兜底：复用上面同源解析的 attach/mirror/logger/now，
	// 不另建第二套权威状态；生产 main 显式注入同一实例（ADR-0019 DI 在
	// main，缺省仅兼容既有隔离测试装配）。
	authorEdit := deps.AuthorEdit
	if authorEdit == nil {
		authorEdit = authoredit.New(authoredit.Options{
			Conn: deps.Conn, Queries: deps.Queries,
			Attach: attach, Mirror: mirror, Now: now, Logger: logger,
		})
	}
	rev := deps.Revision
	if rev == nil {
		rev = libraryrevision.NewService(deps.Queries, logger, now)
	}
	readConn := deps.ReadConn
	if readConn == nil {
		readConn = deps.Conn
	}
	readQ := deps.ReadQueries
	if readQ == nil {
		if deps.ReadConn != nil {
			readQ = db.New(deps.ReadConn)
		} else {
			readQ = deps.Queries
		}
	}
	s := &Server{
		conn:               deps.Conn,
		q:                  deps.Queries,
		readConn:           readConn,
		readQ:              readQ,
		bus:                deps.Bus,
		cfg:                deps.Cfg,
		thumbs:             deps.Thumbs,
		scanner:            sc,
		sysStatus:          deps.SysStatus,
		backup:             deps.Backup,
		metrics:            deps.Metrics,
		secret:             deps.MediaSecret,
		ttl:                ttl,
		now:                now,
		logger:             logger,
		logStore:           deps.LogStore,
		attach:             attach,
		mirror:             mirror,
		authorEdit:         authorEdit,
		rev:                rev,
		authState:          newAuthState(),
		authLimit:          newAuthLimiter(authRateLimitMax, authRateLimitWindow),
		clientLogsLimit:    newClientLogLimiter(clientLogsRatePerMinute, clientLogsRateBurst, clientLogsLimiterMaxKeys),
		diagBundles:        deps.DiagBundles,
		diagBundlesLimit:   newTokenBucketLimiter(float64(diagBundlesRatePerHour)/3600.0, diagBundlesRateBurst, diagBundlesLimiterMaxKeys),
		scanStates:         newScanStateMap(),
		recommendCache:     newRecommendCache(),
		dailyShown:         recommendfeed.NewDailyShownWriter(deps.Conn, logger),
		recommendPrefs:     newRecommendPrefsCache(now),
		suggestionsCache:   newWeightedSuggestionsCache(now),
		statsOverviewCache: newStatsOverviewCache(now),
		facetsCache:        newFacetsCache(now),
		allTagsCache:       newAllTagsCache(),
		dirs:               newDirsCache(now),
		startedAt:          now(),
	}
	if s.diagBundles == nil {
		bundleDir := ""
		if strings.TrimSpace(deps.Cfg.DataDir) != "" {
			bundleDir = filepath.Join(deps.Cfg.DataDir, filepath.FromSlash(diagbundle.DirRelPath))
		}
		bundleStore, bErr := diagbundle.NewStore(diagbundle.Options{
			Dir: bundleDir,
			Now: now,
		})
		if bErr != nil {
			logger.Warn("初始化自动诊断包目录存储失败，降级为内存存储", "err", bErr)
			bundleStore, _ = diagbundle.NewStore(diagbundle.Options{Now: now})
		}
		s.diagBundles = bundleStore
	}
	s.writes = deps.Writes
	s.creatorProfiles = deps.CreatorProfiles
	if s.creatorProfiles == nil {
		s.creatorProfiles = creatorprofile.New(deps.Conn, deps.Queries, now, logger)
	}
	s.bgBudget = deps.BgBudget
	s.hashBackfill = deps.HashBackfill
	s.phashBackfill = deps.PhashBackfill
	s.thumbWarmup = thumbnailwarmup.New(s.q, s.thumbs, logger, s.startedAt.Add(s.cfg.Thumbnail.WarmupDelay), s.bus)
	s.thumbWarmup.SetBudget(deps.BgBudget)
	if s.writes == nil {
		s.writes = mediawrite.New(mediawrite.Options{Conn: deps.Conn, Queries: deps.Queries,
			Bus: deps.Bus, Config: deps.Cfg, Thumbs: deps.Thumbs, Logger: logger, Now: now,
			Revision: rev, MoveFile: func(src, dst string) error { return moveFile(src, dst) },
			AttachAuthors: authorEdit.ReplaceAssetAuthors,
			Enrich: func(ctx context.Context, libraryID, assetID string) error {
				err := s.scanner.EnrichAsset(ctx, libraryID, assetID)
				if errors.Is(err, ErrScannerUnavailable) {
					return nil
				}
				return err
			}})
	}
	// 研究流水线缺省兜底：只依赖配置与日志，缺省即生产形态；sidecar 端点
	// 不合法会在构造期报错，宁可拒绝启动也不带病运行。
	s.research = deps.Research
	if s.research == nil {
		researchSvc, researchErr := research.New(research.Options{
			Config: deps.Cfg.Research, DataDir: deps.Cfg.DataDir, Logger: logger, Now: now,
		})
		if researchErr != nil {
			return nil, researchErr
		}
		s.research = researchSvc
	}
	// 独立 AI 客户端凭据缺省兜底：与其余 store 型服务同源，构造时完成
	// 一次内存加载（加载失败拒绝启动，避免所有 AI token 静默变 401）。
	s.aiAuth = deps.AIAuth
	if s.aiAuth == nil {
		aiSvc, aiErr := aiauth.New(aiauth.Options{
			Conn: deps.Conn, Queries: deps.Queries, Now: now, Logger: logger,
			RateLimitPerMinute: deps.Cfg.AI.RateLimitPerMinute,
			RateLimitBurst:     deps.Cfg.AI.RateLimitBurst,
		})
		if aiErr != nil {
			return nil, aiErr
		}
		s.aiAuth = aiSvc
	}
	s.txt = deps.TXT
	if s.txt == nil {
		s.txt = authorimport.New(deps.Conn, deps.Queries, now, logger)
	}
	if s.creatorProfiles.AfterSave == nil {
		s.creatorProfiles.AfterSave = func(ctx context.Context) {
			s.mirror.Refresh(ctx, s.q)
			s.publishLibraryChanged()
		}
	}

	s.uploads = s.writes.UploadSessions()
	// 服务重启后 Bearer token 仍有效：从库加载首行 token 哈希到内存
	//（SECURITY「鉴权设计」：库中只存哈希，明文 token 永不落库）。
	if err := s.authState.load(context.Background(), s.q); err != nil {
		return nil, err
	}
	// 库内容修订号基线引导：键缺失时以 COUNT(assets)+1 播种（幂等）。DB
	// 失败拒绝启动——与 authState.load 同语义：数据层没准备好，服务不该
	// 带着未知状态对外提供"跳过同步"的依据。
	if err := rev.EnsureBaseline(context.Background()); err != nil {
		return nil, err
	}
	// 服务实例身份持久化引导（GET /api/v1/instance，Phase 3 D-07）：首次生成
	// 随机 UUID v4 存入 kv_settings.instance_id，后续重启恒定返回同一标识。
	instanceID, err := store.EnsureInstanceID(context.Background(), deps.Conn)
	if err != nil {
		return nil, err
	}
	s.instanceID = instanceID
	s.version = strings.TrimSpace(deps.Version)
	if s.version == "" {
		s.version = buildinfo.Current().Display()
	}
	// 推荐流缓存失效主通道（2026-09-18 性能批二段）：订阅 library.changed——
	// watch 增量事件/手动扫描完成/上传入库/回收站/标签/整理/库开关全部经此
	// 事件汇出，一处订阅全覆盖（跨包触发走事件总线，AI_README 代码卫生约束
	// 7）。不发该事件的变更（点赞/收藏/导入/作者重建）保留各 handler 直接
	// 调用 invalidateRecommendCache。周期轮询扫描零变更时不发事件，缓存得以
	// 跨扫描存活。
	// 同一订阅顺带推进库内容修订号（revision.go bumpLibraryRevision）：
	// 扫描/watch/上传/回收站移入恢复等写入路径都发布 library.changed，在
	// 订阅侧自增一次即全量覆盖，scanner 等业务包零新增依赖（事件总线解耦）。
	if sub, err := s.bus.Subscribe(events.TopicLibraryChanged); err != nil {
		logger.Warn("推荐缓存失效订阅失败（仅影响缓存新鲜度，TTL 兜底）", "err", err)
	} else {
		safego.Go(logger, "库变更订阅", func() {
			for event := range sub.C {
				// 后台仅补齐尺寸不改变评分/集合或表示，避免触发全量推荐冷算和自唤醒回填。
				if event.LibraryChange != nil && event.LibraryChange.MetadataOnly {
					continue
				}
				s.invalidateRecommendCache()
				s.invalidateReadCaches()
				s.bumpLibraryRevision()
				if event.LibraryChange == nil {
					s.WarmupAfterScan()
				} else {
					s.thumbWarmup.NotifyAsset(event.LibraryChange.LibraryID, event.LibraryChange.AssetID)
				}
				s.writes.RefreshLibraryFileMetrics()
			}
		})
	}
	// SSE 连接数 gauge（OBSERVABILITY sse_connections）经 Option 回调注入：
	// events 包不感知 sysmon，装配期单点接线（绝对值 Set 语义在回调侧）。
	s.sse = events.NewHandler(deps.Bus, events.WithVersion(deps.Version),
		events.WithConnectionGauge(sysmon.Default.SetSSEConnections))

	// gen 生成的路由基于 Go 1.22+ 的 net/http 方法+通配符模式
	//（std-http-server 生成模式，见 gen/oapi-codegen.yaml），openapi
	// 路径已自带 /api/v1 与 /media 前缀，直接注册到根 ServeMux。
	mux := http.NewServeMux()
	api := gen.HandlerWithOptions(s, gen.StdHTTPServerOptions{
		BaseRouter: mux,
		// HTTP 请求指标与慢请求观察中间件：一处覆盖全部 gen 路由，行为与排除清单
		// 见 metrics_middleware.go 与 docs/OBSERVABILITY.md。
		Middlewares: []gen.MiddlewareFunc{newMetricsMiddlewareWithObserver(sysmon.Default, s.onSlowRequest)},
		// 绑定层错误（路径参数非法等）统一输出 Error JSON 而非裸文本，
		// 与三端 SDK 的错误反序列化约定一致。
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "请求参数不合法")
		},
	})
	// 极简验收页（免鉴权静态 HTML；页面内所有数据请求照常走 Bearer）。
	// SPA 优先（M2 起服务端随附托管 Web 构建产物）：web.static_dir 指向的
	// 目录存在且 index.html 可读时托管该目录（静态资源直发 + 前端路由
	// 回退 index.html）；目录缺失/不可用回退内嵌验收页（M1 行为不变——
	// 本机没有 dist 或未构建时服务不挂）。验收页另挂 /_debug/（SPA 可用
	// 时也可访问，serveIndex 见 page.go）。
	{
		dir := deps.Cfg.Web.StaticDir
		if dir != "" && !spaReady(dir) {
			// 相对路径默认依赖 server/ 工作目录；从其它目录启动时按
			// 可执行文件位置兜底，避免静默回退内嵌验收页（桌面端显示
			// M1 页的根因）。显式绝对路径不参与。
			if exe, err := os.Executable(); err == nil {
				resolved := resolveStaticDir(dir, filepath.Dir(exe))
				if resolved != dir {
					logger.Info("SPA 静态目录按可执行文件位置解析", "configured", dir, "resolved", resolved)
					dir = resolved
				}
			}
		}
		if spaReady(dir) {
			spa, err := newSPAHandler(dir, logger)
			if err != nil {
				// OpenRoot 失败（目录被并发删除/权限拒绝）：日志留痕并
				// 回退验收页，不因此拒绝启动。
				logger.Warn("SPA 静态目录初始化失败，回退内嵌验收页", "dir", dir, "err", err)
			} else {
				s.spa = spa
				mux.Handle("/", spa)
			}
		} else if dir != "" {
			logger.Info("未找到 Web 构建产物（web/dist），/ 使用内嵌验收页", "dir", dir)
		}
	}
	if s.spa == nil {
		// 无 SPA：M1 行为不变——/（mux 的 GET /{$} 精确匹配）与 /index.html
		// 都是验收页（topRouter 的免鉴权清单与这里双同步）。
		mux.HandleFunc("GET /{$}", serveIndex)
		mux.HandleFunc("GET /index.html", serveIndex)
	}
	// 验收页固定挂 /_debug/：调试入口不随 SPA 是否可用而变。
	mux.HandleFunc("GET /_debug/", serveIndex)
	// 根路径探针别名（运维探针，docker/k8s 惯例）：与协议面 /api/v1/healthz、
	// /api/v1/readyz 共用同一 handler，保证两边 200 + 同 body。别名不属于
	// API 协议面（openapi.yaml 只定义 /api/v1 前缀路径），docker-compose
	// healthcheck 与容器编排继续用根路径，三端 SDK 只看 /api/v1。
	mux.HandleFunc("GET /healthz", Healthz)
	mux.HandleFunc("GET /readyz", s.GetApiV1Readyz)
	// 中间件链（外→内）：流量统计 → 安全响应头 → Host 校验（DNS rebinding 防御，
	// 403 响应也带安全头）→ 鉴权分发 → 按需 gzip 压缩 → 写操作同步失效只读缓存。
	s.handler = s.traffic.wrap(securityHeaders(s.hostCheck(&topRouter{s: s, api: gzipMiddleware(s.cacheInvalidationMiddleware(api))})))
	return s, nil
}

// Handler 返回完整路由与鉴权链的 http.Handler。
func (s *Server) Handler() http.Handler { return s.handler }

func (s *Server) readQueries() *db.Queries {
	if s.readQ != nil {
		return s.readQ
	}
	return s.q
}

func (s *Server) readDB() *sql.DB {
	if s.readConn != nil {
		return s.readConn
	}
	return s.conn
}

// invalidateReadCaches 统一失效受媒体库/元数据/互动变更影响的只读内存缓存。
func (s *Server) invalidateReadCaches() {
	s.facetsCache.invalidateAll()
	s.statsOverviewCache.invalidate()
	s.suggestionsCache.invalidate()
	s.allTagsCache.invalidate()
}

// cacheInvalidationMiddleware 在 HTTP 写请求返回前同步失效对应的进程内只读缓存，
// 消除写后立刻重读与异步事件总线订阅之间的短暂窗口。
func (s *Server) cacheInvalidationMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			return
		}
		p := r.URL.Path
		switch {
		case p == "/api/v1/recommendations/prefs":
			s.recommendPrefs.invalidate()
		case p == "/api/v1/events/view":
			s.statsOverviewCache.invalidate()
			s.suggestionsCache.invalidate()
			s.facetsCache.invalidateDynamic()
		case strings.HasPrefix(p, "/api/v1/assets/") && strings.HasSuffix(p, "/like"):
			s.statsOverviewCache.invalidate()
			s.suggestionsCache.invalidate()
		case strings.HasPrefix(p, "/api/v1/assets/") && strings.HasSuffix(p, "/favorite"):
			s.statsOverviewCache.invalidate()
			s.suggestionsCache.invalidate()
			s.facetsCache.invalidateDynamic()
		case strings.HasPrefix(p, "/api/v1/auth/") || p == "/api/v1/client-logs" || strings.HasPrefix(p, "/api/v1/diagnostics/"):
			// 鉴权与日志诊断写入不影响媒体库读缓存。
		default:
			s.invalidateReadCaches()
		}
	})
}

// touchForeground 无锁记录 P0 前台活跃时间（D-08）；未装配调度器时零开销跳过。
func (s *Server) touchForeground() {
	if s.bgBudget != nil {
		s.bgBudget.TouchForeground()
	}
}

// SetScanner 在组装期替换扫描器实现（main 先 New 出 Server——因为适配器
// 需要 Server.FinishScan 钩子——再回填真扫描器，解除构造循环依赖）。
// 只应在启动阶段、开始服务前调用；并发请求期间换扫描器属未定义行为。
func (s *Server) SetScanner(sc Scanner) {
	if sc == nil {
		sc = noScanner{}
	}
	s.scanner = sc
}

// GetApiV1Readyz 就绪探针（协议面 GET /api/v1/readyz；根路径 /readyz 为
// 运维别名，共用本 handler）：检查数据库与存储可达/余量（SECURITY：探针不放行无鉴权
// 业务流量，只回答"依赖是否健康"）。
func (s *Server) GetApiV1Readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), readyzTimeout)
	defer cancel()
	if err := s.conn.PingContext(ctx); err != nil {
		writeErr(w, http.StatusServiceUnavailable, codeDbUnreachable, "数据库不可达")
		return
	}
	if err := s.writes.CheckStorage(ctx); err != nil {
		writeErr(w, http.StatusServiceUnavailable, codeStorageUnavailable, "存储目录不可用或剩余空间不足")
		return
	}
	w.Header().Set("Content-Type", contentTypeJSON)
	if _, err := w.Write([]byte(`{"status":"ready"}`)); err != nil {
		s.logger.WarnContext(r.Context(), "写出就绪探针响应失败", "error", err)
	}
}

// GetApiV1Healthz 存活探针（复用既有实现，语义见 healthz.go）。
func (s *Server) GetApiV1Healthz(w http.ResponseWriter, r *http.Request) {
	Healthz(w, r)
}

// GetApiV1Events 是 SSE 端点：直接代理 events 包的 Handler
// （http.HandlerFunc 天然兼容；连接上限/心跳/错误码语义全在那一侧）。
func (s *Server) GetApiV1Events(w http.ResponseWriter, r *http.Request) {
	s.sse.ServeHTTP(w, r)
}

// ShutdownSSE 通知所有活跃 SSE 长连接立即退出并拒绝后续新接入（幂等），
// 供组合根在 http.Server.Shutdown 之前调用，避免活跃 SSE 拖满关服超时。
func (s *Server) ShutdownSSE() {
	if s.sse != nil {
		s.sse.Shutdown()
	}
}

// CloseDailyShown 在 HTTP 停接后、数据库关闭前排空并关闭推荐展示计数异步写入器（幂等）。
func (s *Server) CloseDailyShown() {
	if s.dailyShown != nil {
		s.dailyShown.Close()
	}
}

func (s *Server) flushDailyShown() {
	if s.dailyShown != nil {
		s.dailyShown.Flush()
	}
}
