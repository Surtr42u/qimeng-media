package applog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultMaxFileBytes 是单个 jsonl 日志文件的轮转体积上限（10 MiB）。
	DefaultMaxFileBytes int64 = 10 << 20
	// DefaultMaxFiles 是日志目录内最多保留的 jsonl 文件份数（7 份 × 10 MiB ≤ 70 MiB）。
	DefaultMaxFiles = 7
	// DefaultMemoryCapacity 是内存环形缓冲保留的最近脱敏日志条数上限。
	DefaultMemoryCapacity = 500
	// DefaultQueryLimit 是日志查询未指定 limit 时的默认返回条数。
	DefaultQueryLimit = 100
	// MaxQueryLimit 是单次日志查询允许返回的最大条数。
	MaxQueryLimit = 500
	// RecentStatsWindow 是 recentErrors 与 recentSlowRequests 的滚动统计窗口（15 分钟）。
	RecentStatsWindow = 15 * time.Minute
	// SlowRequestThreshold 是慢请求统计与日志记录的耗时门槛（1 秒）。
	SlowRequestThreshold = time.Second

	logFilePrefix        = "qimeng-"
	logFileSuffix        = ".jsonl"
	logDirPerm           = 0o755
	logFilePerm          = 0o600
	maxEventRingCap      = 2048
	maxDiskScanLines     = 20000
	maxScannerLine       = 256 << 10 // 单行日志最大扫描缓冲（256 KiB）
	rotateInitialBackoff = 5 * time.Second
	rotateMaxBackoff     = 5 * time.Minute
)

// Options 配置结构化日志落盘与内存诊断存储。
type Options struct {
	// LogDir 是 jsonl 日志落盘目录；为空或 "off"（大小写不敏感）时仅写 stdout 与内存缓冲。
	LogDir string
	// Level 是最低记录级别；nil 默认 slog.LevelInfo。
	Level slog.Leveler
	// Stdout 是标准输出目标；nil 表示不写 stdout（便于隔离测试；生产显式传 os.Stdout）。
	Stdout io.Writer
	// MaxFileBytes 单文件轮转字节上限；<=0 使用 DefaultMaxFileBytes（10 MiB）。
	MaxFileBytes int64
	// MaxFiles 最多保留的轮转文件份数；<=0 使用 DefaultMaxFiles（7）。
	MaxFiles int
	// MemoryCapacity 内存环形缓冲容量；<=0 使用 DefaultMemoryCapacity（500）。
	MemoryCapacity int
	// Now 时钟注入；nil 使用 time.Now。
	Now func() time.Time
}

// Entry 是单条脱敏后的结构化 JSON 日志条目（落盘 jsonl 与只读查询共用同一结构）。
type Entry struct {
	Time      time.Time         `json:"time"`
	Level     string            `json:"level"`
	Msg       string            `json:"msg"`
	RequestID string            `json:"requestId,omitempty"`
	Attrs     map[string]string `json:"attrs,omitempty"`
}

// QueryFilter 是只读日志查询条件（全部字段可选）。
type QueryFilter struct {
	Level string
	Since *time.Time
	Until *time.Time
	Query string
	Limit int
}

// QueryResult 是日志查询结果（Items 按时间新→旧排列，恒非 nil）。
type QueryResult struct {
	Items              []Entry
	TotalMatched       int
	FileLoggingEnabled bool
}

// RotatingStore 实现 slog.Handler，同时承担 stdout 输出、按日/按大小轮转落盘
// （qimeng-YYYYMMDD.jsonl）、内存环形缓冲查询以及最近错误/慢请求窗口统计。
type RotatingStore struct {
	level          slog.Leveler
	stdout         io.Writer
	logDir         string
	maxFileBytes   int64
	maxFiles       int
	memoryCapacity int
	now            func() time.Time
	customClock    bool

	mu               sync.Mutex
	diskMu           sync.RWMutex // 隔离磁盘回读与轮转 Rename / 清理 Remove，避免 Windows 共享冲突
	fileEnabled      bool
	activeDay        string
	activeFile       *os.File
	activeBytes      int64
	rotateSeq        int
	renameFile       func(oldpath, newpath string) error
	rotateRetryAfter time.Time
	rotateBackoff    time.Duration
	diskReadCount    atomic.Int64

	ring        []Entry
	ringHead    int
	ringSize    int
	ringWrapped bool

	recentErrors []time.Time
	recentSlow   []time.Time
}

