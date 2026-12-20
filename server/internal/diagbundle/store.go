package diagbundle

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"qimeng-media/server/internal/applog"
)

const (
	// DirRelPath 为诊断包在 DataDir 下的独立存储子目录相对路径（不进入 kv_settings）。
	DirRelPath = "diagnostics/bundles"
	// MaxBundleBytes 为单个诊断包 JSON 字节上限（256 KiB，超限拒收返 400）。
	MaxBundleBytes = 256 << 10
	// DefaultMaxBundles 为磁盘最多保留的诊断包份数（超限按时间淘汰最旧）。
	DefaultMaxBundles = 100
	// DefaultMaxTotalBytes 为诊断包目录累计字节上限（20 MiB，超限按时间淘汰最旧）。
	DefaultMaxTotalBytes int64 = 20 << 20
	// DefaultListLimit / MaxListLimit 为列表查询默认与最大返回条数。
	DefaultListLimit = 20
	MaxListLimit     = 100

	// 字段长度与条数边界（与 api/openapi.yaml 保持单点同步）。
	MaxBundleIDLen      = 64
	MinSummaryRunes     = 1
	MaxSummaryRunes     = 500
	MinEvents           = 1
	MaxEvents           = 200
	MaxAppVersionRunes  = 32
	MaxRevisionRunes    = 48
	MaxDeviceModelRunes = 64
	MaxNetworkTypeRunes = 24
	MaxPageRunes        = 256
	MaxEventKindRunes   = 32
	MaxEventNameRunes   = 128
	MaxEventLevelRunes  = 16
	MaxEventDetailRunes = 2000

	bundleFileSuffix = ".json"
	bundleTmpPrefix  = ".tmp-"
	bundleDirPerm    = 0o700
	bundleFilePerm   = 0o600
	tmpRandomBytes   = 6
)

var (
	// ErrInvalidBundleID 表示 bundleId 缺失、超长或包含白名单外字符（防路径穿越）。
	ErrInvalidBundleID = errors.New("diagbundle: bundleId 非法")
	// ErrBundleTooLarge 表示单个诊断包 JSON 超过 MaxBundleBytes（256 KiB）上限。
	ErrBundleTooLarge = errors.New("diagbundle: 诊断包超过 256 KiB 上限")
	// ErrInvalidBundle 表示诊断包字段未通过协议校验。
	ErrInvalidBundle = errors.New("diagbundle: 诊断包参数不合法")
	// ErrBundleNotFound 表示目标诊断包不存在或已被轮转淘汰。
	ErrBundleNotFound = errors.New("diagbundle: 诊断包不存在")
)

var validTriggers = map[string]struct{}{
	"jank":          {},
	"watchdog":      {},
	"slow_image":    {},
	"player_stall":  {},
	"player_error":  {},
	"network_error": {},
	"crash":         {},
	"manual":        {},
}

// ValidationError 携带面向调用方的中文校验说明，且 Unwrap 到 ErrInvalidBundle。
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string {
	if e == nil || e.Message == "" {
		return ErrInvalidBundle.Error()
	}
	return e.Message
}

func (e *ValidationError) Unwrap() error { return ErrInvalidBundle }

