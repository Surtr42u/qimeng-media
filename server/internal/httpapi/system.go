// system.go：系统面板与 Prometheus 指标端点（sysmon 采集层的 httpapi 接线）。
// 采集实现与指标注册全在 sysmon 包，本层只做"调用 + 协议类型映射"。
package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"qimeng-media/server/internal/applog"
	"qimeng-media/server/internal/hashbackfill"
	"qimeng-media/server/internal/httpapi/gen"
	"qimeng-media/server/internal/phashbackfill"
	"qimeng-media/server/internal/sysmon"
)

// GetApiV1SystemStatus 返回一次系统快照（CPU/内存/磁盘/网络/运行时长）。
//
// 部分采集失败（如单个挂载点失联）不构成 500：sysmon.Snapshot 的契约是
// "部分数据 + 聚合错误"，面板拿到零值项渲染"该项采集失败"比整页报错
// 有用（OBSERVABILITY 面板可用性优先）。
func (s *Server) GetApiV1SystemStatus(w http.ResponseWriter, r *http.Request) {
	if s.sysStatus == nil {
		writeErr(w, http.StatusServiceUnavailable, codeSysmonUnavailable, "系统监控未装配")
		return
	}
	st, err := s.sysStatus(r.Context())
	if err != nil {
		s.logger.Warn("系统快照部分采集失败", "err", err)
	}
	result := toGenSystemStatus(st, s.cfg.AuthDevMode)
	rx, tx := s.traffic.rx.Load(), s.traffic.tx.Load()
	result.AppRxBytes, result.AppTxBytes = &rx, &tx
	if progress, perr := s.queryHashBackfillProgress(r.Context()); perr != nil {
		s.logger.Warn("查询内容指纹补算进度失败（降级省略字段）", "err", perr)
	} else {
		gp := toGenHashBackfillProgress(progress)
		result.HashBackfill = &gp
	}
	if pProgress, perr := s.queryPhashBackfillProgress(r.Context()); perr != nil {
		s.logger.Warn("查询感知哈希补算进度失败（降级省略字段）", "err", perr)
	} else {
		gp := toGenPerceptualHashProgress(pProgress)
		result.PhashBackfill = &gp
	}
	rt := s.collectRuntimeDiagnostics()
	result.Runtime = &rt
	writeJSON(w, http.StatusOK, result)
}

// GetApiV1SystemDiagnostics 返回运行内核只读诊断快照（管理员会话与 AI read scope 可访问，
// 零宿主机挂载路径/敏感路径，OBS-4）。
func (s *Server) GetApiV1SystemDiagnostics(w http.ResponseWriter, r *http.Request) {
	rt := s.collectRuntimeDiagnostics()
	version := s.version
	uptime := int64(s.now().Sub(s.startedAt) / time.Second)
	if uptime < 0 {
		uptime = 0
	}
	localIngestRootCount := 0
	if s.cfg != nil {
		for _, root := range s.cfg.IngestLocal.ReadRoots {
			if cleaned := strings.TrimSpace(root); cleaned != "" && cleaned != "." {
				localIngestRootCount++
			}
		}
	}
	localIngestReady := localIngestRootCount > 0
	result := gen.SystemDiagnostics{
		Runtime:              rt,
		Version:              &version,
		UptimeSeconds:        &uptime,
		LocalIngestReady:     &localIngestReady,
		LocalIngestRootCount: &localIngestRootCount,
	}
	if progress, err := s.queryHashBackfillProgress(r.Context()); err != nil {
		s.logger.Warn("诊断接口查询内容指纹补算进度失败（降级省略字段）", "err", err)
	} else {
		gp := toGenHashBackfillProgress(progress)
		result.HashBackfill = &gp
	}
	if pProgress, err := s.queryPhashBackfillProgress(r.Context()); err != nil {
		s.logger.Warn("诊断接口查询感知哈希补算进度失败（降级省略字段）", "err", err)
	} else {
		gp := toGenPerceptualHashProgress(pProgress)
		result.PhashBackfill = &gp
	}
	writeJSON(w, http.StatusOK, result)
}

