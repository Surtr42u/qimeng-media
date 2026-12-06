package mediawrite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"qimeng-media/server/internal/filing"
	"qimeng-media/server/internal/scanner"
	"qimeng-media/server/internal/store"
	"qimeng-media/server/internal/store/db"
)

// IntentRecoveryReport 汇总服务启动时对残留 in-flight file_intents 的幂等恢复结果。
type IntentRecoveryReport struct {
	Total          int
	Resolved       int
	CleanedStaging int
	RolledBack     int
	Skipped        int
}

func (s *Service) newIntent(kind, libraryID, assetID, sourcePath, targetPath, stagingPath, payloadJSON string) store.FileIntent {
	now := store.FormatTimestamp(s.now())
	return store.FileIntent{
		IntentID:    uuid.NewString(),
		Kind:        kind,
		LibraryID:   libraryID,
		AssetID:     assetID,
		SourcePath:  sourcePath,
		TargetPath:  targetPath,
		StagingPath: stagingPath,
		PayloadJSON: payloadJSON,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
}

func (s *Service) deleteIntentBestEffort(ctx context.Context, intentID string) {
	if intentID == "" || s.conn == nil {
		return
	}
	if err := store.DeleteFileIntent(ctx, s.conn, intentID); err != nil {
		s.logger.Warn("清理文件意图失败（重启恢复将幂等收敛）", "intentId", intentID, "err", err)
	}
}

// RecoverFileIntents 扫描并幂等恢复进程崩溃残留的 in-flight file_intents（Phase 4 D-10）。
// 仅依赖磁盘与数据库既有事实做安全收敛：
//   - 常态下 file_intents 为空表，立即返回零开销；
//   - 路径越界、符号链接或库根不可用时记告警并安全跳过，绝不误删原件；
//   - upload_publish/replace 残留暂存清隔离暂存，已落盘原件永不删除；
//   - move 半途崩溃（磁盘已移至目标、DB 仍在源路径）经 RenameInRoot 原子回滚回原位；
//   - ingest_local 半途崩溃（文件已落盘库内、DB 未建行）自动补齐索引并同事务清意图。
type recoveredAssetRef struct {
	libraryID string
	assetID   string
}

type moveIntentPayload struct {
	SourceLibraryID string `json:"sourceLibraryId,omitempty"`
}

func intentGateIDs(intent store.FileIntent) []string {
	if intent.Kind == store.FileIntentMove && intent.PayloadJSON != "" {
		var payload moveIntentPayload
		if err := json.Unmarshal([]byte(intent.PayloadJSON), &payload); err == nil &&
			payload.SourceLibraryID != "" && payload.SourceLibraryID != intent.LibraryID {
			if payload.SourceLibraryID < intent.LibraryID {
				return []string{payload.SourceLibraryID, intent.LibraryID}
			}
			return []string{intent.LibraryID, payload.SourceLibraryID}
		}
	}
	return []string{intent.LibraryID}
}

func (s *Service) RecoverFileIntents(ctx context.Context) (IntentRecoveryReport, error) {
	if s.conn == nil {
		return IntentRecoveryReport{}, nil
	}
	intents, err := store.ListFileIntents(ctx, s.conn)
	if err != nil {
		return IntentRecoveryReport{}, fmt.Errorf("mediawrite: 查询残留文件意图: %w", err)
	}
	report := IntentRecoveryReport{Total: len(intents)}
	var needEnrich []recoveredAssetRef
	for _, intent := range intents {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if err := withSortedLibraryGates(intentGateIDs(intent), func() error {
			if ref, ok := s.recoverOneIntent(ctx, intent, &report); ok {
				needEnrich = append(needEnrich, ref)
			}
			return nil
		}); err != nil {
			return report, err
		}
	}
	// 富化在库锁外执行，避免与扫描/富化事务嵌套持锁。
	for _, ref := range needEnrich {
		if err := s.enrichAsset(ctx, ref.libraryID, ref.assetID); err != nil {
			s.logger.Warn("意图恢复补齐资产后富化失败（待重扫自愈）", "assetId", ref.assetID, "err", err)
		}
	}
	return report, nil
}

func (s *Service) recoverOneIntent(ctx context.Context, intent store.FileIntent, report *IntentRecoveryReport) (recoveredAssetRef, bool) {
	lib, err := s.q.GetLibrary(ctx, intent.LibraryID)
	if err != nil {
		s.logger.Warn("文件意图恢复跳过：关联媒体库不可用（保留原件与意图）",
			"intentId", intent.IntentID, "kind", intent.Kind, "libraryId", intent.LibraryID, "err", err)
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	targetRel, err := filing.NormalizeRelPath(intent.TargetPath)
	if err != nil || !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(targetRel))) {
		s.logger.Warn("文件意图恢复拦截：目标路径越界或不合法（绝不删除文件）",
			"intentId", intent.IntentID, "kind", intent.Kind, "targetPath", intent.TargetPath)
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	var stagingRel string
	if intent.StagingPath != "" {
		stagingRel, err = filing.NormalizeRelPath(intent.StagingPath)
		if err != nil || !filing.PathWithinRoot(lib.RootPath, filepath.Join(lib.RootPath, filepath.FromSlash(stagingRel))) {
			s.logger.Warn("文件意图恢复拦截：暂存路径越界或不合法（绝不删除文件）",
				"intentId", intent.IntentID, "kind", intent.Kind, "stagingPath", intent.StagingPath)
			report.Skipped++
			return recoveredAssetRef{}, false
		}
	}
	root, err := os.OpenRoot(lib.RootPath)
	if err != nil {
		s.logger.Warn("文件意图恢复跳过：无法打开库根",
			"intentId", intent.IntentID, "libraryId", lib.ID, "err", err)
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	defer filing.CloseRoot(root)

	switch intent.Kind {
	case store.FileIntentUploadPublish:
		s.recoverPublishIntent(ctx, root, lib, intent, targetRel, stagingRel, report)
	case store.FileIntentReplace:
		s.recoverReplaceIntent(ctx, root, lib, intent, targetRel, stagingRel, report)
	case store.FileIntentDedupMerge:
		s.recoverDedupMergeIntent(ctx, root, lib, intent, report)
	case store.FileIntentMove:
		s.recoverMoveIntent(ctx, root, lib, intent, targetRel, report)
	case store.FileIntentIngestLocal:
		return s.recoverIngestLocalIntent(ctx, root, lib, intent, targetRel, stagingRel, report)
	default:
		s.logger.Warn("文件意图恢复跳过：未知意图类型", "intentId", intent.IntentID, "kind", intent.Kind)
		report.Skipped++
	}
	return recoveredAssetRef{}, false
}

func (s *Service) recoverPublishIntent(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel, stagingRel string,
	report *IntentRecoveryReport,
) {
	targetExists, targetSafe, err := inspectRegularInRoot(root, filepath.FromSlash(targetRel))
	if err != nil || !targetSafe {
		s.logger.Warn("文件意图恢复拦截：目标为符号链接/非普通文件或读取失败",
			"intentId", intent.IntentID, "targetPath", targetRel, "err", err)
		report.Skipped++
		return
	}
	_, dbErr := s.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: lib.ID, RelPath: targetRel})
	if dbErr != nil && !errors.Is(dbErr, sql.ErrNoRows) {
		s.logger.Warn("文件意图恢复查询资产失败", "intentId", intent.IntentID, "err", dbErr)
		report.Skipped++
		return
	}
	dbExists := dbErr == nil

	// 暂存文件独立清理：仅清理确认位于库内、非符号链接且不同于目标路径的普通暂存文件。
	cleaned := false
	if stagingRel != "" && stagingRel != targetRel {
		ok, removed := s.cleanRegularStagingInRoot(root, intent.IntentID, filepath.FromSlash(stagingRel))
		if !ok {
			report.Skipped++
			return
		}
		cleaned = removed
	}

	if targetExists && !dbExists {
		// 文件已落盘但 DB 尚未提交：绝不删除已落盘原件，留待扫描补索引并收敛意图。
		s.logger.Warn("检测到已落盘但未入库的发布意图（保留原件待扫描补索引）",
			"intentId", intent.IntentID, "libraryId", lib.ID, "targetPath", targetRel)
	}
	if err := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); err != nil {
		s.logger.Warn("删除已恢复的发布意图失败", "intentId", intent.IntentID, "err", err)
		report.Skipped++
		return
	}
	if !targetExists && cleaned {
		report.CleanedStaging++
	} else {
		report.Resolved++
	}
}

