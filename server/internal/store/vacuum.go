// vacuum.go：库文件在线快照的原子落盘（VACUUM INTO → .tmp → integrity_check → .sha256 → Rename）
// 以及快照完整性与 SHA-256 sidecar 只读校验原语。
//
// 为什么放在 store 包而不是 backup 包：SQL 属 store 边界（ARCHITECTURE §5，
// store 是唯一数据访问层）；backup 包只负责调度/轮转/目录管理，快照执行器
// 由组装方（main）以函数注入，两层解耦各自可测。完整性校验与恢复期核验要经
// SQLite 驱动只读打开快照文件，同属 SQL 边界，故与 VACUUM INTO 同文件。
//
// VACUUM INTO 语义（SQLite ≥3.27）：把当前数据库的一致性快照写入目标文件，
// 主库继续可读可写（WAL 模式下不停服）。为杜绝「半成品被误当成正式快照」或
// 「覆盖已有健康快照」，本实现统一写同目录 .tmp 临时文件 → 只读执行全量
// PRAGMA integrity_check → 流式计算并原子写入 .sha256 sidecar → 原子
// os.Rename 转正；任一步失败均清理临时产物与残留 sidecar。
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// driverName 是 database/sql 注册的 SQLite 驱动名（store.go blank import
// modernc.org/sqlite 完成注册；单一来源，Open 与快照校验共用）。
const driverName = "sqlite"

// integrityCheckSQL 快照全量完整性校验语句：PRAGMA integrity_check 覆盖全部
// B 树、索引交叉一致性、UNIQUE/NOT NULL/CHECK 约束（Phase 1 D-03 从
// quick_check 升级而来，确保恢复前即拦截静默损坏）。
const integrityCheckSQL = "PRAGMA integrity_check"

// integrityCheckOK 是 integrity_check 在健康库上返回的唯一一行结果；出现任何
// 其他行即视为损坏。
const integrityCheckOK = "ok"

// integrityCheckReportMaxLines 校验失败记日志/报错的异常行上限：损坏库可能
// 返回海量行，只取头部（够定性损坏即可——日志纪律见 docs/OBSERVABILITY.md）。
const integrityCheckReportMaxLines = 5

// snapshotReadOnlyDSN 快照校验的只读连接 DSN：mode=ro 经 SQLITE_OPEN_URI
// 由 SQLite 核心转为只读打开（缺文件直接报错，绝不静默建库——空库的
// integrity_check 恰好也是 "ok"，不锁只读会把「快照丢了」误判成「快照完好」），
// 叠加 _query_only=1（连接级 PRAGMA，modernc 驱动原生支持）双保险杜绝任何
// 写路径。
const snapshotReadOnlyDSN = "file:%s?mode=ro&_query_only=1"

// snapshotTempSuffix 是原子写盘阶段使用的同目录临时文件后缀。
const snapshotTempSuffix = ".tmp"

// SnapshotSHA256Suffix 是快照 SHA-256 校验 sidecar 文件后缀（与 backup 包内
// sidecarSHA256Suffix 语义一致，两处注释互指）。
const SnapshotSHA256Suffix = ".sha256"

// snapshotSidecarMode 是 .sha256 sidecar 文件权限，与主库/快照本体共用 dbFileMode（0600，
// 仅服务端属主可读写，符合数据库隐私边界与 gosec G306）。
const snapshotSidecarMode = dbFileMode

// sha256HexLength 是标准 SHA-256 十六进制摘要字符长度（32 字节 = 64 hex）。
const sha256HexLength = 64

// 快照校验与落盘哨兵错误，供调用方与测试按语义判定。
var (
	// ErrIntegrityCheckFailed 表示 integrity_check 可执行但返回了非 "ok" 异常行。
	ErrIntegrityCheckFailed = errors.New("store: integrity_check 结果异常")
	// ErrSnapshotExists 表示目标快照已存在，拒绝覆盖已有健康快照。
	ErrSnapshotExists = errors.New("store: 目标快照已存在，拒绝覆盖")
	// ErrSHA256Mismatch 表示快照内容与同路径 .sha256 sidecar 摘要不匹配。
	ErrSHA256Mismatch = errors.New("store: 快照 SHA-256 摘要校验不匹配")
	// errSnapshotTempExists 表示同路径临时快照文件已存在，拒绝覆写。
	errSnapshotTempExists = errors.New("store: 临时快照文件已存在")
)