// IsValidBundleID 严格校验 bundleId 符合 [A-Za-z0-9_-]{1,64} 白名单，彻底杜绝路径穿越。
func IsValidBundleID(id string) bool {
	if len(id) < 1 || len(id) > MaxBundleIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// IsValidTrigger 报告 trigger 是否属于协议允许的 8 种诊断包触发原因之一。
func IsValidTrigger(trigger string) bool {
	_, ok := validTriggers[trigger]
	return ok
}

// MemorySummary 记录诊断包触发时刻的客户端内存水位摘要（可选）。
type MemorySummary struct {
	JavaUsedMB        *int `json:"javaUsedMb,omitempty"`
	JavaMaxMB         *int `json:"javaMaxMb,omitempty"`
	NativeAllocatedMB *int `json:"nativeAllocatedMb,omitempty"`
	TrimLevel         *int `json:"trimLevel,omitempty"`
}

// Event 记录诊断包事发前滚动时间线中的单条面包屑事件。
type Event struct {
	TsMs       int64   `json:"tsMs"`
	Kind       string  `json:"kind"`
	Name       string  `json:"name"`
	DurationMs *int64  `json:"durationMs,omitempty"`
	Level      *string `json:"level,omitempty"`
	Detail     *string `json:"detail,omitempty"`
	Page       *string `json:"page,omitempty"`
}

// Bundle 是完整诊断包数据结构（落盘 JSON 与详情读取共用）。
type Bundle struct {
	BundleID      string         `json:"bundleId"`
	Trigger       string         `json:"trigger"`
	TriggeredAtMs int64          `json:"triggeredAtMs"`
	ReceivedAt    string         `json:"receivedAt"`
	Summary       string         `json:"summary"`
	AppVersion    *string        `json:"appVersion,omitempty"`
	Revision      *string        `json:"revision,omitempty"`
	DeviceModel   *string        `json:"deviceModel,omitempty"`
	OsAPI         *int32         `json:"osApi,omitempty"`
	NetworkType   *string        `json:"networkType,omitempty"`
	Page          *string        `json:"page,omitempty"`
	MemorySummary *MemorySummary `json:"memorySummary,omitempty"`
	Events        []Event        `json:"events"`
	EventCount    int            `json:"-"`
	SizeBytes     int64          `json:"-"`
}

// Summary 是诊断包列表展示所需的脱敏摘要。
type Summary struct {
	BundleID      string
	Trigger       string
	TriggeredAtMs int64
	ReceivedAt    string
	Summary       string
	AppVersion    *string
	Revision      *string
	DeviceModel   *string
	OsAPI         *int32
	NetworkType   *string
	Page          *string
	EventCount    int
	SizeBytes     int64
}

// SaveResult 返回诊断包保存或幂等去重结果。
type SaveResult struct {
	BundleID     string
	ReceivedAt   string
	Deduplicated bool
}

// ListFilter 控制诊断包只读摘要列表的筛选与分页上限。
type ListFilter struct {
	Trigger     string
	DeviceModel string
	SinceTs     *int64
	Limit       int
}

// ListResult 返回筛选后的诊断包摘要（新→旧）与全库总留存统计。
type ListResult struct {
	Items       []Summary
	TotalStored int
	TotalBytes  int64
}

// Options 配置诊断包存储目录、保留上限与时钟注入。
type Options struct {
	// Dir 是磁盘存储目录（通常为 filepath.Join(dataDir, "diagnostics", "bundles")）；
	// 为空时退化为进程内内存存储，避免无 DataDir 测试环境 panic。
	Dir string
	// MaxBundles 最多保留份数；<=0 使用 DefaultMaxBundles（100）。
	MaxBundles int
	// MaxTotalBytes 累计占用上限；<=0 使用 DefaultMaxTotalBytes（20 MiB）。
	MaxTotalBytes int64
	// Now 时钟注入；nil 使用 time.Now。
	Now func() time.Time
}

type indexEntry struct {
	summary    Summary
	receivedAt time.Time
}

// Store 管理自动诊断包的校验、脱敏、幂等落盘、轮转淘汰与只读检索。
type Store struct {
	dir           string
	maxBundles    int
	maxTotalBytes int64
	now           func() time.Time

	mu         sync.Mutex
	index      map[string]indexEntry
	memRaw     map[string][]byte // 仅 dir == "" 时的内存降级存储
	totalBytes int64
}

// NewStore 初始化诊断包存储；当 Dir 非空时创建目录并经 os.Root 扫描加载已有索引。
func NewStore(opts Options) (*Store, error) {
	maxBundles := opts.MaxBundles
	if maxBundles <= 0 {
		maxBundles = DefaultMaxBundles
	}
	maxTotalBytes := opts.MaxTotalBytes
	if maxTotalBytes <= 0 {
		maxTotalBytes = DefaultMaxTotalBytes
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	dir := strings.TrimSpace(opts.Dir)
	s := &Store{
		dir:           dir,
		maxBundles:    maxBundles,
		maxTotalBytes: maxTotalBytes,
		now:           now,
		index:         make(map[string]indexEntry),
	}
	if dir == "" {
		s.memRaw = make(map[string][]byte)
		return s, nil
	}
	if err := os.MkdirAll(dir, bundleDirPerm); err != nil {
		return nil, fmt.Errorf("diagbundle: 创建存储目录: %w", err)
	}
	if err := s.loadIndexFromDisk(); err != nil {
		return nil, err
	}
	return s, nil
}

// Save 校验、脱敏并原子保存一份诊断包；若同 bundleId 已存在则幂等返回既有记录（Deduplicated=true）。
func (s *Store) Save(input Bundle) (SaveResult, error) {
	if s == nil {
		return SaveResult{}, errors.New("diagbundle: 存储未初始化")
	}
	if err := validateBundle(&input); err != nil {
		return SaveResult{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if existing, ok := s.index[input.BundleID]; ok {
		return SaveResult{
			BundleID:     existing.summary.BundleID,
			ReceivedAt:   existing.summary.ReceivedAt,
			Deduplicated: true,
		}, nil
	}

	nowTime := s.now().UTC()
	clean := redactBundle(input)
	clean.ReceivedAt = nowTime.Format(time.RFC3339Nano)
	clean.EventCount = len(clean.Events)

	raw, err := json.Marshal(clean)
	if err != nil {
		return SaveResult{}, fmt.Errorf("diagbundle: 序列化诊断包: %w", err)
	}
	if len(raw) > MaxBundleBytes {
		return SaveResult{}, ErrBundleTooLarge
	}
	clean.SizeBytes = int64(len(raw))

	var root *os.Root
	if s.dir != "" {
		root, err = os.OpenRoot(s.dir)
		if err != nil {
			return SaveResult{}, fmt.Errorf("diagbundle: 打开安全根目录: %w", err)
		}
		defer func() { _ = root.Close() }()

		if err := writeAtomicInRoot(root, bundleFileName(clean.BundleID), raw); err != nil {
			return SaveResult{}, err
		}
	} else {
		s.memRaw[clean.BundleID] = raw
	}

	entry := indexEntry{
		summary:    bundleToSummary(clean),
		receivedAt: nowTime,
	}
	s.index[clean.BundleID] = entry
	s.totalBytes += clean.SizeBytes
	s.evictLocked(root, clean.BundleID)

	return SaveResult{
		BundleID:     clean.BundleID,
		ReceivedAt:   clean.ReceivedAt,
		Deduplicated: false,
	}, nil
}

// List 按接收时间倒序返回脱敏后的诊断包摘要列表及总留存计数/字节。
func (s *Store) List(filter ListFilter) ListResult {
	if s == nil {
		return ListResult{Items: []Summary{}}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultListLimit
	}
	if limit > MaxListLimit {
		limit = MaxListLimit
	}
	triggerFilter := strings.TrimSpace(filter.Trigger)
	deviceFilter := strings.ToLower(strings.TrimSpace(filter.DeviceModel))

	s.mu.Lock()
	all := make([]indexEntry, 0, len(s.index))
	for _, entry := range s.index {
		all = append(all, entry)
	}
	totalStored := len(s.index)
	totalBytes := s.totalBytes
	s.mu.Unlock()

	slices.SortFunc(all, func(a, b indexEntry) int {
		if !a.receivedAt.Equal(b.receivedAt) {
			if a.receivedAt.After(b.receivedAt) {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(b.summary.TriggeredAtMs, a.summary.TriggeredAtMs); c != 0 {
			return c
		}
		return cmp.Compare(a.summary.BundleID, b.summary.BundleID)
	})

	items := make([]Summary, 0, min(limit, len(all)))
	for _, entry := range all {
		sm := redactSummary(entry.summary)
		if triggerFilter != "" && sm.Trigger != triggerFilter {
			continue
		}
		if filter.SinceTs != nil && sm.TriggeredAtMs < *filter.SinceTs {
			continue
		}
		if deviceFilter != "" {
			if sm.DeviceModel == nil || !strings.Contains(strings.ToLower(*sm.DeviceModel), deviceFilter) {
				continue
			}
		}
		items = append(items, sm)
		if len(items) >= limit {
			break
		}
	}
	return ListResult{
		Items:       items,
		TotalStored: totalStored,
		TotalBytes:  totalBytes,
	}
}

// Get 按 bundleId 读取单份完整诊断包（严格白名单校验 + 读取侧二次全字段脱敏）。
func (s *Store) Get(bundleID string) (Bundle, error) {
	if !IsValidBundleID(bundleID) {
		return Bundle{}, ErrInvalidBundleID
	}
	if s == nil {
		return Bundle{}, ErrBundleNotFound
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var raw []byte
	if s.dir != "" {
		root, err := os.OpenRoot(s.dir)
		if err != nil {
			return Bundle{}, fmt.Errorf("diagbundle: 打开安全根目录: %w", err)
		}
		defer func() { _ = root.Close() }()

		data, err := readBundleInRoot(root, bundleFileName(bundleID))
		if errors.Is(err, os.ErrNotExist) {
			return Bundle{}, ErrBundleNotFound
		}
		if err != nil {
			return Bundle{}, err
		}
		raw = data
	} else {
		data, ok := s.memRaw[bundleID]
		if !ok {
			return Bundle{}, ErrBundleNotFound
		}
		raw = data
	}

	var b Bundle
	if err := json.Unmarshal(raw, &b); err != nil {
		return Bundle{}, fmt.Errorf("diagbundle: 解析诊断包失败: %w", err)
	}
	clean := redactBundle(b)
	clean.EventCount = len(clean.Events)
	clean.SizeBytes = int64(len(raw))
	return clean, nil
}

func (s *Store) loadIndexFromDisk() error {
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return fmt.Errorf("diagbundle: 打开安全根目录: %w", err)
	}
	defer func() { _ = root.Close() }()

	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return fmt.Errorf("diagbundle: 扫描诊断包目录: %w", err)
	}
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if !strings.HasSuffix(name, bundleFileSuffix) || strings.HasPrefix(name, bundleTmpPrefix) {
			continue
		}
		id := strings.TrimSuffix(name, bundleFileSuffix)
		if !IsValidBundleID(id) {
			continue
		}
		raw, rerr := readBundleInRoot(root, name)
		if rerr != nil || len(raw) == 0 || len(raw) > MaxBundleBytes {
			continue
		}
		var b Bundle
		if uerr := json.Unmarshal(raw, &b); uerr != nil || b.BundleID != id {
			continue
		}
		b = redactBundle(b)
		b.EventCount = len(b.Events)
		b.SizeBytes = int64(len(raw))
		recTime := parseReceivedAt(b.ReceivedAt)
		s.index[id] = indexEntry{
			summary:    bundleToSummary(b),
			receivedAt: recTime,
		}
		s.totalBytes += b.SizeBytes
	}
	s.evictLocked(root, "")
	return nil
}

func (s *Store) evictLocked(root *os.Root, keepID string) {
	for len(s.index) > s.maxBundles || s.totalBytes > s.maxTotalBytes {
		if len(s.index) <= 1 && keepID != "" {
			break
		}
		var (
			oldestID    string
			oldestEntry indexEntry
			found       bool
		)
		for id, entry := range s.index {
			if id == keepID {
				continue
			}
			if !found || isOlderEntry(entry, oldestEntry) {
				oldestID = id
				oldestEntry = entry
				found = true
			}
		}
		if !found {
			break
		}
		if root != nil {
			_ = root.Remove(bundleFileName(oldestID))
		} else if s.memRaw != nil {
			delete(s.memRaw, oldestID)
		}
		delete(s.index, oldestID)
		s.totalBytes -= oldestEntry.summary.SizeBytes
		if s.totalBytes < 0 {
			s.totalBytes = 0
		}
	}
}

func isOlderEntry(a, b indexEntry) bool {
	if !a.receivedAt.Equal(b.receivedAt) {
		return a.receivedAt.Before(b.receivedAt)
	}
	if a.summary.TriggeredAtMs != b.summary.TriggeredAtMs {
		return a.summary.TriggeredAtMs < b.summary.TriggeredAtMs
	}
	return a.summary.BundleID < b.summary.BundleID
}

func bundleFileName(bundleID string) string {
	return bundleID + bundleFileSuffix
}

func writeAtomicInRoot(root *os.Root, finalName string, data []byte) error {
	var randBuf [tmpRandomBytes]byte
	if _, err := rand.Read(randBuf[:]); err != nil {
		return fmt.Errorf("diagbundle: 生成临时文件名失败: %w", err)
	}
	tmpName := bundleTmpPrefix + hex.EncodeToString(randBuf[:]) + bundleFileSuffix
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, bundleFilePerm)
	if err != nil {
		return fmt.Errorf("diagbundle: 创建暂存诊断包文件: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(tmpName)
		}
	}()

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("diagbundle: 写入诊断包文件: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("diagbundle: 刷盘诊断包文件: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("diagbundle: 关闭诊断包文件: %w", err)
	}
	if err := root.Rename(tmpName, finalName); err != nil {
		return fmt.Errorf("diagbundle: 原子发布诊断包文件: %w", err)
	}
	cleanup = false
	return nil
}

func readBundleInRoot(root *os.Root, fileName string) ([]byte, error) {
	info, err := root.Lstat(fileName)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, ErrBundleNotFound
	}
	f, err := root.Open(fileName)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxBundleBytes+1))
	if err != nil {
		return nil, fmt.Errorf("diagbundle: 读取诊断包文件: %w", err)
	}
	if len(data) > MaxBundleBytes {
		return nil, ErrBundleTooLarge
	}
	return data, nil
}

