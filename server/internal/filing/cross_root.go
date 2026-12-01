package filing

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// SniffHeadInRoot 在受限 os.Root 句柄内只读读取普通文件头部（拒绝符号链接与非普通文件）。
func SniffHeadInRoot(root *os.Root, rel string, maxBytes int) ([]byte, os.FileInfo, error) {
	if root == nil {
		return nil, nil, errors.New("filing: root 句柄为空")
	}
	linfo, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return nil, nil, ErrSourceNotRegular
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return nil, nil, ErrSourceNotRegular
	}
	if maxBytes <= 0 {
		maxBytes = RecommendedHeadBytes
	}
	head := make([]byte, maxBytes)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, nil, err
	}
	return head[:n], finfo, nil
}

// FileSHA256InRoot 在受限 os.Root 句柄内计算普通文件尺寸与 SHA-256（拒绝符号链接与非普通文件）。
func FileSHA256InRoot(root *os.Root, rel string) (Digest, error) {
	if root == nil {
		return Digest{}, errors.New("filing: root 句柄为空")
	}
	linfo, err := root.Lstat(rel)
	if err != nil {
		return Digest{}, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return Digest{}, ErrSourceNotRegular
	}
	f, err := root.Open(rel)
	if err != nil {
		return Digest{}, err
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return Digest{}, err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return Digest{}, ErrSourceNotRegular
	}
	hasher := sha256.New()
	if _, err := io.Copy(hasher, f); err != nil {
		return Digest{}, err
	}
	return Digest{Size: finfo.Size(), SHA256: hex.EncodeToString(hasher.Sum(nil))}, nil
}

// CopyFileVerifiedBetweenRoots 通过双 os.Root 句柄完成跨根复制 + SHA-256 回读复核（D-10）。
// 两端均受各自 os.Root 约束、拒绝符号链接逃逸，目标以 O_EXCL 创建严防覆盖；失败自动清目标且源不动。
func CopyFileVerifiedBetweenRoots(srcRoot *os.Root, srcRel string, dstRoot *os.Root, dstRel string) (Digest, error) {
	if srcRoot == nil || dstRoot == nil {
		return Digest{}, errors.New("filing: 跨根复制需要双 os.Root 句柄")
	}
	linfo, err := srcRoot.Lstat(srcRel)
	if err != nil {
		return Digest{}, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return Digest{}, ErrSourceNotRegular
	}
	in, err := srcRoot.Open(srcRel)
	if err != nil {
		return Digest{}, err
	}
	defer func() {
		if cerr := in.Close(); cerr != nil {
			slog.Debug("filing: 关闭跨根复制源句柄失败", "error", cerr)
		}
	}()
	info, err := in.Stat()
	if err != nil {
		return Digest{}, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		return Digest{}, ErrSourceNotRegular
	}

	out, err := dstRoot.OpenFile(dstRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return Digest{}, fmt.Errorf("%w: %s", ErrMoveTargetExists, dstRel)
		}
		return Digest{}, err
	}
	hasher := sha256.New()
	written, err := copyBody(io.MultiWriter(out, hasher), in)
	if err == nil && written != info.Size() {
		err = fmt.Errorf("复制字节数 %d 与源大小 %d 不符", written, info.Size())
	}
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return Digest{}, errors.Join(err, closeErr)
	}

	srcDigest := Digest{Size: info.Size(), SHA256: hex.EncodeToString(hasher.Sum(nil))}
	if err := dstRoot.Chtimes(dstRel, info.ModTime(), info.ModTime()); err != nil {
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return Digest{}, err
	}
	dstDigest, err := FileSHA256InRoot(dstRoot, dstRel)
	if err != nil {
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return Digest{}, err
	}
	if dstDigest != srcDigest {
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return Digest{}, fmt.Errorf("%w: src=%+v dst=%+v", ErrCopyVerifyFailed, srcDigest, dstDigest)
	}
	return srcDigest, nil
}

// MoveFileBetweenRoots 通过双 os.Root 句柄执行跨根移动（读根→库根、库根→回收站、回收站→库根、库根→库根）。
// 双端先验普通文件、禁符号链接、禁覆写与根内路径边界；优先同卷原子 renameFn（默认 os.Rename），
// 遇跨卷错误时退化为双 os.Root 句柄流式复制 + 保留 mtime + 删源。
func MoveFileBetweenRoots(srcRoot *os.Root, srcRel string, dstRoot *os.Root, dstRel string, renameFn func(string, string) error) error {
	if srcRoot == nil || dstRoot == nil {
		return errors.New("filing: 跨根移动需要双 os.Root 句柄")
	}
	srcAbs, dstAbs, err := ValidateCrossRootMoveEndpoints(srcRoot, srcRel, dstRoot, dstRel)
	if err != nil {
		return err
	}
	if renameFn == nil {
		renameFn = os.Rename
	}
	if err := renameFn(srcAbs, dstAbs); err == nil {
		return nil
	} else if !isCrossDeviceErr(err) {
		return fmt.Errorf("%w: 跨根改名 %s -> %s: %w", ErrMoveDidNotCreateTarget, srcRel, dstRel, err)
	}
	if err := copyFileBetweenRoots(srcRoot, srcRel, dstRoot, dstRel); err != nil {
		return err
	}
	return srcRoot.Remove(srcRel)
}