func (s *Service) recoverMoveIntent(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel string,
	report *IntentRecoveryReport,
) {
	srcLib := lib
	srcRoot := root
	sameLibrary := true
	if intent.PayloadJSON != "" {
		var payload moveIntentPayload
		if err := json.Unmarshal([]byte(intent.PayloadJSON), &payload); err != nil {
			s.logger.Warn("移动意图恢复拦截：载荷解析失败（保留原件与意图）",
				"intentId", intent.IntentID, "err", err)
			report.Skipped++
			return
		}
		if payload.SourceLibraryID != "" && payload.SourceLibraryID != lib.ID {
			sameLibrary = false
			var err error
			srcLib, err = s.q.GetLibrary(ctx, payload.SourceLibraryID)
			if err != nil {
				s.logger.Warn("跨库移动意图恢复跳过：源媒体库不可用（保留原件与意图）",
					"intentId", intent.IntentID, "sourceLibraryId", payload.SourceLibraryID, "err", err)
				report.Skipped++
				return
			}
		}
	}

	sourceRel, err := filing.NormalizeRelPath(intent.SourcePath)
	if err != nil || !filing.PathWithinRoot(srcLib.RootPath, filepath.Join(srcLib.RootPath, filepath.FromSlash(sourceRel))) {
		s.logger.Warn("移动意图恢复拦截：源路径越界或不合法",
			"intentId", intent.IntentID, "sourceLibraryId", srcLib.ID, "sourcePath", intent.SourcePath)
		report.Skipped++
		return
	}
	if !sameLibrary {
		srcRoot, err = os.OpenRoot(srcLib.RootPath)
		if err != nil {
			s.logger.Warn("跨库移动意图恢复跳过：无法打开源库根（保留原件与意图）",
				"intentId", intent.IntentID, "sourceLibraryId", srcLib.ID, "err", err)
			report.Skipped++
			return
		}
		defer filing.CloseRoot(srcRoot)
	}

	srcOS, dstOS := filepath.FromSlash(sourceRel), filepath.FromSlash(targetRel)
	srcExists, srcSafe, srcErr := inspectRegularInRoot(srcRoot, srcOS)
	dstExists, dstSafe, dstErr := inspectRegularInRoot(root, dstOS)
	if srcErr != nil || dstErr != nil || !srcSafe || !dstSafe {
		s.logger.Warn("移动意图恢复拦截：源/目标为符号链接或检查失败",
			"intentId", intent.IntentID, "srcErr", srcErr, "dstErr", dstErr)
		report.Skipped++
		return
	}

	asset, err := s.q.GetAsset(ctx, intent.AssetID)
	if errors.Is(err, sql.ErrNoRows) {
		if !srcExists && !dstExists {
			if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
				report.Resolved++
				return
			}
		}
		s.logger.Warn("移动意图恢复跳过：关联资产已不存在且磁盘仍有文件（保留原件）", "intentId", intent.IntentID)
		report.Skipped++
		return
	}
	if err != nil {
		s.logger.Warn("移动意图恢复查询资产失败", "intentId", intent.IntentID, "err", err)
		report.Skipped++
		return
	}

	// Windows / 不区分大小写文件系统上仅大小写改名崩溃时，srcExists 与 dstExists 均命中同一物理文件：
	// 读取父目录真实目录项名判定磁盘处于源大小写还是目标大小写（P1-3）。
	if sameLibrary && asset.LibraryID == lib.ID && srcExists && dstExists {
		if same, caseErr := filing.IsCaseOnlySameFileInRoot(root, srcOS, dstOS); caseErr == nil && same {
			s.recoverCaseOnlyMoveIntent(ctx, root, intent, asset, sourceRel, targetRel, srcOS, dstOS, report)
			return
		}
	}

	// 1) DB 已指向目标库与目标路径且目标在盘 → 事务已提交，幂等删意图。
	if asset.LibraryID == lib.ID && asset.RelPath == targetRel && dstExists {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
			report.Resolved++
		} else {
			report.Skipped++
		}
		return
	}
	// 2) DB 仍在源库与源路径：若文件未动则删意图；若文件已移至目标且源已消失则安全回滚回源库原位。
	if asset.LibraryID == srcLib.ID && asset.RelPath == sourceRel {
		if srcExists && !dstExists {
			if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
				report.Resolved++
			} else {
				report.Skipped++
			}
			return
		}
		if !srcExists && dstExists {
			var rbErr error
			if sameLibrary {
				rbErr = s.renameFile(root, dstOS, srcOS)
			} else {
				if srcDir := dirOfRelPath(sourceRel); srcDir != "" {
					rbErr = srcRoot.MkdirAll(filepath.FromSlash(srcDir), dirPerm)
				}
				if rbErr == nil {
					rbErr = s.moveBetweenRoots(root, dstOS, srcRoot, srcOS)
					if rbErr != nil {
						s.cleanupMoveResidueBetweenRoots(root, dstOS, srcRoot, srcOS)
					}
				}
			}
			if rbErr != nil {
				s.logger.Error("移动意图启动回滚失败（保留原件与意图）",
					"intentId", intent.IntentID, "fromLib", lib.ID, "from", targetRel, "toLib", srcLib.ID, "to", sourceRel, "err", rbErr)
				report.Skipped++
				return
			}
			if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
				report.RolledBack++
			} else {
				report.Skipped++
			}
			return
		}
	}
	s.logger.Warn("移动意图磁盘与库态不匹配，保守跳过（不删除任何原件）",
		"intentId", intent.IntentID, "assetLib", asset.LibraryID, "srcLib", srcLib.ID, "targetLib", lib.ID,
		"dbRel", asset.RelPath, "srcExists", srcExists, "dstExists", dstExists)
	report.Skipped++
}

