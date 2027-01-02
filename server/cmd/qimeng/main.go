// qimeng 是绮梦媒体库服务端入口。
//
// 组装：配置加载 → JSON 日志 → store（SQLite + 迁移）→ 事件总线 →
// 缩略图编排器 → httpapi（全部协议端点）→ 扫描器适配器 → 优雅退出。
// 依赖注入只在 main 发生，业务包之间不互相 new（ARCHITECTURE §5）。
package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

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
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/hashbackfill"
	"qimeng-media/server/internal/httpapi"
	"qimeng-media/server/internal/landiscovery"
	"qimeng-media/server/internal/libraryrevision"
	"qimeng-media/server/internal/mediawrite"
	"qimeng-media/server/internal/phashbackfill"
	"qimeng-media/server/internal/research"
	"qimeng-media/server/internal/safego"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
	"qimeng-media/server/internal/thumbnail"
)

// system/status 与 SSE hello 共用发布版本和编译期提交身份。
var version = buildinfo.Current().Display()

// shutdownTimeout 是优雅退出的最长等待时间。
// 为什么定 10s：覆盖慢客户端把响应读完 + 在途缩略图任务让出，
// 同时给容器编排（stop_grace_period: 30s）留出余量。
const shutdownTimeout = 10 * time.Second

// thumbCloseTimeout 约束关服时等待在途 ffmpeg 缩略图进程退出的独立短超时（8s）：
// 替代 thumbs.Close() 默认 60s frameTimeout，确保 HTTP(10s)+后台(10s)+缩略图(8s)≤28s 严格落入 30s 强杀窗内。
const thumbCloseTimeout = 8 * time.Second

// readHeaderTimeout 是客户端发完请求 header 的时间上限（Slowloris 防御：
// 恶意客户端"连接后慢慢滴 header"占住连接不做事，不设上限连接池会被
// 拖干）。只限 header、不限 body/响应体——大上传与大文件直链不受影响
// （见 main 内 http.Server 组装处"不能设全局 ReadTimeout"注释）。
// 与 shutdownTimeout 同值是两个独立决策（攻击防御上限 vs 优雅退出等待），
// 不是共享值，可各自调整。
const readHeaderTimeout = 10 * time.Second

// idleTimeout 是 keep-alive 空闲连接的最长保留时间（2026-10-17 加固）：
// 不设时 Go 对空闲连接几乎永久保活，局域网内可被大量静默连接占用 fd/内存。
// 只约束"两次请求之间"的空闲态，不切正在传输的大文件直链（那是活跃连接，
// 不进入 idle 计时）。
const idleTimeout = 120 * time.Second

// maxHeaderBytes 是请求 header 的字节上限（默认 1MB 过宽，2026-10-17 加固）：
// 本服务客户端只带 Authorization/UA 等少量 header，64KB 足够；
// 更小的上限降低恶意超长 header 的内存放大面（配合 readHeaderTimeout）。
const maxHeaderBytes = 64 << 10

// mediaSecretFile 是直链 HMAC 密钥的持久化文件名（DataDir 下）。
// 为什么落盘：密钥每次随机会让重启后全部存量直链立即失效（浏览器
// 已打开页面的图全裂）；持久化后"换密钥 = 吊销全部直链"的应急语义
// 也依然成立（删掉文件重启即换新）。
const mediaSecretFile = "media-secret"