// GetApiV1SystemLogs 查询脱敏后的服务端结构化 JSON 日志（新→旧；管理员与 AI read scope 可访问，OBS-4）。
func (s *Server) GetApiV1SystemLogs(w http.ResponseWriter, r *http.Request, params gen.GetApiV1SystemLogsParams) {
	filter, ok := parseServerLogFilter(w, params)
	if !ok {
		return
	}
	if s.logStore == nil {
		writeJSON(w, http.StatusOK, gen.ServerLogPage{
			Items:              []gen.ServerLogEntry{},
			TotalMatched:       0,
			FileLoggingEnabled: false,
		})
		return
	}
	res := s.logStore.Query(filter)
	items := make([]gen.ServerLogEntry, 0, len(res.Items))
	for _, entry := range res.Items {
		item := gen.ServerLogEntry{
			Time:  entry.Time.UTC().Format(time.RFC3339),
			Level: entry.Level,
			Msg:   entry.Msg,
		}
		if entry.RequestID != "" {
			rid := entry.RequestID
			item.RequestId = &rid
		}
		if len(entry.Attrs) > 0 {
			attrs := make(map[string]string, len(entry.Attrs))
			for k, v := range entry.Attrs {
				attrs[k] = v
			}
			item.Attrs = &attrs
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, gen.ServerLogPage{
		Items:              items,
		TotalMatched:       res.TotalMatched,
		FileLoggingEnabled: res.FileLoggingEnabled,
	})
}

func parseServerLogFilter(w http.ResponseWriter, params gen.GetApiV1SystemLogsParams) (applog.QueryFilter, bool) {
	filter := applog.QueryFilter{Limit: applog.DefaultQueryLimit}
	if params.Level != nil {
		lv := strings.ToLower(strings.TrimSpace(string(*params.Level)))
		switch lv {
		case "debug", "info", "warn", "error":
			filter.Level = lv
		default:
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "level 须为 debug/info/warn/error")
			return applog.QueryFilter{}, false
		}
	}
	if params.Since != nil && strings.TrimSpace(*params.Since) != "" {
		ts, err := parseRFC3339Param(*params.Since)
		if err != nil {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "since 须为合法 RFC3339 时间戳")
			return applog.QueryFilter{}, false
		}
		filter.Since = &ts
	}
	if params.Until != nil && strings.TrimSpace(*params.Until) != "" {
		ts, err := parseRFC3339Param(*params.Until)
		if err != nil {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "until 须为合法 RFC3339 时间戳")
			return applog.QueryFilter{}, false
		}
		filter.Until = &ts
	}
	if params.Q != nil {
		q := strings.TrimSpace(*params.Q)
		if len([]rune(q)) > 128 {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "q 长度不能超过 128 字符")
			return applog.QueryFilter{}, false
		}
		filter.Query = q
	}
	if params.Limit != nil {
		if *params.Limit < 1 || *params.Limit > applog.MaxQueryLimit {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "limit 须在 1–500 之间")
			return applog.QueryFilter{}, false
		}
		filter.Limit = *params.Limit
	}
	return filter, true
}

func parseRFC3339Param(raw string) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