// boundHandler 承载 slog.Handler 的 WithAttrs / WithGroup 派生视图，共享底层 RotatingStore。
type boundHandler struct {
	store  *RotatingStore
	attrs  []slog.Attr
	groups []string
}

// NewRotatingStore 创建结构化 JSON 日志存储与处理器；配置目录时自动创建并清理超限旧文件。
func NewRotatingStore(opts Options) (*RotatingStore, error) {
	level := opts.Level
	if level == nil {
		level = slog.LevelInfo
	}
	maxBytes := opts.MaxFileBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFileBytes
	}
	maxFiles := opts.MaxFiles
	if maxFiles <= 0 {
		maxFiles = DefaultMaxFiles
	}
	memCap := opts.MemoryCapacity
	if memCap <= 0 {
		memCap = DefaultMemoryCapacity
	}
	customClock := opts.Now != nil
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	dir := strings.TrimSpace(opts.LogDir)
	if strings.EqualFold(dir, "off") {
		dir = ""
	}
	s := &RotatingStore{
		level:          level,
		stdout:         opts.Stdout,
		logDir:         dir,
		maxFileBytes:   maxBytes,
		maxFiles:       maxFiles,
		memoryCapacity: memCap,
		now:            now,
		customClock:    customClock,
		renameFile:     os.Rename,
		ring:           make([]Entry, memCap),
	}
	if dir != "" {
		if err := os.MkdirAll(dir, logDirPerm); err != nil {
			return nil, fmt.Errorf("applog: 创建日志目录失败: %w", err)
		}
		s.fileEnabled = true
		s.pruneOldFilesLocked()
	}
	return s, nil
}

// FileLoggingEnabled 报告结构化日志落盘轮转是否已启用。
func (s *RotatingStore) FileLoggingEnabled() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fileEnabled
}

// Enabled 实现 slog.Handler。
func (s *RotatingStore) Enabled(_ context.Context, level slog.Level) bool {
	return level >= s.level.Level()
}

// WithAttrs 实现 slog.Handler。
func (s *RotatingStore) WithAttrs(attrs []slog.Attr) slog.Handler {
	return (&boundHandler{store: s}).WithAttrs(attrs)
}

// WithGroup 实现 slog.Handler。
func (s *RotatingStore) WithGroup(name string) slog.Handler {
	return (&boundHandler{store: s}).WithGroup(name)
}

// Handle 实现 slog.Handler。
func (s *RotatingStore) Handle(_ context.Context, r slog.Record) error {
	return s.handleRecord(r, nil, nil)
}

func (h *boundHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.store.Enabled(ctx, level)
}

func (h *boundHandler) Handle(_ context.Context, r slog.Record) error {
	return h.store.handleRecord(r, h.attrs, h.groups)
}

func (h *boundHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	next := make([]slog.Attr, len(h.attrs), len(h.attrs)+len(attrs))
	copy(next, h.attrs)
	next = append(next, attrs...)
	return &boundHandler{store: h.store, attrs: next, groups: h.groups}
}

func (h *boundHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := make([]string, len(h.groups), len(h.groups)+1)
	copy(next, h.groups)
	next = append(next, name)
	return &boundHandler{store: h.store, attrs: h.attrs, groups: next}
}

func (s *RotatingStore) handleRecord(r slog.Record, preset []slog.Attr, groups []string) error {
	ts := r.Time
	if s.customClock || ts.IsZero() {
		ts = s.now()
	}
	ts = ts.UTC()
	entry := buildRedactedEntry(ts, r, preset, groups)
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stdout != nil {
		_, _ = s.stdout.Write(line)
	}
	if s.fileEnabled {
		s.writeFileLocked(ts, line)
	}
	s.appendRingLocked(entry)
	if r.Level >= slog.LevelError {
		s.recentErrors = appendWindowEvent(s.recentErrors, ts, s.now().UTC())
	}
	return nil
}

