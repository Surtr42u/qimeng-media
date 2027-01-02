// Package mediawrite 编排媒体写入的文件、事务、富化、事件和指标。
// 不依赖 HTTP/生成协议类型；参数/响应映射由 httpapi 负责，生产依赖在 main 装配。
package mediawrite

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"qimeng-media/server/internal/config"
	"qimeng-media/server/internal/events"
	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/libraryrevision"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store/db"
	"qimeng-media/server/internal/sysmon"
	"qimeng-media/server/internal/thumbnail"
	"qimeng-media/server/internal/uploadsess"
)

const (
	defaultIngestStabilityFreshWindow = 2 * time.Second
	defaultIngestStabilityProbeDelay  = 250 * time.Millisecond
)

// Options 是生产组合根的显式依赖；测试可注入时钟和富化函数。
type Options struct {
	Conn     *sql.DB
	Queries  *db.Queries
	Bus      *events.Bus
	Config   *config.Config
	Thumbs   *thumbnail.Generator
	Logger   *slog.Logger
	Now      func() time.Time
	Enrich   func(context.Context, string, string) error
	Revision *libraryrevision.Service
	MoveFile func(string, string) error
	// IngestRename 是本机直接入库的同卷 rename 原语（默认 os.Rename）；
	// 隔离测试注入 EXDEV 使流程走「复制+摘要校验」分支。
	IngestRename func(string, string) error
	// RenameFile 仅在已打开的库根内改名；隔离测试可注入失败，生产用 filing.RenameInRoot。
	RenameFile func(*os.Root, string, string) error
	// AttachAuthors 供本机入库初始元数据绑定常规作者（由组合根注入 authoredit.ReplaceAssetAuthors，
	// 保持 mediawrite 与 authoredit 之间单向解耦）。
	AttachAuthors func(ctx context.Context, assetID string, authorIDs, newAuthorNames []string) error
	// IngestStabilityFreshWindow 本机入库源文件最近修改视为可能仍在写入的判定窗口（默认 2s；<0 禁用）。
	IngestStabilityFreshWindow time.Duration
	// IngestStabilityProbeDelay 命中新近修改窗口后二次 Lstat 复核的等待间隔（默认 250ms）。
	IngestStabilityProbeDelay time.Duration
	// VideoProbe 可选视频容器深度完整性校验（生产在 main 装配 ffprobe；单测默认 nil 不启外部进程）。
	VideoProbe func(ctx context.Context, absPath string) error
}

// Service 持有写入流程依赖，不持有请求/协议对象或第二份业务数据。
type Service struct {
	uploadGates                [uploadGateCount]sync.Mutex // 不持库锁等待网络收流。
	conn                       *sql.DB
	q                          *db.Queries
	bus                        *events.Bus
	cfg                        *config.Config
	thumbs                     *thumbnail.Generator
	logger                     *slog.Logger
	now                        func() time.Time
	enrich                     func(context.Context, string, string) error
	uploads                    *uploadsess.Manager
	revision                   *libraryrevision.Service
	moveFile                   func(string, string) error
	customMoveFile             bool
	ingestRename               func(string, string) error
	libraryMetrics             *libraryMetricsRefresher
	renameFile                 func(*os.Root, string, string) error
	attachAuthors              func(context.Context, string, []string, []string) error
	ingestStabilityFreshWindow time.Duration
	ingestStabilityProbeDelay  time.Duration
	videoProbe                 func(context.Context, string) error
}

func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Revision == nil {
		opts.Revision = libraryrevision.NewService(opts.Queries, opts.Logger, opts.Now)
	}
	customMove := opts.MoveFile != nil
	if opts.MoveFile == nil {
		opts.MoveFile = filing.MoveFile
	}
	if opts.IngestRename == nil {
		opts.IngestRename = os.Rename
	}
	if opts.RenameFile == nil {
		opts.RenameFile = filing.RenameInRoot
	}
	freshWindow := opts.IngestStabilityFreshWindow
	if freshWindow == 0 {
		freshWindow = defaultIngestStabilityFreshWindow
	}
	probeDelay := opts.IngestStabilityProbeDelay
	if probeDelay == 0 {
		probeDelay = defaultIngestStabilityProbeDelay
	}
	manager := uploadsess.New(opts.Config.DataDir, opts.Now, opts.Logger)
	manager.SetLimits(uploadsess.Limits{MaxSessions: opts.Config.Upload.MaxSessions, MaxReservedBytes: opts.Config.Upload.MaxTempBytes})
	service := &Service{conn: opts.Conn, q: opts.Queries, bus: opts.Bus, cfg: opts.Config,
		thumbs: opts.Thumbs, logger: opts.Logger, now: opts.Now, enrich: opts.Enrich,
		uploads: manager, revision: opts.Revision,
		moveFile: opts.MoveFile, customMoveFile: customMove, ingestRename: opts.IngestRename,
		renameFile: opts.RenameFile, attachAuthors: opts.AttachAuthors,
		ingestStabilityFreshWindow: freshWindow, ingestStabilityProbeDelay: probeDelay,
		videoProbe: opts.VideoProbe}
	service.libraryMetrics = newLibraryMetricsRefresher(service.refreshLibraryFileMetrics, opts.Logger)
	return service
}