// collectRuntimeDiagnostics 汇聚 Go 运行时、库/WAL 体积、SSE、缩略图队列、bgbudget 与错误/慢请求计数。
func (s *Server) collectRuntimeDiagnostics() gen.SystemRuntimeDiagnostics {
	rt := sysmon.CollectRuntimeStats(s.resolveDBPath())
	bgSnap := s.bgBudget.Snapshot()
	recentErrors, recentSlow := s.logStore.RecentStats()
	return gen.SystemRuntimeDiagnostics{
		Goroutines:      rt.Goroutines,
		HeapAllocBytes:  rt.HeapAllocBytes,
		HeapSysBytes:    rt.HeapSysBytes,
		NumGc:           rt.NumGC,
		DbBytes:         rt.DBBytes,
		WalBytes:        rt.WALBytes,
		SseClients:      s.sse.ActiveConnections(),
		ThumbQueueDepth: s.thumbs.QueueDepth(),
		BgBudget: gen.BgBudgetStatus{
			ForegroundActive: bgSnap.ForegroundActive,
			P1Running:        bgSnap.P1Running,
			Scanning:         bgSnap.Scanning,
			ThumbBusy:        bgSnap.ThumbBusy,
		},
		RecentSlowRequests: recentSlow,
		RecentErrors:       recentErrors,
	}
}

// resolveDBPath 推导当前 SQLite 主库路径供内部 os.Stat 计算字节数；绝不向 API 输出路径本身。
func (s *Server) resolveDBPath() string {
	if s.cfg == nil {
		return ""
	}
	if p := strings.TrimSpace(s.cfg.DbPath); p != "" {
		return p
	}
	if dir := strings.TrimSpace(s.cfg.DataDir); dir != "" {
		return filepath.Join(dir, "qimeng.db")
	}
	return ""
}

// slowRequestRangeMaxRunes 限制慢请求日志中 Range 头的保留长度，防止异常长头撑大日志。
const slowRequestRangeMaxRunes = 64

func sanitizeSlowRequestRange(raw string) string {
	if raw == "" {
		return ""
	}
	redacted := applog.RedactString(raw)
	runes := []rune(redacted)
	if len(runes) > slowRequestRangeMaxRunes {
		return string(runes[:slowRequestRangeMaxRunes])
	}
	return redacted
}

// onSlowRequest 记录耗时达到慢请求门槛（≥1s）的请求计数与脱敏日志（不含 query 秘密）。
func (s *Server) onSlowRequest(r *http.Request, endpoint string, status int, dur time.Duration, writtenBytes int64) {
	s.logStore.RecordSlowRequest(s.now())
	attrs := make([]any, 0, 18)
	attrs = append(attrs,
		"requestId", aiRequestID(r),
		"method", r.Method,
		"path", applog.RedactString(r.URL.Path),
		"endpoint", endpoint,
		"status", status,
		"durationMs", dur.Milliseconds(),
		"bytes", writtenBytes,
		"clientCanceled", r.Context().Err() != nil,
	)
	if rangeVal := sanitizeSlowRequestRange(r.Header.Get("Range")); rangeVal != "" {
		attrs = append(attrs, "range", rangeVal)
	}
	s.logger.Warn("HTTP 慢请求", attrs...)
}

// GetApiV1SystemHashBackfill 返回存量 SHA-256 补算实时进度（只读，AI read scope 可访问）。
func (s *Server) GetApiV1SystemHashBackfill(w http.ResponseWriter, r *http.Request) {
	progress, err := s.queryHashBackfillProgress(r.Context())
	if err != nil {
		s.internalErr(w, "查询内容指纹补算进度", err)
		return
	}
	writeJSON(w, http.StatusOK, toGenHashBackfillProgress(progress))
}

// GetApiV1SystemPhashBackfill 返回感知哈希（dHash/pHash）后台补算实时进度（只读，AI read scope 可访问）。
func (s *Server) GetApiV1SystemPhashBackfill(w http.ResponseWriter, r *http.Request) {
	progress, err := s.queryPhashBackfillProgress(r.Context())
	if err != nil {
		s.internalErr(w, "查询感知哈希补算进度", err)
		return
	}
	writeJSON(w, http.StatusOK, toGenPerceptualHashProgress(progress))
}

func (s *Server) queryHashBackfillProgress(ctx context.Context) (hashbackfill.Progress, error) {
	if s.hashBackfill != nil {
		return s.hashBackfill.Progress(ctx)
	}
	return hashbackfill.QueryProgress(ctx, s.conn, s.cfg.HashBackfill.RateMBps, false)
}