// VacuumInto 把 db 的一致性快照原子写入 destPath（VACUUM INTO，在线不停服）：
//  1. 校验 destPath 与同目录 .tmp 均不存在（绝不覆盖已有健康快照）；
//  2. VACUUM INTO 写入同目录 .tmp 临时文件；
//  3. 只读连接执行 PRAGMA integrity_check 并关闭句柄（Windows 释放文件锁）；
//  4. 流式计算 .tmp 的 SHA-256 并原子写入 <destPath>.sha256；
//  5. 再次确认 destPath 不存在后原子 os.Rename 转正；
//
// 任意步骤失败都会清理本次生成的 .tmp 与 .sha256，绝不暴露半成品。
func VacuumInto(db *sql.DB, destPath string) error {
	return vacuumInto(db, destPath, os.Rename)
}

// vacuumInto 是 VacuumInto 的内部实现，允许单测注入 renameFn 确定性验证
// 「转正失败时联动清理 .tmp 与 .sha256、不覆盖健康快照」的故障恢复路径。
func vacuumInto(db *sql.DB, destPath string, renameFn func(string, string) error) error {
	if err := ensurePathAbsent(destPath, ErrSnapshotExists); err != nil {
		return err
	}
	tmpPath := destPath + snapshotTempSuffix
	shaPath := destPath + SnapshotSHA256Suffix
	shaTmpPath := shaPath + snapshotTempSuffix
	if err := ensurePathAbsent(tmpPath, errSnapshotTempExists); err != nil {
		return err
	}
	if err := ensurePathAbsent(shaTmpPath, errSnapshotTempExists); err != nil {
		return err
	}

	if _, err := db.Exec("VACUUM INTO ?", tmpPath); err != nil {
		return cleanupOnFailure(fmt.Errorf("store: VACUUM INTO 快照 %s: %w", destPath, err), tmpPath)
	}
	// VACUUM INTO 新建的临时快照按进程 umask 创建（常见 0644）；转正前立即收紧为 0600，
	// 保证快照本体与 .sha256 sidecar 具备一致的属主只读写边界。
	tightenFilePermission(tmpPath)
	if err := VerifySnapshotIntegrity(tmpPath); err != nil {
		return cleanupOnFailure(fmt.Errorf("store: 快照完整性校验未通过 %s: %w", destPath, err), tmpPath)
	}
	digest, err := ComputeFileSHA256(tmpPath)
	if err != nil {
		return cleanupOnFailure(fmt.Errorf("store: 计算快照 SHA-256 失败 %s: %w", destPath, err), tmpPath)
	}
	sidecarBody := fmt.Sprintf("%s  %s\n", digest, filepath.Base(destPath))
	if err := writeFileSynced(shaTmpPath, []byte(sidecarBody), snapshotSidecarMode); err != nil {
		return cleanupOnFailure(fmt.Errorf("store: 写入快照校验临时文件失败 %s: %w", shaTmpPath, err), tmpPath, shaTmpPath)
	}
	// 转正任何正式文件（含 .sha256）前先二次核验目标快照不存在：
	// 若并发窗口内已有健康快照落盘，只清理本次 .tmp/.sha256.tmp，绝不覆写或误删健康快照的 .sha256。
	if err := ensurePathAbsent(destPath, ErrSnapshotExists); err != nil {
		return cleanupOnFailure(err, tmpPath, shaTmpPath)
	}
	if err := os.Rename(shaTmpPath, shaPath); err != nil {
		return cleanupOnFailure(fmt.Errorf("store: 原子转正校验文件 %s 失败: %w", shaPath, err), tmpPath, shaTmpPath)
	}
	if err := renameFn(tmpPath, destPath); err != nil {
		return cleanupOnFailure(fmt.Errorf("store: 原子转正快照 %s 失败: %w", destPath, err), tmpPath, shaPath)
	}
	return nil
}