// main 组合根：config→db→密钥→总线→监控→缩略图→httpapi→扫描器→serve
// 的直线装配。依赖注入只在 main 发生是模块边界的显式例外（ADR-0010
// depguard 红线的唯一豁免点），拆分会扩散组合根。
// 超函数警戒线（>100 行）理由：装配步骤顺序耦合（后者依赖前者产物），
// 无嵌套分支复杂度；优雅关闭的编排顺序（工作池→总线→库连接）属收尾
// 直线流的一部分，注释在原位。
func main() {
	// 临时 logger 兜底启动早期错误：真正的 JSON logger 要等配置加载完才能建，
	// 在此之前出错也得有地方可看（stderr 直写）。
	bootLogger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	// 本地管理子命令（ADR-0057：AI 客户端凭据管理不做 HTTP 端点，只在
	// 服务端本机执行；明文 token 只经 stdout 输出一次，绝不进日志）。
	if len(os.Args) > 1 && os.Args[1] == aiClientCommand {
		if err := runAIClientCommand(os.Args[2:], os.Stdout, bootLogger); err != nil {
			bootLogger.Error("AI 客户端管理失败", "error", err)
			os.Exit(1)
		}
		return
	}

	// 本地灾备恢复子命令（Phase 1 D-03：离线停服从 SQLite 快照恢复，不启 HTTP 服务）。
	if len(os.Args) > 1 && os.Args[1] == restoreSnapshotCommand {
		if err := runRestoreSnapshotCommand(os.Args[2:], os.Stdout, bootLogger); err != nil {
			bootLogger.Error("快照恢复失败", "error", err)
			os.Exit(1)
		}
		return
	}

	// 受控 sidecar 标签导入子命令（ADR-0060 / T-02：默认 dry-run，写入前校验完整性与热备快照）。
	if len(os.Args) > 1 && os.Args[1] == importTagSidecarCommand {
		if err := runImportTagSidecarCommand(os.Args[2:], os.Stdout, bootLogger); err != nil {
			bootLogger.Error("sidecar 标签导入失败", "error", err)
			os.Exit(1)
		}
		return
	}

	configPath := flag.String("config", "config.yaml", "配置文件路径（yaml，可不存在；环境变量始终优先于文件）")
	showVersion := flag.Bool("version", false, "输出构建身份 JSON 后退出；不加载配置、不创建数据目录")
	runHealthcheck := flag.Bool("healthcheck", false, "向本服务 /api/v1/healthz 发起轻量探活并按 0/1 退出（供容器 HEALTHCHECK 替代 curl）")
	healthcheckURL := flag.String("healthcheck-url", "", "显式指定 -healthcheck 探测 URL（缺省按配置端口访问 127.0.0.1:<port>/api/v1/healthz）")
	flag.Parse()
	if *showVersion {
		if err := json.NewEncoder(os.Stdout).Encode(buildinfo.Current()); err != nil {
			bootLogger.Error("输出构建身份失败", "error", err)
			os.Exit(1)
		}
		return
	}
	if *runHealthcheck {
		target := resolveHealthcheckURL(*healthcheckURL, *configPath)
		if err := runHealthcheckProbe(context.Background(), target); err != nil {
			bootLogger.Error("健康检查失败", "error", err)
			os.Exit(1)
		}
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		bootLogger.Error("加载配置失败", "error", err, "configPath", *configPath)
		os.Exit(1)
	}
	if err := configureLocalTimeZone(cfg.TimeZone); err != nil {
		bootLogger.Error("配置本地时区失败", "error", err)
		os.Exit(1)
	}

	logStore, logErr := applog.NewRotatingStore(applog.Options{
		LogDir: cfg.EffectiveLogDir(),
		Level:  cfg.SlogLevel(),
		Stdout: os.Stdout,
	})
	if logErr != nil {
		bootLogger.Warn("初始化结构化日志落盘失败，降级为仅 stdout 与内存缓冲", "error", logErr)
		logStore, _ = applog.NewRotatingStore(applog.Options{
			LogDir: "off",
			Level:  cfg.SlogLevel(),
			Stdout: os.Stdout,
		})
	}
	logger := slog.New(logStore)
	slog.SetDefault(logger)

	// SECURITY「开发模式」边界的启动期提醒：dev 免密登录等价于无凭据登录
	// 通道，而默认 listen ":8420" 绑定全部网卡（与 0.0.0.0 等价）——同网段
	// 任意设备都能换到 admin token。只提醒不阻止（本机开发脚本
	// 启动服务端.bat 的既定用法），生产/远程部署必须 auth_dev_mode=false
	// 或显式配回环地址（SECURITY.md 开发模式节 + 部署清单）。
	if cfg.AuthDevMode && !loopbackListen(cfg.Listen) {
		logger.Warn("auth_dev_mode 开启且监听地址非回环：免密登录通道暴露给整个局域网，仅限本机受信环境", "listen", cfg.Listen)
	}

	// DataDir 必须先就位（库文件/缩略图/密钥文件都落在它下面）。
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		logger.Error("创建数据目录失败", "error", err, "dataDir", cfg.DataDir)
		os.Exit(1)
	}

	dbPath := cfg.DbPath
	if dbPath == "" {
		dbPath = filepath.Join(cfg.DataDir, "qimeng.db")
	}
	conn, err := store.Open(dbPath)
	if err != nil {
		logger.Error("打开数据库失败", "error", err, "dbPath", dbPath)
		os.Exit(1)
	}
	if err := store.Migrate(conn); err != nil {
		logger.Error("数据库迁移失败", "error", err)
		os.Exit(1)
	}
	queries := db.New(conn)
	readConn, readErr := store.OpenReadOnly(dbPath)
	if readErr != nil {
		logger.Warn("打开只读数据库连接池失败，回落共用主连接池", "error", readErr, "dbPath", dbPath)
	}
	var readQueries *db.Queries
	if readConn != nil {
		readQueries = db.New(readConn)
	}

	// 显式本地维护请求只在扫描/监听启动前执行，不开放网络写入口。
	if requestPath := os.Getenv("QIMENG_UPLOAD_TIME_REPAIR_REQUEST"); requestPath != "" {
		if err := mediawrite.RepairUploadTimes(context.Background(), conn, requestPath, os.Getenv("QIMENG_UPLOAD_TIME_REPAIR_ARCHIVE")); err != nil {
			logger.Error("上传时间校正失败", "error", err)
			os.Exit(1)
		}
	}

	secret, err := loadOrCreateMediaSecret(cfg, logger)
	if err != nil {
		logger.Error("准备直链密钥失败", "error", err)
		os.Exit(1)
	}

	bus := events.NewBus(logger, events.DefaultBuffer)
	// 系统监控采集器尽早创建：startedAt 即进程启动近似时刻，CPU/网络
	// 的差分基线也从这里起算（见 sysmon.NewCollector 注释）。
	sysCollector := sysmon.NewCollector()
	// 后台 I/O 三级让路调度器（Phase 4 D-08）：P0 前台无锁记录、P1 缩略图预热降并发/退避、
	// P2 存量 SHA-256 补算限速让路；各子系统只读探针在构造后单点接线。
	ioBudget := bgbudget.New(bgbudget.Options{})
	// 缩略图配置接线：WarmupConcurrency（默认 2，机械盘友好）/LongSide（<=0 回落
	// SizeDefault=1024）在此从 config 传入 Generator（内部建池）。
	// FFmpegPath/FFprobePath 空时 Generator 内部回退裸命令名走 PATH 自动发现。
	thumbs := thumbnail.NewGenerator(cfg.DataDir, logger, thumbnail.Options{
		Workers:           cfg.Thumbnail.Workers,
		WarmupConcurrency: cfg.Thumbnail.WarmupConcurrency,
		LongSide:          cfg.Thumbnail.LongSide,
		FFmpegPath:        cfg.Thumbnail.FFmpegPath,
		FFprobePath:       cfg.Thumbnail.FFprobePath,
		HWAccel:           cfg.Thumbnail.HWAccel,
		BgBudget:          ioBudget,
	})
	ioBudget.SetThumbProbe(thumbs.HasPendingWork)

	// ffmpeg/ffprobe 启动期自检（告警不阻断）：缺失=既定降级形态，提前到部署
	// 当下暴露（M6 单机形态二进制投放错误时第一时间可见，不等首次调用）。
	ffBin, fpBin, ffErr, fpErr := thumbnail.CheckBinaries(cfg.Thumbnail.FFmpegPath, cfg.Thumbnail.FFprobePath)
	if ffErr != nil || fpErr != nil {
		logger.Warn("ffmpeg/ffprobe 自检未通过：缩略图/探测将降级运行（缩略图 404 占位、视频元数据留空、下次扫描自动重探）",
			"ffmpeg", ffBin, "ffmpegErr", ffErr,
			"ffprobe", fpBin, "ffprobeErr", fpErr,
			"hint", "检查二进制投放或 config thumbnail.ffmpeg_path/ffprobe_path")
	} else {
		logger.Info("ffmpeg/ffprobe 自检通过", "ffmpeg", ffBin, "ffprobe", fpBin)
	}

	// 备份调度参数三级裁决（kv 覆盖值 > env QIMENG_BACKUP_* > yaml > 默认，
	// 与 PUT /api/v1/backups/schedule 协议描述一致）：UI 保存过一次（kv 键
	// 存在且合法）则整体覆盖三键，env/yaml 对调度面不再生效；键不存在或值
	// 损坏回落启动配置（损坏不锁死调度，backup.ParseScheduleSetting 注释）。
	schedCfg := cfg.Backup
	if raw, err := queries.GetSetting(context.Background(), backup.SettingKey); err == nil {
		if ov, ok := backup.ParseScheduleSetting(raw); ok {
			schedCfg = config.BackupConfig{
				Enabled:   ov.Enabled,
				Interval:  time.Duration(ov.IntervalHours) * time.Hour,
				Retention: ov.Retention,
			}
			logger.Info("备份调度参数使用 UI 保存值（kv_settings 覆盖，env/yaml 三键不再生效）",
				"enabled", ov.Enabled, "intervalHours", ov.IntervalHours, "retention", ov.Retention)
		} else {
			logger.Warn("备份调度覆盖值不合法，回落启动配置（在维护页重新保存即可修复）", "key", backup.SettingKey)
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		logger.Warn("读取备份调度覆盖值失败，回落启动配置", "err", err)
	}

	// 备份热备管理器（任务Q 批B）：快照执行器 = store.VacuumInto 适配
	// （SQL 属 store 边界，backup 包不碰数据库）；成功回调接 sysmon 指标
	//（backup_last_success_timestamp，装配期单点接线，与 SSE gauge 同款）。
	// 手动触发端点无论 enabled 与否都可用（开关只管定时面）。
	backupMgr, err := backup.NewManager(backup.Options{
		Dir: filepath.Join(cfg.DataDir, backup.DirName),
		Snapshot: func(ctx context.Context, dest string) error {
			return store.VacuumInto(conn, dest)
		},
		Retention: schedCfg.Retention,
		Logger:    logger,
		OnSuccess: func(at time.Time) { sysmon.Default.SetBackupLastSuccess(float64(at.Unix())) },
	})
	if err != nil {
		logger.Error("组装备份管理器失败", "error", err)
		os.Exit(1)
	}

	// 真扫描器：同步实现 + 异步适配器（触发即返回，终态回写 Server）。
	// dataDir 传入做自噬防御（缩略图缓存是 webp 白名单格式，数据目录若被
	// 配置进库内绝不能扫进库）。探测函数注入 thumbs.ProbeVideo：扫描探测的
	// ffprobe 路径与缩略图管线同源（thumbnail.ffprobe_path 单点解析）。
	scan := scanner.New(queries, bus, logger, cfg.DataDir, thumbs.ProbeVideo)
	// 缩略图失效钩子接线：扫描重探测发现内容变更（size/mtime 变化）时删旧
	// 缓存，外部原地换文件后海报帧按新内容重建（生产装配单点，漏接线=
	// 缩略图陈旧不自愈，见 scanner.invalidateThumbs）。
	scan.SetThumbsInvalidator(thumbs.DeleteAssetThumbs)
	// 事务宿主接线：富化写入（资产+角色行）单资产单事务的 BeginTx 宿主，
	// 漏接线会退回逐语句 autocommit（中间态窗口回归，见 scanner.SetConn）。
	scan.SetConn(conn)
	// 独立回收站目录接线（QIMENG_TRASH_DIR）：扫描跳过该目录并从中读取恢复意图。
	scan.SetTrashDir(cfg.EffectiveTrashDir())
	// 扫描让路接线：前台活跃窗口内对新增/变更探测与搬家哈希温和退避让路 P0，
	// 保留扫描器五参构造函数签名稳定（与 SetConn 同款模式）。
	scan.SetBudget(ioBudget)
	ioBudget.SetScanProbe(scan.IsScanning)

	revisionService := libraryrevision.NewService(queries, logger, time.Now)
	// 作者编辑三服务显式装配（ADR-0019：DI 在 main）：attach/mirror 是无外部
	// 依赖的低层原语宿主，authorEdit 在单事务内组合它们承接作者编辑类用例
	//（Q1 事务下沉），供 mediawrite 初始入库绑定与 HTTP 共享同一实例。
	attachService := &authorattach.Service{Logger: logger}
	mirrorWriter := &authorattach.MirrorWriter{Logger: logger}
	authorEditService := authoredit.New(authoredit.Options{
		Conn: conn, Queries: queries, Attach: attachService, Mirror: mirrorWriter,
		Now: time.Now, Logger: logger,
	})
	writeService := mediawrite.New(mediawrite.Options{Conn: conn, Queries: queries, Bus: bus,
		Config: cfg, Thumbs: thumbs, Logger: logger, Now: time.Now, Enrich: scan.EnrichAsset,
		Revision: revisionService, AttachAuthors: authorEditService.ReplaceAssetAuthors,
		VideoProbe: func(ctx context.Context, absPath string) error {
			return filing.ProbeVideoContainerCompleteWithBin(ctx, cfg.Thumbnail.FFprobePath, absPath)
		}})
	// 启动崩溃意图恢复（Phase 4 D-10）：在扫描器与 HTTP 服务启动前同步收敛残留 in-flight
	// file_intents，常态为空表零开销；失败记告警并保留原件，不阻断服务启动。
	if report, err := writeService.RecoverFileIntents(context.Background()); err != nil {
		logger.Warn("启动恢复未完成文件意图失败（不影响启动，残留原件保留）", "error", err)
	} else if report.Total > 0 {
		logger.Info("启动恢复未完成文件意图完成",
			"total", report.Total, "resolved", report.Resolved,
			"cleanedStaging", report.CleanedStaging,
			"rolledBack", report.RolledBack, "skipped", report.Skipped)
	}
	txtService := authorimport.New(conn, queries, time.Now, logger)
	// P2 存量 SHA-256 后台单并发限速补算（Phase 4 D-08 / Phase 5 P5-3）：先构造并注入 HTTP
	// 以暴露实时进度，在信号上下文就绪后启动后台循环；进度查询启用 15s 短缓存，与感知哈希同口径，
	// 避免仪表盘 3s 轮询反复全表统计 assets。
	const backfillProgressCacheTTL = 15 * time.Second
	hashBackfill := hashbackfill.New(hashbackfill.Options{
		Conn:             conn,
		Budget:           ioBudget,
		RateMBps:         cfg.HashBackfill.RateMBps,
		BootDelay:        cfg.Thumbnail.WarmupDelay,
		ProgressCacheTTL: backfillProgressCacheTTL,
		Logger:           logger,
	})
	// P2 感知哈希（dHash/pHash）后台单并发补算（Phase 6 D-13）：仅经 os.Root(dataDir/thumbs)
	// 纯 Go 解码 1024px 缩略图，绝不重解码原件或启动 ffmpeg；进度查询启用 15s 短缓存降低轮询开销。
	phashBackfill := phashbackfill.New(phashbackfill.Options{
		Conn:             conn,
		DataDir:          cfg.DataDir,
		Thumbs:           thumbs,
		Budget:           ioBudget,
		RateMBps:         cfg.HashBackfill.RateMBps,
		BootDelay:        cfg.Thumbnail.WarmupDelay,
		ProgressCacheTTL: backfillProgressCacheTTL,
		Logger:           logger,
	})
	creatorProfiles := creatorprofile.New(conn, queries, time.Now, logger)
	// 媒体研究流水线（ADR-0053）：服务端 provider 网关 + 本机 Lens sidecar。
	// 默认关闭（嵌入式/Android 同样默认关闭，不新增监听面）；启用时 provider
	// 出口只走内建安全 HTTP 客户端（默认直连校验公网 IP，显式配置 provider_proxy
	// 时经该代理 fail-closed 转发），Lens 独立只转发给 loopback sidecar。
	// 端点、凭据或代理地址不合法均在构造期报错——与配置校验同口径，拒绝带病启动。
	researchService, err := research.New(research.Options{
		Config: cfg.Research, DataDir: cfg.DataDir, Logger: logger, Now: time.Now,
	})
	if err != nil {
		logger.Error("组装研究流水线失败", "error", err)
		os.Exit(1)
	}
	if cfg.Research.Enabled {
		logger.Info("媒体研究流水线已启用",
			"sidecar", cfg.Research.SidecarEndpoint != "",
			"lensPerHour", cfg.Research.LensPerHour,
			"lensPerDay", cfg.Research.LensPerDay,
			"providerPerMinute", cfg.Research.ProviderPerMinute)
	}
	diagBundleStore, diagErr := diagbundle.NewStore(diagbundle.Options{
		Dir: filepath.Join(cfg.DataDir, filepath.FromSlash(diagbundle.DirRelPath)),
		Now: time.Now,
	})
	if diagErr != nil {
		logger.Warn("初始化自动诊断包目录存储失败，降级为内存存储", "error", diagErr)
		diagBundleStore, _ = diagbundle.NewStore(diagbundle.Options{Now: time.Now})
	}
	apiSrv, err := httpapi.New(httpapi.Deps{
		CreatorProfiles: creatorProfiles,
		Revision:        revisionService, Writes: writeService, TXT: txtService,
		Conn:        conn,
		Queries:     queries,
		ReadConn:    readConn,
		ReadQueries: readQueries,
		Bus:         bus,
		Cfg:         cfg,
		Thumbs:      thumbs,
		Scanner:     nil, // 下面用真扫描器适配器覆盖（先建 Server 再接 FinishScan 钩子）
		SysStatus:   newSysStatusAdapter(sysCollector, queries, cfg.DataDir, version).snapshot,
		Metrics:     sysmon.Default.Handler(),
		Backup:      backupMgr,
		MediaSecret: secret,
		TokenTTL:    cfg.TokenTTL,
		Logger:      logger,
		LogStore:    logStore,
		DiagBundles: diagBundleStore,
		Version:     version,
		// 上传挂靠编排 + 作者总表镜像 + 作者编辑用例（ADR-0019：DI 在
		// main；三服务无额外外部依赖，缺省实例即生产实现，这里显式装配是
		// 规范形态）。
		Attach:        attachService,
		Mirror:        mirrorWriter,
		AuthorEdit:    authorEditService,
		Research:      researchService,
		BgBudget:      ioBudget,
		HashBackfill:  hashBackfill,
		PhashBackfill: phashBackfill,
	})
	if err != nil {
		logger.Error("组装 HTTP 服务失败", "error", err)
		os.Exit(1)
	}

	// signal.NotifyContext：Ctrl+C / SIGTERM 时 ctx 取消，主流程与全部后台任务同步进入优雅关闭。
	// 前移到富化自愈重算之前，使自愈与后续扫描/回填共用同一生命周期根。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 富化引擎版本自愈重算（DOMAIN_RULES §4）：引擎升级后存量资产的富化结果
	// 不会随扫描自然刷新（size+mtime 未变即跳过重 ingest），kv 版本标记落后
	// 时在后台对全部常规库重算一次。goroutine 起它是因为大库重算可能数十秒，
	// 不能阻塞监听启动；内嵌/桌面壳/NAS 各形态统一受益。返回错误在下方
	// goroutine 内单点记录。
	// 后台任务统一走 safego（panic 兜底）：单个任务崩溃只留错误日志，
	// 不终止整个服务进程（2026-10-17 可靠性加固）。
	selfHealDone := make(chan struct{})
	safego.Go(logger, "富化自愈重算", func() {
		defer close(selfHealDone)
		// 返回错误是这里唯一的失败信号（方法内部只记进度日志，个别错误
		// 路径不落日志），因此在此单点记录（Q6：后台任务错误明确单点，
		// 不依赖被调方留痕假设）。重算幂等，失败下个启动周期自然重试。
		if err := scan.SelfHealEnrichmentIfNeeded(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Warn("富化自愈重算失败（不影响启动，幂等可重试）", "error", err)
		}
	})
	apiSrv.SetScanner(newScannerAdapter(scan, queries, apiSrv, logger))
	// 推荐流缓存开机预热（2026-09-18 性能批二段）：后台预计算 App 首屏同键
	// 默认流（seed=1&limit=200），首条请求经单飞共享同一次计算
	apiSrv.StartRecommendPrewarm()

	handler := apiSrv.Handler()

	// 先原子绑定 HTTP 监听端口（支持按需自动回退至空闲随机端口），拿到真实监听地址后
	// 再启动局域网 UDP 发现（使 Android 自动发现广播真实端口）并写 runtime-endpoint.json。
	ln, actualListen, fellBack, listenErr := listenWithFallback(cfg.Listen, cfg.PortAutoFallback)
	if listenErr != nil {
		logger.Error("绑定 HTTP 监听地址失败", "listen", cfg.Listen, "autoFallback", cfg.PortAutoFallback, "error", listenErr)
		os.Exit(1)
	}
	actualPort := extractPort(actualListen)
	if fellBack {
		logger.Warn("首选监听端口不可用，已自动切换至空闲端口",
			"fallbackFrom", cfg.Listen, "listen", actualListen, "port", actualPort)
	}
	instanceID, err := store.EnsureInstanceID(context.Background(), conn)
	if err != nil {
		logger.Error("读取或初始化实例身份失败", "error", err)
		os.Exit(1)
	}
	ep := buildRuntimeEndpoint(os.Getpid(), actualPort, actualListen, instanceID, time.Now())
	if epErr := writeRuntimeEndpoint(cfg.DataDir, ep); epErr != nil {
		logger.Warn("写入运行时端点文件失败（不影响服务监听）", "file", runtimeEndpointFile, "error", epErr)
	}

	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	srv := &http.Server{
		Addr:    actualListen,
		Handler: handler,
		// 读超时只限 header：媒体直链依赖长连接与大响应体，
		// 不能设全局 ReadTimeout/WriteTimeout 一刀切掐掉大文件传输。
		// idleTimeout/maxHeaderBytes 见常量注释（2026-10-17 加固）。
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		// Go 1.24+ 原生同时支持 HTTP/1.1 与明文 HTTP/2（h2c），提升 Tailscale Serve /
		// Caddy / Nginx 反代及多路并发缩略图拉取复用效率。
		Protocols: protocols,
	}

	creatorDone := make(chan struct{})
	safego.Go(logger, "作者公开资料维护", func() { defer close(creatorDone); creatorProfiles.Run(ctx) })
	closeDiscovery, discoveryErr := landiscovery.Start(actualListen, logger)
	if discoveryErr != nil {
		logger.Warn("局域网发现不可用，仍可手动填写地址", "error", discoveryErr)
	} else {
		defer closeDiscovery()
	}
	writeService.StartLibraryMetrics(ctx)
	// 回填主管随进程取消；开机静默窗、变更通知及周期兜底由业务服务统一处理。
	apiSrv.StartThumbnailWarmup(ctx)
	subscribeHashBackfillWake(bus, hashBackfill, logger)
	safego.Go(logger, "存量 SHA-256 补算", func() { hashBackfill.Run(ctx) })
	subscribePhashBackfillWake(bus, phashBackfill, logger)
	safego.Go(logger, "感知哈希后台补算", func() { phashBackfill.Run(ctx) })

	// 动态管理库监听与轮询兜底；事件新增/删除/改名合并后整库对账，
	// 保留移动身份；后台全扫跨库串行，避免启动时争抢磁盘与大快照内存。
	scanDone := make(chan struct{})
	safego.Go(logger, "媒体库扫描调度", func() {
		defer close(scanDone)
		if err := scan.Start(ctx, scanner.BackgroundOptions{
			PollInterval: cfg.Scanner.PollInterval, WatchEnabled: cfg.Scanner.WatchEnabled,
		}); err != nil && ctx.Err() == nil {
			logger.Error("媒体库扫描调度退出", "err", err)
		}
	})

	// 定时快照调度（任务Q 批B 起；热生效参数 2026-10-03）：挂生命周期根并
	// 应用裁决后的三键（首个快照在一个间隔后触发；退出随 ctx 取消）。
	// enabled=false 时循环不启动，手动触发端点不受影响；运行期改参数走
	// PUT /api/v1/backups/schedule（热生效，经 ApplySchedule）。
	backupMgr.StartScheduling(ctx, schedCfg.Enabled, schedCfg.Interval, schedCfg.Retention)

	// 回收站到期清扫（DOMAIN_RULES §9，2026-09-22）：按 trash.sweep_interval
	// 周期物理清除超过 trash.retention_days 的条目并联动清缩略图
	//（退出随 ctx 取消；无 enabled 开关，见 StartTrashSweeper 注释）。
	apiSrv.StartTrashSweeper(ctx)

	// 断点续传上传会话过期清扫（ADR-0028）：无活动超 24h 的会话连同临时
	// 分片文件一起回收（退出随 ctx 取消；清扫不 bump 修订号——未产生资产）。
	apiSrv.StartUploadSweeper(ctx)

	// errCh 把 goroutine 里的监听错误传回主流程——不允许 err 悄悄丢失。
	errCh := make(chan error, 1)
	go func() {
		if fellBack {
			logger.Info("HTTP 服务启动", "listen", actualListen, "port", actualPort, "fallbackFrom", cfg.Listen)
		} else {
			logger.Info("HTTP 服务启动", "listen", actualListen, "port", actualPort)
		}
		// http.ErrServerClosed 是 Shutdown 的正常返回，不算故障。
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("HTTP 服务异常退出: %w", err)
		}
	}()

	select {
	case err := <-errCh:
		if rmErr := removeRuntimeEndpointIfOwner(cfg.DataDir, os.Getpid()); rmErr != nil {
			logger.Warn("清理运行时端点文件失败", "error", rmErr)
		}
		logger.Error("服务启动失败", "error", err)
		os.Exit(1)
	case <-ctx.Done():
		logger.Info("收到退出信号，开始优雅关闭")
	}

	// 先释放所有活跃 SSE 长连接并拒绝新接入，再停 HTTP 服务：
	// 避免有浏览器/App 连着 /api/v1/events 时每次正常关服都被拖满 shutdownTimeout。
	apiSrv.ShutdownSSE()
	shutdownHTTPServer(logger, srv, shutdownTimeout)

	// 先关闭推荐共享计算并排空异步 daily_shown 写入队列，再让 6 个无相互依赖的后台
	// 扫描/自愈/回填任务并发共享同一个新鲜 shutdownTimeout 收敛，随后在独立 8s 超时内
	// 收敛缩略图工作池（合计 ≤28s，严格落入容器 stop_grace_period=30s 强杀窗内），
	// 最后清理上传会话、事件总线、库指标与数据库连接。
	apiSrv.CloseRecommendCache()
	apiSrv.CloseDailyShown()
	waitAllWithTimeout(logger, shutdownTimeout,
		shutdownWaitTask{name: "作者公开资料维护", wait: waitDone(creatorDone)},
		shutdownWaitTask{name: "媒体库扫描调度", wait: waitDone(scanDone)},
		shutdownWaitTask{name: "富化自愈重算", wait: waitDone(selfHealDone)},
		shutdownWaitTask{name: "缩略图及图片尺寸回填", wait: apiSrv.WaitThumbnailWarmup},
		shutdownWaitTask{name: "存量 SHA-256 补算", wait: hashBackfill.Wait},
		shutdownWaitTask{name: "感知哈希后台补算", wait: phashBackfill.Wait},
	)
	thumbCloseCtx, thumbCloseCancel := context.WithTimeout(context.Background(), thumbCloseTimeout)
	if err := thumbs.CloseContext(thumbCloseCtx); err != nil {
		logger.Warn("缩略图工作池关闭超时（已取消在途任务，继续收尾）", "timeout", thumbCloseTimeout, "error", err)
	}
	thumbCloseCancel()
	// 在途上传会话与临时分片文件的关停清理（ADR-0028）：尽力而为，删不掉
	// 的遗留由下轮孤儿清理兜底；须在 HTTP 已 Shutdown（无在途 PATCH）后执行。
	apiSrv.CloseUploadSessions()
	bus.Close()
	writeService.CloseLibraryMetrics()
	if rmErr := removeRuntimeEndpointIfOwner(cfg.DataDir, os.Getpid()); rmErr != nil {
		logger.Warn("清理运行时端点文件失败", "error", rmErr)
	}
	if readConn != nil {
		if err := readConn.Close(); err != nil {
			logger.Error("关闭只读数据库连接池失败", "error", err)
		}
	}
	if err := conn.Close(); err != nil {
		logger.Error("关闭数据库失败", "error", err)
	}
	logger.Info("已完全退出")
	if err := logStore.Close(); err != nil {
		bootLogger.Warn("关闭结构化日志文件失败", "error", err)
	}
}