func validateBundle(b *Bundle) error {
	if !IsValidBundleID(b.BundleID) {
		return ErrInvalidBundleID
	}
	if !IsValidTrigger(b.Trigger) {
		return &ValidationError{Message: "trigger 不合法，须为 jank/watchdog/slow_image/player_stall/player_error/network_error/crash/manual"}
	}
	if b.TriggeredAtMs <= 0 {
		return &ValidationError{Message: "triggeredAtMs 须为正 Unix 毫秒时间戳"}
	}
	summaryRunes := utf8.RuneCountInString(strings.TrimSpace(b.Summary))
	if summaryRunes < MinSummaryRunes || summaryRunes > MaxSummaryRunes {
		return &ValidationError{Message: fmt.Sprintf("summary 长度须在 %d–%d 字符之间", MinSummaryRunes, MaxSummaryRunes)}
	}
	if len(b.Events) < MinEvents || len(b.Events) > MaxEvents {
		return &ValidationError{Message: fmt.Sprintf("events 条数须在 %d–%d 之间", MinEvents, MaxEvents)}
	}
	optChecks := []struct {
		name string
		val  *string
		max  int
	}{
		{"appVersion", b.AppVersion, MaxAppVersionRunes},
		{"revision", b.Revision, MaxRevisionRunes},
		{"deviceModel", b.DeviceModel, MaxDeviceModelRunes},
		{"networkType", b.NetworkType, MaxNetworkTypeRunes},
		{"page", b.Page, MaxPageRunes},
	}
	for _, c := range optChecks {
		if c.val != nil && utf8.RuneCountInString(*c.val) > c.max {
			return &ValidationError{Message: fmt.Sprintf("%s 超过 %d 字符上限", c.name, c.max)}
		}
	}
	for i, ev := range b.Events {
		if kindLen := utf8.RuneCountInString(strings.TrimSpace(ev.Kind)); kindLen < 1 || kindLen > MaxEventKindRunes {
			return &ValidationError{Message: fmt.Sprintf("events[%d].kind 长度须在 1–%d 之间", i, MaxEventKindRunes)}
		}
		if nameLen := utf8.RuneCountInString(strings.TrimSpace(ev.Name)); nameLen < 1 || nameLen > MaxEventNameRunes {
			return &ValidationError{Message: fmt.Sprintf("events[%d].name 长度须在 1–%d 之间", i, MaxEventNameRunes)}
		}
		if ev.DurationMs != nil && *ev.DurationMs < 0 {
			return &ValidationError{Message: fmt.Sprintf("events[%d].durationMs 不能为负", i)}
		}
		if ev.Level != nil && utf8.RuneCountInString(*ev.Level) > MaxEventLevelRunes {
			return &ValidationError{Message: fmt.Sprintf("events[%d].level 超过 %d 字符上限", i, MaxEventLevelRunes)}
		}
		if ev.Detail != nil && utf8.RuneCountInString(*ev.Detail) > MaxEventDetailRunes {
			return &ValidationError{Message: fmt.Sprintf("events[%d].detail 超过 %d 字符上限", i, MaxEventDetailRunes)}
		}
		if ev.Page != nil && utf8.RuneCountInString(*ev.Page) > MaxPageRunes {
			return &ValidationError{Message: fmt.Sprintf("events[%d].page 超过 %d 字符上限", i, MaxPageRunes)}
		}
	}
	return nil
}