// VerifySnapshotIntegrity 以只读方式打开 SQLite 快照并执行全量 PRAGMA integrity_check。
// 本函数严格只读、绝不删除或修改被检文件（热备创建期由 VacuumInto 清理 .tmp，
// 离线恢复命令 restore-snapshot 复用本函数时不会误删用户的快照副本）。
func VerifySnapshotIntegrity(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("store: 快照文件不可访问 %s: %w", path, err)
	}
	if st.IsDir() {
		return fmt.Errorf("store: 快照路径是目录而非文件 %s", path)
	}
	// 连接必须在返回前完全关闭：Windows 下未释放句柄会阻断调用方后续
	// Rename/Remove（连接池归还 ≠ 句柄已关）。
	problems, qerr := runIntegrityCheck(path)
	if qerr != nil {
		slog.Warn("快照 integrity_check 执行失败", "path", path, "err", qerr)
		return fmt.Errorf("store: 执行 integrity_check 失败 %s: %w", path, qerr)
	}
	if len(problems) > 0 {
		report := problems
		if len(report) > integrityCheckReportMaxLines {
			report = report[:integrityCheckReportMaxLines]
		}
		slog.Warn("快照 integrity_check 发现异常", "path", path, "problems", report)
		return fmt.Errorf("%w (%s): %s", ErrIntegrityCheckFailed, path, strings.Join(report, "; "))
	}
	return nil
}

// runIntegrityCheck 在独立只读连接上执行 PRAGMA integrity_check 并确保退出前
// 关闭连接句柄。
func runIntegrityCheck(path string) (problems []string, err error) {
	check, openErr := sql.Open(driverName, sqliteReadOnlyURI(path))
	if openErr != nil {
		return nil, fmt.Errorf("打开快照校验连接失败: %w", openErr)
	}
	defer func() {
		if closeErr := check.Close(); closeErr != nil {
			slog.Warn("store: 关闭快照校验连接失败", "path", path, "error", closeErr)
			if err == nil {
				err = fmt.Errorf("关闭快照校验连接失败: %w", closeErr)
			}
		}
	}()
	return collectIntegrityCheck(check)
}

// collectIntegrityCheck 执行 integrity_check 并收集非 "ok" 的异常行；
// 健康库必须返回至少一行 "ok" 且零异常行。
func collectIntegrityCheck(db *sql.DB) ([]string, error) {
	rows, err := db.Query(integrityCheckSQL)
	if err != nil {
		return nil, fmt.Errorf("执行 integrity_check 失败: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			slog.Warn("store: 关闭 integrity_check 结果集失败", "error", closeErr)
		}
	}()
	var (
		problems []string
		sawOK    bool
	)
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return nil, fmt.Errorf("读取 integrity_check 结果失败: %w", err)
		}
		if line == integrityCheckOK {
			sawOK = true
			continue
		}
		problems = append(problems, line)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历 integrity_check 结果失败: %w", err)
	}
	if len(problems) > 0 {
		return problems, nil
	}
	if !sawOK {
		return nil, errors.New("integrity_check 未返回任何结果")
	}
	return nil, nil
}

// ComputeFileSHA256 流式计算文件的小写十六进制 SHA-256 摘要，返回前关闭句柄。
func ComputeFileSHA256(path string) (digest string, err error) {
	f, openErr := os.Open(path)
	if openErr != nil {
		return "", fmt.Errorf("store: 打开文件计算 SHA-256 %s: %w", path, openErr)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("store: 关闭文件 %s: %w", path, closeErr)
		}
	}()
	h := sha256.New()
	if _, copyErr := io.Copy(h, f); copyErr != nil {
		return "", fmt.Errorf("store: 读取文件计算 SHA-256 %s: %w", path, copyErr)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// VerifySnapshotSHA256 核对快照同路径的 .sha256 sidecar 文件：
//   - 若 .sha256 不存在，返回 (false, "", nil)（兼容升级前旧快照）；
//   - 若 .sha256 存在，严格解析 64 位十六进制摘要并与快照实际 SHA-256 比对，
//     格式非法或摘要不匹配均报错中止。
func VerifySnapshotSHA256(snapshotPath string) (verified bool, digest string, err error) {
	shaPath := snapshotPath + SnapshotSHA256Suffix
	raw, readErr := os.ReadFile(shaPath)
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return false, "", nil
		}
		return false, "", fmt.Errorf("store: 读取快照校验文件 %s: %w", shaPath, readErr)
	}
	expected, parseErr := parseSHA256Sidecar(string(raw))
	if parseErr != nil {
		return false, "", fmt.Errorf("store: 解析快照校验文件 %s: %w", shaPath, parseErr)
	}
	actual, hashErr := ComputeFileSHA256(snapshotPath)
	if hashErr != nil {
		return false, "", hashErr
	}
	if actual != expected {
		return false, "", fmt.Errorf("%w: 期望 %s，实际 %s", ErrSHA256Mismatch, expected, actual)
	}
	return true, actual, nil
}