func (s *Server) queryPhashBackfillProgress(ctx context.Context) (phashbackfill.Progress, error) {
	if s.phashBackfill != nil {
		return s.phashBackfill.Progress(ctx)
	}
	return phashbackfill.QueryProgress(ctx, s.conn, s.cfg.DataDir, s.thumbs, false)
}

func toGenHashBackfillProgress(p hashbackfill.Progress) gen.HashBackfillProgress {
	return gen.HashBackfillProgress{
		TotalAssets:     p.TotalAssets,
		HashedAssets:    p.HashedAssets,
		PendingAssets:   p.PendingAssets,
		ProgressPercent: p.ProgressPercent,
		Running:         p.Running,
		RateMBps:        p.RateMBps,
	}
}

func toGenPerceptualHashProgress(p phashbackfill.Progress) gen.PerceptualHashProgress {
	return gen.PerceptualHashProgress{
		TotalAssets:        p.TotalAssets,
		HashedAssets:       p.HashedAssets,
		PendingAssets:      p.PendingAssets,
		MissingThumbAssets: p.MissingThumbAssets,
		ProgressPercent:    p.ProgressPercent,
		Running:            p.Running,
		AlgoVersion:        p.AlgoVersion,
	}
}

// GetMetrics 代理 Prometheus 文本输出。指标集的注册与命名全在 sysmon
// （OBSERVABILITY.md 指标表），本层零加工——指标语义集中一处维护。
func (s *Server) GetMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metrics == nil {
		writeErr(w, http.StatusServiceUnavailable, codeSysmonUnavailable, "系统监控未装配")
		return
	}
	s.metrics.ServeHTTP(w, r)
}

// genDisk 与 gen.SystemStatus.Disks 元素的内联结构体形状一致（类型别名，
// 两者可互换），让映射代码不必逐处重复匿名结构体字面量。
type genDisk = struct {
	Mount      *string `json:"mount,omitempty"`
	TotalBytes *int64  `json:"totalBytes,omitempty"`
	UsedBytes  *int64  `json:"usedBytes,omitempty"`
}

// toGenSystemStatus 把 sysmon 采集结构映射为协议生成类型（devMode 是
// 服务端配置的透传项，与采集无关——Web 维护页「开发模式未关」提醒条
// 数据源）。
//
// 为什么逐字段映射而不让 sysmon 直接输出协议 JSON：gen 类型是协议的
// 编译期表示，协议改动（加字段/改类型）在这里变成编译错误显式暴露，
// 而不是运行期 JSON 悄悄丢字段——字段对齐由编译器兜底。
func toGenSystemStatus(st sysmon.SystemStatus, devMode bool) gen.SystemStatus {
	disks := make([]genDisk, len(st.Disks))
	for i, d := range st.Disks {
		mount := d.Mount
		used, total := int64(d.UsedBytes), int64(d.TotalBytes)
		disks[i] = genDisk{Mount: &mount, UsedBytes: &used, TotalBytes: &total}
	}
	perCore := make([]float64, len(st.PerCore))
	copy(perCore, st.PerCore)
	cpu := st.CPUPercent
	memUsed, memTotal := int64(st.MemUsedBytes), int64(st.MemTotalBytes)
	rx, tx := int64(st.NetRxBytes), int64(st.NetTxBytes)
	uptime := st.UptimeSeconds
	version := st.Version
	return gen.SystemStatus{
		CpuPercent:    &cpu,
		PerCore:       &perCore,
		MemUsedBytes:  &memUsed,
		MemTotalBytes: &memTotal,
		Disks:         &disks,
		NetRxBytes:    &rx,
		NetTxBytes:    &tx,
		UptimeSeconds: &uptime,
		Version:       &version,
		DevMode:       &devMode,
	}
}