func redactBundle(b Bundle) Bundle {
	out := Bundle{
		BundleID:      b.BundleID,
		Trigger:       b.Trigger,
		TriggeredAtMs: b.TriggeredAtMs,
		ReceivedAt:    b.ReceivedAt,
		Summary:       applog.RedactString(strings.TrimSpace(b.Summary)),
		AppVersion:    redactOptString(b.AppVersion),
		Revision:      redactOptString(b.Revision),
		DeviceModel:   redactOptString(b.DeviceModel),
		OsAPI:         cloneInt32Ptr(b.OsAPI),
		NetworkType:   redactOptString(b.NetworkType),
		Page:          redactOptString(b.Page),
		MemorySummary: cloneMemorySummary(b.MemorySummary),
		Events:        make([]Event, 0, len(b.Events)),
		EventCount:    b.EventCount,
		SizeBytes:     b.SizeBytes,
	}
	for _, ev := range b.Events {
		out.Events = append(out.Events, Event{
			TsMs:       ev.TsMs,
			Kind:       applog.RedactString(strings.TrimSpace(ev.Kind)),
			Name:       applog.RedactString(strings.TrimSpace(ev.Name)),
			DurationMs: cloneInt64Ptr(ev.DurationMs),
			Level:      redactOptString(ev.Level),
			Detail:     redactOptString(ev.Detail),
			Page:       redactOptString(ev.Page),
		})
	}
	return out
}

