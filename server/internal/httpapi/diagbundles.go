// diagbundles.go：客户端自动诊断包独立磁盘轮转落盘与只读查阅端点（BL-DIAG-1）。
//
// 存储由 internal/diagbundle 负责（<DataDir>/diagnostics/bundles/ + os.Root），不触碰 kv_settings；
// 本层只做限速（12 次/小时、突发 4）、JSON 256 KiB 体积门槛与协议类型适配。
package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"qimeng-media/server/internal/diagbundle"
	"qimeng-media/server/internal/httpapi/gen"
)

const (
	// 自动诊断包上报独立令牌桶限速参数（与 /api/v1/client-logs 隔离）。
	diagBundlesRatePerHour    = 12
	diagBundlesRateBurst      = 4
	diagBundlesLimiterMaxKeys = 256
)

// UploadDiagnosticBundle 接收客户端自动打包上传的诊断上下文（认证会话可上报，AI 写拒绝）。
// 独立限速 12 次/小时（burst 4，超限 429 RATE_LIMITED + Retry-After）；单包 JSON 上限 256 KiB（超限 400）；
// 首次落盘返回 201，重复 bundleId 幂等返回 200。
func (s *Server) UploadDiagnosticBundle(w http.ResponseWriter, r *http.Request) {
	if retryAfter, allowed := s.diagBundlesLimit.allow(clientLogRateKey(r), s.now()); !allowed {
		seconds := int(retryAfter.Seconds())
		if seconds < 1 {
			seconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		writeErr(w, http.StatusTooManyRequests, codeRateLimited, "诊断包上报过于频繁，请稍后重试")
		return
	}
	if !requireJSONContentType(w, r) {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, diagbundle.MaxBundleBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, codeInvalidBody, "读取诊断包请求体失败")
		return
	}
	if len(raw) > diagbundle.MaxBundleBytes {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "诊断包 JSON 超过 256 KiB 上限")
		return
	}
	var req gen.DiagnosticBundleUpload
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, codeInvalidBody, "请求体不是合法 JSON")
		return
	}
	if s.diagBundles == nil {
		s.internalErr(w, "保存自动诊断包", errors.New("diagBundles store 未装配"))
		return
	}

	res, err := s.diagBundles.Save(diagBundleFromGenUpload(req))
	if err != nil {
		s.writeDiagBundleError(w, "保存自动诊断包", err)
		return
	}
	status := http.StatusCreated
	if res.Deduplicated {
		status = http.StatusOK
	}
	writeJSON(w, status, gen.DiagnosticBundleUploadResponse{
		BundleId:     res.BundleID,
		ReceivedAt:   res.ReceivedAt,
		Deduplicated: res.Deduplicated,
	})
}

// ListDiagnosticBundles 按接收时间倒序返回已留存的脱敏诊断包摘要（管理员会话及 AI read scope 可访问）。
func (s *Server) ListDiagnosticBundles(w http.ResponseWriter, r *http.Request, params gen.ListDiagnosticBundlesParams) {
	filter := diagbundle.ListFilter{Limit: diagbundle.DefaultListLimit}
	if params.Trigger != nil {
		tr := strings.TrimSpace(string(*params.Trigger))
		if !diagbundle.IsValidTrigger(tr) {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "trigger 参数不合法")
			return
		}
		filter.Trigger = tr
	}
	if params.DeviceModel != nil {
		filter.DeviceModel = strings.TrimSpace(*params.DeviceModel)
	}
	filter.SinceTs = params.SinceTs
	if params.Limit != nil {
		if *params.Limit < 1 || *params.Limit > diagbundle.MaxListLimit {
			writeErr(w, http.StatusBadRequest, codeInvalidParam, "limit 须在 1–100 之间")
			return
		}
		filter.Limit = *params.Limit
	}
	if s.diagBundles == nil {
		writeJSON(w, http.StatusOK, gen.DiagnosticBundleList{
			Items:       []gen.DiagnosticBundleSummary{},
			TotalStored: 0,
			TotalBytes:  0,
		})
		return
	}

	res := s.diagBundles.List(filter)
	items := make([]gen.DiagnosticBundleSummary, 0, len(res.Items))
	for _, sm := range res.Items {
		items = append(items, gen.DiagnosticBundleSummary{
			BundleId:      sm.BundleID,
			Trigger:       gen.DiagnosticBundleTrigger(sm.Trigger),
			TriggeredAtMs: sm.TriggeredAtMs,
			ReceivedAt:    sm.ReceivedAt,
			Summary:       sm.Summary,
			AppVersion:    sm.AppVersion,
			Revision:      sm.Revision,
			DeviceModel:   sm.DeviceModel,
			OsApi:         sm.OsAPI,
			NetworkType:   sm.NetworkType,
			Page:          sm.Page,
			EventCount:    sm.EventCount,
			SizeBytes:     sm.SizeBytes,
		})
	}
	writeJSON(w, http.StatusOK, gen.DiagnosticBundleList{
		Items:       items,
		TotalStored: res.TotalStored,
		TotalBytes:  res.TotalBytes,
	})
}