func buildRedactedEntry(ts time.Time, r slog.Record, preset []slog.Attr, groups []string) Entry {
	entry := Entry{
		Time:  ts,
		Level: normalizeLevel(r.Level),
		Msg:   RedactString(r.Message),
	}
	prefix := ""
	if len(groups) > 0 {
		prefix = strings.Join(groups, ".") + "."
	}
	attrs := make(map[string]string)
	collect := func(a slog.Attr) {
		collectAttr(attrs, &entry.RequestID, prefix, a)
	}
	for _, a := range preset {
		collect(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		collect(a)
		return true
	})
	if len(attrs) > 0 {
		entry.Attrs = attrs
	}
	return entry
}

func collectAttr(dst map[string]string, reqID *string, prefix string, a slog.Attr) {
	if a.Equal(slog.Attr{}) {
		return
	}
	val := a.Value.Resolve()
	key := prefix + a.Key
	if val.Kind() == slog.KindGroup {
		subPrefix := prefix
		if a.Key != "" {
			subPrefix = key + "."
		}
		for _, sub := range val.Group() {
			collectAttr(dst, reqID, subPrefix, sub)
		}
		return
	}
	if key == "" {
		return
	}
	if strings.EqualFold(a.Key, "requestId") || strings.EqualFold(a.Key, "request_id") {
		if id := strings.TrimSpace(RedactAttrString(a.Key, val)); id != "" && *reqID == "" {
			*reqID = id
			return
		}
	}
	dst[key] = RedactAttrString(key, val)
}

func normalizeLevel(level slog.Level) string {
	switch {
	case level >= slog.LevelError:
		return "error"
	case level >= slog.LevelWarn:
		return "warn"
	case level >= slog.LevelInfo:
		return "info"
	default:
		return "debug"
	}
}

func (s *RotatingStore) appendRingLocked(entry Entry) {
	if s.memoryCapacity <= 0 {
		return
	}
	idx := (s.ringHead + s.ringSize) % s.memoryCapacity
	if s.ringSize == s.memoryCapacity {
		s.ring[s.ringHead] = entry
		s.ringHead = (s.ringHead + 1) % s.memoryCapacity
		s.ringWrapped = true
		return
	}
	s.ring[idx] = entry
	s.ringSize++
}

func (s *RotatingStore) writeFileLocked(ts time.Time, line []byte) {
	day := ts.Local().Format("20060102")
	if s.activeFile == nil || s.activeDay != day {
		s.rotateRetryAfter = time.Time{}
		s.rotateBackoff = 0
		if err := s.openActiveFileLocked(day); err != nil {
			return
		}
		s.pruneOldFilesLocked()
	}
	if s.activeBytes > 0 && s.activeBytes+int64(len(line)) > s.maxFileBytes {
		now := s.now()
		if s.rotateRetryAfter.IsZero() || !now.Before(s.rotateRetryAfter) {
			if err := s.rotateCurrentFileLocked(day, ts); err != nil {
				return
			}
		}
	}
	if s.activeFile == nil {
		return
	}
	n, err := s.activeFile.Write(line)
	if err == nil {
		s.activeBytes += int64(n)
	}
}

func (s *RotatingStore) openActiveFileLocked(day string) error {
	if s.activeFile != nil {
		_ = s.activeFile.Close()
		s.activeFile = nil
		s.activeBytes = 0
	}
	path := filepath.Join(s.logDir, logFilePrefix+day+logFileSuffix)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, logFilePerm)
	if err != nil {
		return err
	}
	var size int64
	if info, statErr := f.Stat(); statErr == nil {
		size = info.Size()
	}
	s.activeFile = f
	s.activeDay = day
	s.activeBytes = size
	return nil
}

func (s *RotatingStore) rotateCurrentFileLocked(day string, ts time.Time) error {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()

	if s.activeFile != nil {
		_ = s.activeFile.Close()
		s.activeFile = nil
		s.activeBytes = 0
	}
	src := filepath.Join(s.logDir, logFilePrefix+day+logFileSuffix)
	s.rotateSeq++
	archivedName := fmt.Sprintf("%s%s-%s-%03d%s", logFilePrefix, day, ts.Local().Format("150405"), s.rotateSeq, logFileSuffix)
	dst := filepath.Join(s.logDir, archivedName)
	renameFn := s.renameFile
	if renameFn == nil {
		renameFn = os.Rename
	}
	if err := renameFn(src, dst); err != nil {
		// Windows 上若有外部进程或杀软占用导致 Rename 失败，启用指数退避冷却，
		// 避免后续每写一行都重复 close/rename/open。
		nextBackoff := s.rotateBackoff * 2
		if nextBackoff <= 0 {
			nextBackoff = rotateInitialBackoff
		}
		if nextBackoff > rotateMaxBackoff {
			nextBackoff = rotateMaxBackoff
		}
		s.rotateBackoff = nextBackoff
		s.rotateRetryAfter = s.now().Add(nextBackoff)
	} else {
		s.rotateBackoff = 0
		s.rotateRetryAfter = time.Time{}
	}
	if err := s.openActiveFileLocked(day); err != nil {
		return err
	}
	s.pruneOldFilesDiskLocked()
	return nil
}