// ValidateCrossRootMoveEndpoints 对双 os.Root 跨根移动的两端执行统一安全预检：
// 源端必须为普通文件（禁符号链接）、目标端必须不存在（防覆盖）且双端绝对路径均在各自根内。
func ValidateCrossRootMoveEndpoints(srcRoot *os.Root, srcRel string, dstRoot *os.Root, dstRel string) (string, string, error) {
	srcInfo, err := srcRoot.Lstat(srcRel)
	if err != nil {
		return "", "", fmt.Errorf("%w: 检查源路径 %s: %w", ErrMoveDidNotCreateTarget, srcRel, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.Mode().IsRegular() {
		return "", "", fmt.Errorf("%w: %w", ErrMoveDidNotCreateTarget, ErrSourceNotRegular)
	}
	if _, err := dstRoot.Lstat(dstRel); err == nil {
		return "", "", fmt.Errorf("%w: %s", ErrMoveTargetExists, dstRel)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", "", fmt.Errorf("%w: 检查目标路径 %s: %w", ErrMoveDidNotCreateTarget, dstRel, err)
	}
	srcAbs := filepath.Join(srcRoot.Name(), srcRel)
	dstAbs := filepath.Join(dstRoot.Name(), dstRel)
	if !PathWithinRoot(srcRoot.Name(), srcAbs) || !PathWithinRoot(dstRoot.Name(), dstAbs) {
		return "", "", fmt.Errorf("%w: %w", ErrMoveDidNotCreateTarget, ErrPathEscape)
	}
	return srcAbs, dstAbs, nil
}

// RemovePartialCopyBetweenRoots 是双 os.Root 版本的保守半截副本清理：
// 仅当目标严格小于源且两者均为普通文件时经 dstRoot.Remove 清理，疑似完整副本绝不删除。
func RemovePartialCopyBetweenRoots(srcRoot *os.Root, srcRel string, dstRoot *os.Root, dstRel string) error {
	if srcRoot == nil || dstRoot == nil {
		return errors.New("filing: 双根清理需要非空 os.Root 句柄")
	}
	si, err := srcRoot.Lstat(srcRel)
	if err != nil {
		return fmt.Errorf("stat 源文件 %s: %w", srcRel, err)
	}
	if si.Mode()&os.ModeSymlink != 0 || !si.Mode().IsRegular() {
		return ErrSourceNotRegular
	}
	di, err := dstRoot.Lstat(dstRel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat 目标残留 %s: %w", dstRel, err)
	}
	if di.Mode()&os.ModeSymlink != 0 || !di.Mode().IsRegular() {
		return nil
	}
	if di.Size() >= si.Size() {
		return nil
	}
	return dstRoot.Remove(dstRel)
}

func copyFileBetweenRoots(srcRoot *os.Root, srcRel string, dstRoot *os.Root, dstRel string) error {
	linfo, err := srcRoot.Lstat(srcRel)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return ErrSourceNotRegular
	}
	in, err := srcRoot.Open(srcRel)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := in.Close(); cerr != nil {
			slog.Debug("filing: 关闭双根复制源句柄失败", "error", cerr)
		}
	}()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(linfo, info) {
		return ErrSourceNotRegular
	}
	out, err := dstRoot.OpenFile(dstRel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s", ErrMoveTargetExists, dstRel)
		}
		return err
	}
	if _, err := copyBody(out, in); err != nil {
		copyErr := errors.Join(err, out.Close())
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return copyErr
	}
	if err := out.Sync(); err != nil {
		syncErr := errors.Join(err, out.Close())
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return syncErr
	}
	if err := out.Close(); err != nil {
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return err
	}
	if err := dstRoot.Chtimes(dstRel, info.ModTime(), info.ModTime()); err != nil {
		cleanupFailedCopyInRoot(dstRoot, dstRel)
		return err
	}
	return nil
}

func cleanupFailedCopyInRoot(dstRoot *os.Root, dstRel string) {
	if err := dstRoot.Remove(dstRel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("filing: 清理双根复制失败半截副本失败", "path", dstRel, "err", err)
	}
}