func redactSummary(s Summary) Summary {
	return Summary{
		BundleID:      s.BundleID,
		Trigger:       s.Trigger,
		TriggeredAtMs: s.TriggeredAtMs,
		ReceivedAt:    s.ReceivedAt,
		Summary:       applog.RedactString(s.Summary),
		AppVersion:    redactOptString(s.AppVersion),
		Revision:      redactOptString(s.Revision),
		DeviceModel:   redactOptString(s.DeviceModel),
		OsAPI:         cloneInt32Ptr(s.OsAPI),
		NetworkType:   redactOptString(s.NetworkType),
		Page:          redactOptString(s.Page),
		EventCount:    s.EventCount,
		SizeBytes:     s.SizeBytes,
	}
}

func bundleToSummary(b Bundle) Summary {
	return Summary{
		BundleID:      b.BundleID,
		Trigger:       b.Trigger,
		TriggeredAtMs: b.TriggeredAtMs,
		ReceivedAt:    b.ReceivedAt,
		Summary:       b.Summary,
		AppVersion:    cloneStrPtr(b.AppVersion),
		Revision:      cloneStrPtr(b.Revision),
		DeviceModel:   cloneStrPtr(b.DeviceModel),
		OsAPI:         cloneInt32Ptr(b.OsAPI),
		NetworkType:   cloneStrPtr(b.NetworkType),
		Page:          cloneStrPtr(b.Page),
		EventCount:    len(b.Events),
		SizeBytes:     b.SizeBytes,
	}
}

func redactOptString(v *string) *string {
	if v == nil {
		return nil
	}
	clean := applog.RedactString(*v)
	return &clean
}

func cloneStrPtr(v *string) *string {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneInt32Ptr(v *int32) *int32 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneInt64Ptr(v *int64) *int64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneMemorySummary(m *MemorySummary) *MemorySummary {
	if m == nil {
		return nil
	}
	return &MemorySummary{
		JavaUsedMB:        cloneIntPtr(m.JavaUsedMB),
		JavaMaxMB:         cloneIntPtr(m.JavaMaxMB),
		NativeAllocatedMB: cloneIntPtr(m.NativeAllocatedMB),
		TrimLevel:         cloneIntPtr(m.TrimLevel),
	}
}

func parseReceivedAt(raw string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	return time.Time{}
}