// GetDiagnosticBundle 读取单份自动诊断包的完整脱敏详情（管理员会话及 AI read scope 可访问）。
func (s *Server) GetDiagnosticBundle(w http.ResponseWriter, r *http.Request, bundleId string) {
	if !diagbundle.IsValidBundleID(bundleId) {
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "bundleId 格式不合法")
		return
	}
	if s.diagBundles == nil {
		writeErr(w, http.StatusNotFound, codeNotFound, "诊断包不存在")
		return
	}
	b, err := s.diagBundles.Get(bundleId)
	if err != nil {
		s.writeDiagBundleError(w, "读取自动诊断包", err)
		return
	}
	writeJSON(w, http.StatusOK, diagBundleDetailToGen(b))
}

func (s *Server) writeDiagBundleError(w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, diagbundle.ErrInvalidBundleID):
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "bundleId 仅允许 1–64 位字母、数字、连字符或下划线")
	case errors.Is(err, diagbundle.ErrBundleTooLarge):
		writeErr(w, http.StatusBadRequest, codeInvalidParam, "诊断包 JSON 超过 256 KiB 上限")
	case errors.Is(err, diagbundle.ErrInvalidBundle):
		writeErr(w, http.StatusBadRequest, codeInvalidParam, err.Error())
	case errors.Is(err, diagbundle.ErrBundleNotFound):
		writeErr(w, http.StatusNotFound, codeNotFound, "诊断包不存在")
	default:
		s.internalErr(w, op, err)
	}
}

func diagBundleFromGenUpload(req gen.DiagnosticBundleUpload) diagbundle.Bundle {
	out := diagbundle.Bundle{
		BundleID:      req.BundleId,
		Trigger:       string(req.Trigger),
		TriggeredAtMs: req.TriggeredAtMs,
		Summary:       req.Summary,
		AppVersion:    req.AppVersion,
		Revision:      req.Revision,
		DeviceModel:   req.DeviceModel,
		OsAPI:         req.OsApi,
		NetworkType:   req.NetworkType,
		Page:          req.Page,
		Events:        make([]diagbundle.Event, 0, len(req.Events)),
	}
	if req.MemorySummary != nil {
		out.MemorySummary = &diagbundle.MemorySummary{
			JavaUsedMB:        req.MemorySummary.JavaUsedMb,
			JavaMaxMB:         req.MemorySummary.JavaMaxMb,
			NativeAllocatedMB: req.MemorySummary.NativeAllocatedMb,
			TrimLevel:         req.MemorySummary.TrimLevel,
		}
	}
	for _, ev := range req.Events {
		out.Events = append(out.Events, diagbundle.Event{
			TsMs:       ev.TsMs,
			Kind:       ev.Kind,
			Name:       ev.Name,
			DurationMs: ev.DurationMs,
			Level:      ev.Level,
			Detail:     ev.Detail,
			Page:       ev.Page,
		})
	}
	return out
}

func diagBundleDetailToGen(b diagbundle.Bundle) gen.DiagnosticBundleDetail {
	events := make([]gen.DiagnosticBundleEvent, 0, len(b.Events))
	for _, ev := range b.Events {
		events = append(events, gen.DiagnosticBundleEvent{
			TsMs:       ev.TsMs,
			Kind:       ev.Kind,
			Name:       ev.Name,
			DurationMs: ev.DurationMs,
			Level:      ev.Level,
			Detail:     ev.Detail,
			Page:       ev.Page,
		})
	}
	out := gen.DiagnosticBundleDetail{
		BundleId:      b.BundleID,
		Trigger:       gen.DiagnosticBundleTrigger(b.Trigger),
		TriggeredAtMs: b.TriggeredAtMs,
		ReceivedAt:    b.ReceivedAt,
		Summary:       b.Summary,
		AppVersion:    b.AppVersion,
		Revision:      b.Revision,
		DeviceModel:   b.DeviceModel,
		OsApi:         b.OsAPI,
		NetworkType:   b.NetworkType,
		Page:          b.Page,
		Events:        events,
		EventCount:    b.EventCount,
		SizeBytes:     b.SizeBytes,
	}
	if b.MemorySummary != nil {
		out.MemorySummary = &gen.DiagnosticBundleMemorySummary{
			JavaUsedMb:        b.MemorySummary.JavaUsedMB,
			JavaMaxMb:         b.MemorySummary.JavaMaxMB,
			NativeAllocatedMb: b.MemorySummary.NativeAllocatedMB,
			TrimLevel:         b.MemorySummary.TrimLevel,
		}
	}
	return out
}