// shutdownHTTPServer 限时优雅关闭 HTTP 服务；遇未返回的长连接超时后记录告警并强制
// Close 剩余连接，确保后续工作池、上传分片、总线与数据库清理继续执行而不阻断退出。
func shutdownHTTPServer(logger *slog.Logger, srv *http.Server, timeout time.Duration) {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		if logger != nil {
			logger.Warn("优雅关闭超时，强制断开剩余连接后继续清理", "error", err)
		}
		if cerr := srv.Close(); cerr != nil && logger != nil {
			logger.Warn("强制关闭 HTTP 服务失败", "error", cerr)
		}
	}
}

// shutdownWaitTask 描述关服阶段需要限时等待退出的单个后台任务。
type shutdownWaitTask struct {
	name string
	wait func(context.Context) error
}

// waitAllWithTimeout 为一组相互独立的后台任务分配同一个新鲜超时上下文并发等待退出：
// 单个任务超时或失败仅独立记 Warn 不阻塞其他任务，避免多任务串行叠加突破容器 30s 强杀预算，
// 也防止复用已过期的关服上下文。
func waitAllWithTimeout(logger *slog.Logger, timeout time.Duration, tasks ...shutdownWaitTask) {
	waitCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	var wg sync.WaitGroup
	for _, task := range tasks {
		if task.wait == nil {
			continue
		}
		wg.Add(1)
		go func(t shutdownWaitTask) {
			defer wg.Done()
			if err := t.wait(waitCtx); err != nil && logger != nil {
				logger.Warn("等待后台任务退出超时或失败", "task", t.name, "error", err)
			}
		}(task)
	}
	wg.Wait()
}

