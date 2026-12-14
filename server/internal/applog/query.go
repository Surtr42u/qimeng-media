package applog

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// Query 按过滤条件只读查询服务端日志（新→旧）；若内存缓冲未能覆盖目标时间范围且落盘已启用，
// 自动回读近期 jsonl 文件（受限于 maxFiles 与 maxDiskScanLines，有界并发安全）。
func (s *RotatingStore) Query(filter QueryFilter) QueryResult {
	if s == nil {
		return QueryResult{Items: []Entry{}}
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = DefaultQueryLimit
	}
	if limit > MaxQueryLimit {
		limit = MaxQueryLimit
	}
	levelFilter := strings.ToLower(strings.TrimSpace(filter.Level))
	queryLower := strings.ToLower(strings.TrimSpace(filter.Query))

	s.mu.Lock()
	fileEnabled := s.fileEnabled
	memEntries := s.snapshotRingLocked()
	needDisk := fileEnabled && shouldReadDisk(memEntries, s.memoryCapacity, filter.Since)
	if needDisk && s.activeFile != nil {
		_ = s.activeFile.Sync()
	}
	logDir := s.logDir
	s.mu.Unlock()

	source := memEntries
	if needDisk {
		if diskEntries := readRecentDiskEntries(logDir); len(diskEntries) > 0 {
			source = diskEntries
		}
	}

	items := make([]Entry, 0, min(limit, len(source)))
	totalMatched := 0
	for i := len(source) - 1; i >= 0; i-- {
		e := source[i]
		if !matchEntry(e, levelFilter, filter.Since, filter.Until, queryLower) {
			continue
		}
		totalMatched++
		if len(items) < limit {
			items = append(items, sanitizeEntryForRead(e))
		}
	}
	return QueryResult{
		Items:              items,
		TotalMatched:       totalMatched,
		FileLoggingEnabled: fileEnabled,
	}
}

func (s *RotatingStore) snapshotRingLocked() []Entry {
	out := make([]Entry, s.ringSize)
	for i := 0; i < s.ringSize; i++ {
		out[i] = s.ring[(s.ringHead+i)%s.memoryCapacity]
	}
	return out
}

func shouldReadDisk(mem []Entry, capacity int, since *time.Time) bool {
	if len(mem) == 0 {
		return true
	}
	if since != nil && since.Before(mem[0].Time) {
		return true
	}
	return len(mem) >= capacity
}

func readRecentDiskEntries(logDir string) []Entry {
	files := listLogFiles(logDir)
	if len(files) == 0 {
		return nil
	}
	// 从最新文件向前扫描最多 maxDiskScanLines 行，再恢复旧→新顺序供调用方倒序筛选。
	chunks := make([][]Entry, 0, len(files))
	remaining := maxDiskScanLines
	for i := len(files) - 1; i >= 0 && remaining > 0; i-- {
		entries := readSingleLogFile(files[i].path, remaining)
		if len(entries) == 0 {
			continue
		}
		chunks = append(chunks, entries)
		remaining -= len(entries)
	}
	total := 0
	for _, chunk := range chunks {
		total += len(chunk)
	}
	merged := make([]Entry, 0, total)
	for i := len(chunks) - 1; i >= 0; i-- {
		merged = append(merged, chunks[i]...)
	}
	return merged
}

func readSingleLogFile(path string, maxLines int) []Entry {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), maxScannerLine)
	var entries []Entry
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var e Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		entries = append(entries, e)
		if len(entries) > maxLines {
			entries = entries[len(entries)-maxLines:]
		}
	}
	return entries
}

func matchEntry(e Entry, levelFilter string, since, until *time.Time, queryLower string) bool {
	if levelFilter != "" && !strings.EqualFold(e.Level, levelFilter) {
		return false
	}
	if since != nil && e.Time.Before(*since) {
		return false
	}
	if until != nil && e.Time.After(*until) {
		return false
	}
	if queryLower == "" {
		return true
	}
	if strings.Contains(strings.ToLower(e.Msg), queryLower) ||
		strings.Contains(strings.ToLower(e.RequestID), queryLower) {
		return true
	}
	for k, v := range e.Attrs {
		if strings.Contains(strings.ToLower(k), queryLower) ||
			strings.Contains(strings.ToLower(v), queryLower) {
			return true
		}
	}
	return false
}

func sanitizeEntryForRead(e Entry) Entry {
	out := Entry{
		Time:      e.Time.UTC(),
		Level:     strings.ToLower(strings.TrimSpace(e.Level)),
		Msg:       RedactString(e.Msg),
		RequestID: RedactString(e.RequestID),
	}
	if len(e.Attrs) > 0 {
		attrs := make(map[string]string, len(e.Attrs))
		for k, v := range e.Attrs {
			if IsSensitiveKey(k) {
				attrs[k] = redactedPlaceholder
			} else {
				attrs[k] = RedactString(v)
			}
		}
		out.Attrs = attrs
	}
	return out
}