func (s *Service) bumpLibraryRevision() { s.revision.Advance() }

func (s *Service) rollback(tx *sql.Tx, operation string) {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		s.logger.Warn("回滚媒体事务失败", "operation", operation, "err", err)
	}
}

// UploadSessions 供单步会话读写适配和生命周期管理共享同一个注册表。
func (s *Service) UploadSessions() *uploadsess.Manager { return s.uploads }

// trashRootDir 返回当前生效的回收站根目录（优先 Trash.Dir / QIMENG_TRASH_DIR，缺省 DataDir/trash）。
func (s *Service) trashRootDir() string {
	if s.cfg == nil {
		return ""
	}
	return s.cfg.EffectiveTrashDir()
}

func (s *Service) enrichAsset(ctx context.Context, libraryID, assetID string) error {
	if s.enrich == nil {
		return nil
	}
	return s.enrich(ctx, libraryID, assetID)
}

// PublishLibraryChanged 广播统一变更信号，客户端刷新及修订号订阅保持原语义。
func (s *Service) PublishLibraryChanged(scopes ...events.LibraryChangeScope) {
	event := events.Event{Topic: events.TopicLibraryChanged}
	if len(scopes) > 0 {
		event.LibraryChange = &scopes[0]
	}
	if err := s.bus.Publish(event); err != nil {
		s.logger.Warn("发布库变更事件失败", "err", err)
	}
}

// RefreshLibraryFileMetrics 仅标脏；成功业务不再同步等待全库计数。
func (s *Service) RefreshLibraryFileMetrics() { s.libraryMetrics.notify() }

func (s *Service) refreshLibraryFileMetrics(ctx context.Context) error {
	rows, err := s.q.CountAllLibrariesMedia(ctx)
	if err != nil {
		return err
	}

	var image, video int64
	for _, row := range rows {
		switch row.MediaType {
		case scanner.MediaTypeImage, scanner.MediaTypeAnimatedImage:
			image += row.Cnt
		case scanner.MediaTypeVideo:
			video += row.Cnt
		}
	}
	sysmon.Default.SetLibraryFiles(sysmon.FileImage, image)
	sysmon.Default.SetLibraryFiles(sysmon.FileVideo, video)
	return nil
}

// CleanupMoveResidue 只清理由失败移动创建的半截副本，完整副本宁留勿删。
func (s *Service) CleanupMoveResidue(src, dst string) {
	if err := filing.RemovePartialCopy(src, dst); err != nil {
		s.logger.Warn("MoveFile 失败后清理目标端半截文件失败（可能残留）", "src", src, "dst", dst, "err", err)
	}
}

// moveBetweenRoots 在双 os.Root 安全约束下执行跨根移动；生产默认走 filing.MoveFileBetweenRoots，
// 测试注入 Options.MoveFile 时保留前置双根预检并委托注入钩子以覆盖失败注入场景。
func (s *Service) moveBetweenRoots(srcRoot *os.Root, srcRel string, dstRoot *os.Root, dstRel string) error {
	if !s.customMoveFile {
		return filing.MoveFileBetweenRoots(srcRoot, srcRel, dstRoot, dstRel, nil)
	}
	srcAbs, dstAbs, err := filing.ValidateCrossRootMoveEndpoints(srcRoot, srcRel, dstRoot, dstRel)
	if err != nil {
		return err
	}
	return s.moveFile(srcAbs, dstAbs)
}

func (s *Service) cleanupMoveResidueBetweenRoots(srcRoot *os.Root, srcRel string, dstRoot *os.Root, dstRel string) {
	if err := filing.RemovePartialCopyBetweenRoots(srcRoot, srcRel, dstRoot, dstRel); err != nil {
		s.logger.Warn("双根移动失败后清理目标端半截文件失败（可能残留）", "src", srcRel, "dst", dstRel, "err", err)
	}
}

// probeVideoComplete 在配置了可选视频探针（生产为 ffprobe，单测默认 nil）时对已落盘视频执行深度容器校验；
// 除调用方 ctx 主动取消与探测超时（filing.ErrVideoProbeTimeout）外，其余探测失败映射为 filing.ErrIncompleteMedia。
func (s *Service) probeVideoComplete(ctx context.Context, filePath string) error {
	if s.videoProbe == nil {
		return nil
	}
	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return &filing.IncompleteMediaError{Format: "video", Reason: "视频探测路径无效"}
	}
	if err := s.videoProbe(ctx, absPath); err != nil {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, filing.ErrVideoProbeTimeout) {
			return err
		}
		if errors.Is(err, filing.ErrIncompleteMedia) {
			return err
		}
		return &filing.IncompleteMediaError{Format: "video", Reason: err.Error()}
	}
	return nil
}