func (s *Service) recoverCaseOnlyMoveIntent(
	ctx context.Context,
	root *os.Root,
	intent store.FileIntent,
	asset db.Asset,
	sourceRel, targetRel, srcOS, dstOS string,
	report *IntentRecoveryReport,
) {
	actualName, ok, err := readExactEntryNameInRoot(root, sourceRel)
	if err != nil || !ok {
		s.logger.Warn("大小写改名意图恢复读取真实目录项失败，保守跳过",
			"intentId", intent.IntentID, "sourceRel", sourceRel, "err", err)
		report.Skipped++
		return
	}
	srcBase, dstBase := path.Base(sourceRel), path.Base(targetRel)
	if asset.RelPath == targetRel && actualName == dstBase {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
			report.Resolved++
		} else {
			report.Skipped++
		}
		return
	}
	if asset.RelPath == sourceRel && actualName == srcBase {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
			report.Resolved++
		} else {
			report.Skipped++
		}
		return
	}
	if asset.RelPath == sourceRel && actualName == dstBase {
		if err := s.renameFile(root, dstOS, srcOS); err != nil {
			s.logger.Error("大小写改名意图启动回滚失败（保留原件与意图）",
				"intentId", intent.IntentID, "from", targetRel, "to", sourceRel, "err", err)
			report.Skipped++
			return
		}
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr == nil {
			report.RolledBack++
		} else {
			report.Skipped++
		}
		return
	}
	s.logger.Warn("大小写改名意图目录项与库态不匹配，保守跳过",
		"intentId", intent.IntentID, "dbRel", asset.RelPath, "actualName", actualName)
	report.Skipped++
}