// parseSHA256Sidecar 解析单行 sha256sum 文本（"<64hex>  <filename>" 或纯 "<64hex>"）。
func parseSHA256Sidecar(content string) (string, error) {
	var lines []string
	for _, rawLine := range strings.Split(strings.TrimSpace(content), "\n") {
		if trimmed := strings.TrimSpace(rawLine); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	if len(lines) != 1 {
		return "", fmt.Errorf("校验文件须恰含 1 条有效记录，实际 %d 条", len(lines))
	}
	fields := strings.Fields(lines[0])
	if len(fields) == 0 {
		return "", errors.New("校验文件为空")
	}
	token := strings.ToLower(fields[0])
	if len(token) != sha256HexLength {
		return "", fmt.Errorf("摘要长度应为 %d 位十六进制，实际 %d 位", sha256HexLength, len(token))
	}
	if _, err := hex.DecodeString(token); err != nil {
		return "", fmt.Errorf("摘要不是合法十六进制: %w", err)
	}
	return token, nil
}

// writeFileSynced 以独占创建模式写文件、Sync 落盘并显式检查 Close 错误。
func writeFileSynced(path string, data []byte, perm fs.FileMode) (err error) {
	f, openErr := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if openErr != nil {
		return fmt.Errorf("创建文件 %s 失败: %w", path, openErr)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("关闭文件 %s 失败: %w", path, closeErr)
		}
	}()
	if _, writeErr := f.Write(data); writeErr != nil {
		return fmt.Errorf("写入文件 %s 失败: %w", path, writeErr)
	}
	if syncErr := f.Sync(); syncErr != nil {
		return fmt.Errorf("刷盘文件 %s 失败: %w", path, syncErr)
	}
	return nil
}

// ensurePathAbsent 断言目标路径不存在；已存在或 Stat 异常均返回错误。
func ensurePathAbsent(path string, existsErr error) error {
	_, err := os.Stat(path)
	if err == nil {
		return fmt.Errorf("%w: %s", existsErr, path)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("store: 检查路径 %s: %w", path, err)
	}
	return nil
}

// cleanupOnFailure 在落盘任一步失败后清理临时文件与残留 sidecar；删除失败不吞，
// 与根因错误 join 一起上抛，防止坏状态静默残留。
func cleanupOnFailure(cause error, paths ...string) error {
	errs := []error{cause}
	for _, p := range paths {
		if rmErr := os.Remove(p); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			errs = append(errs, fmt.Errorf("清理临时文件 %s 失败: %w", p, rmErr))
		}
	}
	return errors.Join(errs...)
}

// sqliteReadOnlyURI 构造 SQLite 只读 URI，并对路径中的 URI 保留字符（%、?、#）
// 做百分号转义，确保 CLI 传入任意合法本机路径时不会被误拆为查询参数。
func sqliteReadOnlyURI(path string) string {
	escaped := filepath.ToSlash(path)
	escaped = strings.ReplaceAll(escaped, "%", "%25")
	escaped = strings.ReplaceAll(escaped, "?", "%3F")
	escaped = strings.ReplaceAll(escaped, "#", "%23")
	return fmt.Sprintf(snapshotReadOnlyDSN, escaped)
}