// waitDone 将完成通知通道适配为 waitAllWithTimeout 所需的上下文等待函数。
func waitDone(done <-chan struct{}) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// loopbackListen 判断监听地址是否只绑回环（SECURITY 开发模式边界提醒的
// 判定输入）：host 为空 = 全部网卡（等价 0.0.0.0/[::]），不算回环；
// 无法解析的地址按不安全处理。
func loopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// loadOrCreateMediaSecret 取直链 HMAC 密钥：配置显式指定 > DataDir 下
// 的密钥文件（无则生成 32 字节随机并以 0600 落盘）。
func loadOrCreateMediaSecret(cfg *config.Config, logger *slog.Logger) ([]byte, error) {
	if cfg.MediaSecret != "" {
		return []byte(cfg.MediaSecret), nil
	}
	path := filepath.Join(cfg.DataDir, mediaSecretFile)
	if b, err := os.ReadFile(path); err == nil && len(b) >= 32 {
		return b, nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("读取直链密钥文件 %s: %w", path, err)
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("生成直链密钥: %w", err)
	}
	hexKey := []byte(hex.EncodeToString(buf))
	// 0600：密钥文件只有服务进程可读（同机其他用户不可窥探）。
	if err := os.WriteFile(path, hexKey, 0o600); err != nil {
		return nil, fmt.Errorf("持久化直链密钥 %s: %w", path, err)
	}
	logger.Info("已生成新的直链签名密钥（旧直链若有则全部失效）", "file", mediaSecretFile)
	return hexKey, nil
}