func readExactEntryNameInRoot(root *os.Root, rel string) (string, bool, error) {
	dir := path.Dir(rel)
	base := path.Base(rel)
	entries, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return "", false, err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), base) {
			return entry.Name(), true, nil
		}
	}
	return "", false, nil
}

func (s *Service) recoverIngestLocalIntent(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel, stagingRel string,
	report *IntentRecoveryReport,
) (recoveredAssetRef, bool) {
	targetExists, targetSafe, err := inspectRegularInRoot(root, filepath.FromSlash(targetRel))
	if err != nil || !targetSafe {
		s.logger.Warn("ingest_local 意图恢复拦截：目标非普通文件或读取失败",
			"intentId", intent.IntentID, "targetPath", targetRel, "err", err)
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	cleaned := false
	if stagingRel != "" && stagingRel != targetRel {
		ok, removed := s.cleanRegularStagingInRoot(root, intent.IntentID, filepath.FromSlash(stagingRel))
		if !ok {
			report.Skipped++
			return recoveredAssetRef{}, false
		}
		cleaned = removed
	}

	_, dbErr := s.q.GetAssetByPath(ctx, db.GetAssetByPathParams{LibraryID: lib.ID, RelPath: targetRel})
	if dbErr != nil && !errors.Is(dbErr, sql.ErrNoRows) {
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	// 目标已落盘且 DB 已有行，或目标未落盘：直接清理意图。
	if dbErr == nil || !targetExists {
		if delErr := store.DeleteFileIntent(ctx, s.conn, intent.IntentID); delErr != nil {
			report.Skipped++
			return recoveredAssetRef{}, false
		}
		if !targetExists && cleaned {
			report.CleanedStaging++
		} else {
			report.Resolved++
		}
		return recoveredAssetRef{}, false
	}

	// 目标已落盘但 DB 未入库：先复核预期字节数，避免把半截损坏文件盲目入库（P1-2）。
	return s.commitRecoveredIngestLocal(ctx, root, lib, intent, targetRel, report)
}

func (s *Service) commitRecoveredIngestLocal(
	ctx context.Context,
	root *os.Root,
	lib db.Library,
	intent store.FileIntent,
	targetRel string,
	report *IntentRecoveryReport,
) (recoveredAssetRef, bool) {
	fileName := path.Base(targetRel)
	mediaType, ok := scanner.ClassifyMedia(fileName)
	if !ok {
		s.logger.Warn("ingest_local 意图目标非受支持媒体扩展名，保留原件跳过",
			"intentId", intent.IntentID, "targetPath", targetRel)
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	fi, err := root.Stat(filepath.FromSlash(targetRel))
	if err != nil || !fi.Mode().IsRegular() {
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	if intent.PayloadJSON != "" {
		var payload ingestLocalIntentPayload
		if err := json.Unmarshal([]byte(intent.PayloadJSON), &payload); err != nil {
			s.logger.Warn("ingest_local 意图载荷解析失败，保守跳过（保留原件）",
				"intentId", intent.IntentID, "err", err)
			report.Skipped++
			return recoveredAssetRef{}, false
		}
		if payload.ExpectedSize > 0 && fi.Size() != payload.ExpectedSize {
			s.logger.Warn("ingest_local 意图目标大小与预期不符，拒绝将残缺文件入库（保留原件与意图）",
				"intentId", intent.IntentID, "targetPath", targetRel,
				"actualSize", fi.Size(), "expectedSize", payload.ExpectedSize)
			report.Skipped++
			return recoveredAssetRef{}, false
		}
	}
	now := store.FormatTimestamp(s.now())
	params := db.UpsertAssetParams{
		AssetID:   newUploadAssetID(),
		LibraryID: lib.ID,
		RelPath:   targetRel,
		FileName:  fileName,
		MediaType: mediaType,
		SizeBytes: fi.Size(),
		Mtime:     store.FormatTimestamp(fi.ModTime()),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if mediaType == scanner.MediaTypeVideo && s.thumbs != nil {
		targetAbs := filepath.Join(lib.RootPath, filepath.FromSlash(targetRel))
		if probeRes, perr := s.thumbs.ProbeVideo(ctx, targetAbs); perr != nil {
			s.logger.Warn("ingest_local 恢复视频探测失败，元数据留空待重探", "path", targetRel, "err", perr)
		} else if probeRes != nil {
			params.DurationMs = sql.NullInt64{Int64: probeRes.Duration.Milliseconds(), Valid: true}
			params.Width = sql.NullInt64{Int64: int64(probeRes.Width), Valid: true}
			params.Height = sql.NullInt64{Int64: int64(probeRes.Height), Valid: true}
		}
	}
	asset, err := s.persistUploadedAsset(ctx, params, nil, "", intent.IntentID, "")
	if err != nil {
		s.logger.Warn("ingest_local 意图补齐资产记录失败（保留原件与意图）",
			"intentId", intent.IntentID, "targetPath", targetRel, "err", err)
		report.Skipped++
		return recoveredAssetRef{}, false
	}
	report.Resolved++
	return recoveredAssetRef{libraryID: lib.ID, assetID: asset.AssetID}, true
}

func (s *Service) cleanRegularStagingInRoot(root *os.Root, intentID, stagingOS string) (ok bool, removed bool) {
	exists, safe, err := inspectRegularInRoot(root, stagingOS)
	if err != nil || !safe {
		s.logger.Warn("文件意图恢复拦截：暂存路径为符号链接/非普通文件，拒绝删除",
			"intentId", intentID, "stagingPath", stagingOS, "err", err)
		return false, false
	}
	if !exists {
		return true, false
	}
	if err := root.Remove(stagingOS); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.logger.Warn("清理残留暂存文件失败", "intentId", intentID, "stagingPath", stagingOS, "err", err)
		return false, false
	}
	return true, true
}

// inspectRegularInRoot 检查根内相对路径：不存在返回 (false, true, nil)；
// 存在且为非符号链接普通文件返回 (true, true, nil)；符号链接/目录等返回 (true, false, nil)。
func inspectRegularInRoot(root *os.Root, relOS string) (exists bool, safeRegular bool, err error) {
	info, err := root.Lstat(relOS)
	if errors.Is(err, fs.ErrNotExist) {
		return false, true, nil
	}
	if err != nil {
		return false, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return true, false, nil
	}
	return true, true, nil
}
