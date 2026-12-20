package diagbundle

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"qimeng-media/server/internal/applog"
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