func (s *RotatingStore) pruneOldFilesLocked() {
	s.diskMu.Lock()
	defer s.diskMu.Unlock()
	s.pruneOldFilesDiskLocked()
}

func (s *RotatingStore) pruneOldFilesDiskLocked() {
	if s.logDir == "" || s.maxFiles <= 0 {
		return
	}
	files := listLogFiles(s.logDir)
	if len(files) <= s.maxFiles {
		return
	}
	activePath := ""
	if s.activeDay != "" {
		activePath = filepath.Join(s.logDir, logFilePrefix+s.activeDay+logFileSuffix)
	}
	// listLogFiles 按修改时间/名称从旧到新排列，超出上限删除最旧非活跃文件。
	toRemove := len(files) - s.maxFiles
	removed := 0
	for _, old := range files {
		if removed >= toRemove {
			break
		}
		if activePath != "" && old.path == activePath {
			continue
		}
		if err := os.Remove(old.path); err == nil {
			removed++
		}
	}
}

type logFileInfo struct {
	name    string
	path    string
	modTime time.Time
}

func listLogFiles(dir string) []logFileInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	files := make([]logFileInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, logFilePrefix) || !strings.HasSuffix(name, logFileSuffix) {
			continue
		}
		var modTime time.Time
		if info, infoErr := e.Info(); infoErr == nil {
			modTime = info.ModTime()
		}
		files = append(files, logFileInfo{
			name:    name,
			path:    filepath.Join(dir, name),
			modTime: modTime,
		})
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].modTime.Equal(files[j].modTime) {
			return files[i].modTime.Before(files[j].modTime)
		}
		return files[i].name < files[j].name
	})
	return files
}

// RecordSlowRequest 记录一次慢请求时间戳，供运行内核诊断统计最近窗口慢请求数。
func (s *RotatingStore) RecordSlowRequest(at time.Time) {
	if s == nil {
		return
	}
	if at.IsZero() {
		at = s.now()
	}
	at = at.UTC()
	s.mu.Lock()
	s.recentSlow = appendWindowEvent(s.recentSlow, at, s.now().UTC())
	s.mu.Unlock()
}

// RecentStats 返回最近 RecentStatsWindow（15 分钟）内的服务端错误计数与慢请求计数。
func (s *RotatingStore) RecentStats() (recentErrors int, recentSlowRequests int) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	s.recentErrors = pruneWindowEvents(s.recentErrors, now)
	s.recentSlow = pruneWindowEvents(s.recentSlow, now)
	return len(s.recentErrors), len(s.recentSlow)
}

func appendWindowEvent(events []time.Time, at, now time.Time) []time.Time {
	events = pruneWindowEvents(events, now)
	events = append(events, at)
	if len(events) > maxEventRingCap {
		events = events[len(events)-maxEventRingCap:]
	}
	return events
}

func pruneWindowEvents(events []time.Time, now time.Time) []time.Time {
	cutoff := now.Add(-RecentStatsWindow)
	keep := 0
	for keep < len(events) && events[keep].Before(cutoff) {
		keep++
	}
	if keep == 0 {
		return events
	}
	copy(events, events[keep:])
	return events[:len(events)-keep]
}

// Close 刷盘并关闭当前活跃日志文件（优雅退出路径调用，幂等）。
func (s *RotatingStore) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeFile == nil {
		return nil
	}
	syncErr := s.activeFile.Sync()
	closeErr := s.activeFile.Close()
	s.activeFile = nil
	s.activeBytes = 0
	if closeErr != nil {
		return closeErr
	}
	return syncErr
}
