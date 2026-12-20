package filing

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// maxISOBMFFBoxes 限制 ISO BMFF 顶层 box 遍历步数，防畸形/恶意文件死循环或 DoS。
	maxISOBMFFBoxes = 4096
	// videoProbeTimeout 为可选 ffprobe 容器完整性兜底校验的单次超时上限。
	videoProbeTimeout = 15 * time.Second
	// videoProbeRetryBackoff 为 ffprobe 超时后短退避重试的等待时长。
	videoProbeRetryBackoff = 250 * time.Millisecond
	// videoProbeMaxAttempts 为 ffprobe 单次校验的最大尝试次数（首次 + 1 次超时重试）。
	videoProbeMaxAttempts = 2
	// pngMinBytes 为合法 PNG 最小字节数（8B 签名 + 25B IHDR 块，实际完整 PNG 另需 12B IEND）。
	pngMinBytes = 33
	// pngTailScanBytes 为检查 PNG IEND 结束块时回溯的文件尾窗口。
	pngTailScanBytes = 64
	// jpegTailReadBytes / jpegTailScanBytes 控制跳过尾部 0x00 填充后回溯检查 JPEG EOI（FF D9）的有界窗口。
	jpegTailReadBytes = 256
	jpegTailScanBytes = 64
	// jpegFallbackMaxScanBytes / maxJPEGSegments / jpegScanChunkBytes 限制 Motion Photo 等非尾 EOI JPEG 的有界分段回退扫描上限。
	jpegFallbackMaxScanBytes int64 = 64 << 20
	maxJPEGSegments                = 4096
	jpegScanChunkBytes             = 32 << 10
	// gifTailReadBytes 控制跳过尾部 0x00 填充后检查 GIF 结束符（0x3B）的有界窗口。
	gifTailReadBytes = 64
	// gifMinBytes 为合法 GIF 最小字节数（6B 签名 + 7B 逻辑屏幕描述 + 1B 结束符）。
	gifMinBytes = 14
	// matroskaMinBytes 为 MKV/WebM 纯 Go 头部完整性校验的最小长度阈值（严格 > 32 字节）。
	matroskaMinBytes = 33
)

var (
	// ErrSourceBusy 表示源文件正在写入中或尚未稳定（如下载器仍在刷盘）。
	ErrSourceBusy = errors.New("filing: 源文件正在写入中或尚未稳定")
	// ErrIncompleteMedia 表示媒体文件不完整、已截断或带有未完成下载临时后缀。
	ErrIncompleteMedia = errors.New("filing: 媒体文件不完整或已截断")
	// ErrVideoProbeTimeout 表示 ffprobe 视频容器探测超时（系统或磁盘繁忙，文件未必损坏，可稍后重试）。
	// 与 ErrIncompleteMedia 严格独立，绝不 Unwrap 到 ErrIncompleteMedia。
	ErrVideoProbeTimeout = errors.New("filing: 视频容器探测超时")

	// 以下钩子仅用于包内单测注入超时/重试场景，生产保持默认常量与 exec 实现。
	ffprobeLookPath           = exec.LookPath
	ffprobeCommandRunner      = runFFprobeCommand
	probeTimeoutOverride      = videoProbeTimeout
	probeRetryBackoffOverride = videoProbeRetryBackoff

	pngSignature   = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	pngIENDChunk   = []byte{0x00, 0x00, 0x00, 0x00, 'I', 'E', 'N', 'D', 0xAE, 0x42, 0x60, 0x82}
	jpegSOI        = []byte{0xFF, 0xD8}
	jpegEOI        = []byte{0xFF, 0xD9}
	ebmlMagicBytes = []byte{0x1A, 0x45, 0xDF, 0xA3}

	partialDownloadSuffixes = []string{
		".part",
		".tmp",
		".crdownload",
		".tdl",
		".downloading",
		".aria2",
		".partial",
	}
)

// IncompleteMediaError 携带结构化格式与人类可读中文截断原因，支持 errors.Is(err, ErrIncompleteMedia)。
type IncompleteMediaError struct {
	Format string
	Reason string
}

func (e *IncompleteMediaError) Error() string {
	if e == nil {
		return ErrIncompleteMedia.Error()
	}
	if e.Reason != "" {
		return fmt.Sprintf("%s: %s", ErrIncompleteMedia.Error(), e.Reason)
	}
	return ErrIncompleteMedia.Error()
}

func (e *IncompleteMediaError) Unwrap() error { return ErrIncompleteMedia }

// VideoProbeTimeoutError 表示视频容器探测超时（可稍后重试，绝不 Unwrap 到 ErrIncompleteMedia）。
type VideoProbeTimeoutError struct {
	Attempts int
	Timeout  time.Duration
	Reason   string
}

func (e *VideoProbeTimeoutError) Error() string {
	if e == nil {
		return ErrVideoProbeTimeout.Error()
	}
	if e.Reason != "" {
		return fmt.Sprintf("%s: %s", ErrVideoProbeTimeout.Error(), e.Reason)
	}
	return ErrVideoProbeTimeout.Error()
}

func (e *VideoProbeTimeoutError) Unwrap() error { return ErrVideoProbeTimeout }

// HasPartialDownloadSuffix 不区分大小写识别常见下载器未完成临时后缀（.part/.tmp/.crdownload/.tdl/.downloading/.aria2/.partial）。
func HasPartialDownloadSuffix(name string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(name))
	if trimmed == "" {
		return false
	}
	for _, suffix := range partialDownloadSuffixes {
		if strings.HasSuffix(trimmed, suffix) {
			return true
		}
	}
	return false
}

// MediaTypeForFilename 返回白名单扩展名对应的规范 MediaType（大小写不敏感）。
func MediaTypeForFilename(filename string) (MediaType, bool) {
	mt, ok := allowedExtensions[strings.ToLower(filepath.Ext(filename))]
	return mt, ok
}

// ValidateMediaCompleteness 对已嗅探媒体容器执行毫秒级纯 Go 结构完整性校验（零外部进程、有界 Seek、零大内存分配）。
// 不完整、空文件或越界截断返回 *IncompleteMediaError（满足 errors.Is(err, ErrIncompleteMedia)）。
func ValidateMediaCompleteness(r io.ReaderAt, size int64, mediaType MediaType) error {
	if r == nil {
		return &IncompleteMediaError{Format: string(mediaType), Reason: "无法读取媒体文件内容"}
	}
	if size <= 0 {
		return &IncompleteMediaError{Format: string(mediaType), Reason: "文件为空（0 字节）"}
	}
	switch mediaType {
	case VideoMP4:
		return validateISOBMFF(r, size, "MP4", false)
	case VideoQuickTime:
		return validateISOBMFF(r, size, "MOV", false)
	case ImageAVIF:
		return validateISOBMFF(r, size, "AVIF", true)
	case ImageWEBP:
		return validateWebP(r, size)
	case ImagePNG:
		return validatePNG(r, size)
	case ImageJPEG:
		return validateJPEG(r, size)
	case ImageGIF:
		return validateGIF(r, size)
	case VideoAVI:
		return validateAVI(r, size)
	case VideoMatroska:
		return validateMatroska(r, size, "MKV")
	case VideoWEBM:
		return validateMatroska(r, size, "WebM")
	default:
		return nil
	}
}

// ValidateFileCompletenessInRoot 在受限 os.Root 句柄内校验普通文件的媒体容器完整性（拒绝符号链接与非普通文件）。
func ValidateFileCompletenessInRoot(root *os.Root, rel string, mediaType MediaType) error {
	if root == nil {
		return errors.New("filing: root 句柄为空")
	}
	linfo, err := root.Lstat(rel)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || !linfo.Mode().IsRegular() {
		return ErrSourceNotRegular
	}
	f, err := root.Open(rel)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	finfo, err := f.Stat()
	if err != nil {
		return err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return ErrSourceNotRegular
	}
	return ValidateMediaCompleteness(f, finfo.Size(), mediaType)
}

// ValidateFileCompleteness 对调用方已锚定的普通文件路径执行媒体容器完整性校验。
func ValidateFileCompleteness(absPath string, mediaType MediaType) error {
	f, err := os.Open(absPath) // #nosec G304 -- 调用方已限定在上传暂存/授权根内
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrSourceNotRegular
	}
	return ValidateMediaCompleteness(f, info.Size(), mediaType)
}

func validateISOBMFF(r io.ReaderAt, size int64, formatLabel string, isAVIF bool) error {
	var (
		offset    int64
		boxCount  int
		seenFTYP  bool
		seenMOOV  bool
		seenMETA  bool
		isAVISSeq bool
		hdr       [8]byte
		ext       [8]byte
		brandBuf  [4]byte
	)
	for offset < size {
		boxCount++
		if boxCount > maxISOBMFFBoxes {
			return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 数量超限或结构异常"}
		}
		rem := size - offset
		if rem < 8 {
			return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 超出文件尾（文件被截断）"}
		}
		if err := readExactAt(r, hdr[:], offset); err != nil {
			return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 读取失败（文件被截断）"}
		}
		size32 := binary.BigEndian.Uint32(hdr[0:4])
		boxType := string(hdr[4:8])

		var boxSize int64
		switch {
		case size32 == 0:
			// ISO/IEC 14496-12：boxSize == 0 表示延伸至 EOF（必须为最后一个顶层 box）。
			boxSize = rem
		case size32 == 1:
			if rem < 16 {
				return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 超出文件尾（文件被截断）"}
			}
			if err := readExactAt(r, ext[:], offset+8); err != nil {
				return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 超出文件尾（文件被截断）"}
			}
			size64 := binary.BigEndian.Uint64(ext[:])
			if size64 < 16 || size64 > math.MaxInt64 {
				return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 长度非法"}
			}
			boxSize = int64(size64)
		case size32 < 8:
			return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 长度非法"}
		default:
			boxSize = int64(size32)
		}

		if boxSize > rem {
			return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 顶层 box 超出文件尾（文件被截断）"}
		}
		switch boxType {
		case "ftyp":
			seenFTYP = true
			if isAVIF && boxSize >= 12 {
				if err := readExactAt(r, brandBuf[:], offset+8); err == nil && string(brandBuf[:]) == "avis" {
					isAVISSeq = true
				}
			}
		case "moov":
			seenMOOV = true
		case "meta":
			seenMETA = true
		}
		offset += boxSize
	}

	if !seenFTYP {
		return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 缺少 ftyp 文件类型原子"}
	}
	if isAVIF {
		if !seenMETA && !(isAVISSeq && seenMOOV) {
			return &IncompleteMediaError{Format: formatLabel, Reason: "AVIF 缺少 meta 元数据原子"}
		}
		return nil
	}
	if !seenMOOV {
		return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 缺少 moov 索引原子"}
	}
	return nil
}

func validateWebP(r io.ReaderAt, size int64) error {
	if size < 12 {
		return &IncompleteMediaError{Format: "WebP", Reason: "WebP 文件过短（已截断）"}
	}
	var hdr [12]byte
	if err := readExactAt(r, hdr[:], 0); err != nil {
		return &IncompleteMediaError{Format: "WebP", Reason: "WebP 头部读取失败（文件被截断）"}
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WEBP" {
		return &IncompleteMediaError{Format: "WebP", Reason: "WebP RIFF 头部标识不合法"}
	}
	riffSize := int64(binary.LittleEndian.Uint32(hdr[4:8]))
	if riffSize < 4 {
		return &IncompleteMediaError{Format: "WebP", Reason: "WebP RIFF 声明长度非法"}
	}
	expected := riffSize + 8
	// 允许极少数文件尾部带 1 字节偶数对齐 padding；只要短于声明长度哪怕 1 字节立即拒收。
	if size < expected || size > expected+1 {
		return &IncompleteMediaError{Format: "WebP", Reason: "WebP RIFF 声明长度与实际文件大小不符"}
	}
	return nil
}

func validatePNG(r io.ReaderAt, size int64) error {
	if size < pngMinBytes {
		return &IncompleteMediaError{Format: "PNG", Reason: "PNG 文件过短（已截断）"}
	}
	var sig [8]byte
	if err := readExactAt(r, sig[:], 0); err != nil || !bytes.Equal(sig[:], pngSignature) {
		return &IncompleteMediaError{Format: "PNG", Reason: "PNG 头部签名不合法"}
	}
	tailLen := min(size, int64(pngTailScanBytes))
	var tailBuf [pngTailScanBytes]byte
	tail := tailBuf[:tailLen]
	if err := readExactAt(r, tail, size-tailLen); err != nil {
		return &IncompleteMediaError{Format: "PNG", Reason: "PNG 文件尾读取失败（文件被截断）"}
	}
	if !bytes.Contains(tail, pngIENDChunk) {
		return &IncompleteMediaError{Format: "PNG", Reason: "PNG 缺少 IEND 结束块"}
	}
	return nil
}

func validateJPEG(r io.ReaderAt, size int64) error {
	if size < 4 {
		return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 文件过短（已截断）"}
	}
	var head [2]byte
	if err := readExactAt(r, head[:], 0); err != nil || !bytes.Equal(head[:], jpegSOI) {
		return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 缺少 SOI 起始标记"}
	}
	tailLen := min(size, int64(jpegTailReadBytes))
	var tailBuf [jpegTailReadBytes]byte
	tail := tailBuf[:tailLen]
	if err := readExactAt(r, tail, size-tailLen); err != nil {
		return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 文件尾读取失败（文件被截断）"}
	}
	trimmed := bytes.TrimRight(tail, "\x00")
	if len(trimmed) > jpegTailScanBytes {
		trimmed = trimmed[len(trimmed)-jpegTailScanBytes:]
	}
	if bytes.Contains(trimmed, jpegEOI) {
		return nil
	}
	// Android/Pixel 等动态照片（Motion Photo）会在标准 JPEG EOI (FF D9) 后拼接 MP4/ISOBMFF 尾载荷，
	// 尾 256B 快路径未命中时回退至有界 JPEG segment 步进 + SOS→EOI 扫描，避免误杀合法动态照片。
	return validateJPEGFallback(r, size)
}

func validateJPEGFallback(r io.ReaderAt, size int64) error {
	scanLimit := min(size, jpegFallbackMaxScanBytes)
	offset := int64(2) // 已在 validateJPEG 入口验证 SOI (FF D8)
	seenSOS := false
	var (
		hasPending    bool
		pendingMarker byte
		lenBuf        [2]byte
		scanBuf       []byte
	)

	for segments := 0; segments < maxJPEGSegments; segments++ {
		var marker byte
		if hasPending {
			marker = pendingMarker
			hasPending = false
		} else {
			if offset >= scanLimit {
				break
			}
			var ok bool
			var err error
			marker, offset, ok, err = readJPEGMarker(r, offset, scanLimit)
			if err != nil {
				return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 分段读取失败（文件被截断）"}
			}
			if !ok {
				return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 缺少 EOI 结束标记"}
			}
		}

		switch {
		case marker == 0x00:
			return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 标记结构非法"}
		case marker == 0xD9: // EOI
			if seenSOS {
				return nil
			}
			return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 缺少图像扫描数据"}
		case marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7):
			// 无长度字段的独立标记（SOI/TEM/RST0..RST7）
			continue
		default:
			if offset+2 > size {
				return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 分段长度超出文件尾（文件被截断）"}
			}
			if err := readExactAt(r, lenBuf[:], offset); err != nil {
				return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 分段读取失败（文件被截断）"}
			}
			segLen := int64(binary.BigEndian.Uint16(lenBuf[:]))
			if segLen < 2 || offset+segLen > size {
				return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 分段超出文件尾（文件被截断）"}
			}
			offset += segLen
			if marker == 0xDA { // SOS
				seenSOS = true
				if scanBuf == nil {
					scanBuf = make([]byte, jpegScanChunkBytes)
				}
				nextMarker, afterMarker, found, err := scanJPEGEntropy(r, offset, scanLimit, scanBuf)
				if err != nil {
					return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 扫描数据读取失败（文件被截断）"}
				}
				if !found {
					return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 缺少 EOI 结束标记"}
				}
				if nextMarker == 0xD9 {
					return nil
				}
				pendingMarker = nextMarker
				hasPending = true
				offset = afterMarker
			}
		}
	}
	return &IncompleteMediaError{Format: "JPEG", Reason: "JPEG 缺少 EOI 结束标记"}
}

func readJPEGMarker(r io.ReaderAt, start, limit int64) (byte, int64, bool, error) {
	pos := start
	var buf [64]byte
	seenFF := false
	for pos < limit {
		n := min(int64(len(buf)), limit-pos)
		chunk := buf[:n]
		if err := readExactAt(r, chunk, pos); err != nil {
			return 0, pos, false, err
		}
		for i, b := range chunk {
			if !seenFF {
				if b != 0xFF {
					return 0, pos + int64(i), false, nil
				}
				seenFF = true
				continue
			}
			if b == 0xFF {
				continue
			}
			return b, pos + int64(i) + 1, true, nil
		}
		pos += n
	}
	return 0, pos, false, nil
}

func scanJPEGEntropy(r io.ReaderAt, start, limit int64, buf []byte) (byte, int64, bool, error) {
	pos := start
	inFF := false
	for pos < limit {
		chunkLen := min(int64(len(buf)), limit-pos)
		chunk := buf[:chunkLen]
		if err := readExactAt(r, chunk, pos); err != nil {
			return 0, pos, false, err
		}
		i := 0
		for i < len(chunk) {
			if !inFF {
				idx := bytes.IndexByte(chunk[i:], 0xFF)
				if idx < 0 {
					break
				}
				i += idx + 1
				inFF = true
				continue
			}
			b := chunk[i]
			i++
			if b == 0xFF {
				continue
			}
			inFF = false
			if b == 0x00 || (b >= 0xD0 && b <= 0xD7) {
				continue
			}
			return b, pos + int64(i), true, nil
		}
		pos += chunkLen
	}
	return 0, pos, false, nil
}

func validateGIF(r io.ReaderAt, size int64) error {
	if size < gifMinBytes {
		return &IncompleteMediaError{Format: "GIF", Reason: "GIF 文件过短（已截断）"}
	}
	var head [6]byte
	if err := readExactAt(r, head[:], 0); err != nil || (string(head[:]) != "GIF87a" && string(head[:]) != "GIF89a") {
		return &IncompleteMediaError{Format: "GIF", Reason: "GIF 头部签名不合法"}
	}
	tailLen := min(size, int64(gifTailReadBytes))
	var tailBuf [gifTailReadBytes]byte
	tail := tailBuf[:tailLen]
	if err := readExactAt(r, tail, size-tailLen); err != nil {
		return &IncompleteMediaError{Format: "GIF", Reason: "GIF 文件尾读取失败（文件被截断）"}
	}
	trimmed := bytes.TrimRight(tail, "\x00")
	if len(trimmed) == 0 || trimmed[len(trimmed)-1] != 0x3B {
		return &IncompleteMediaError{Format: "GIF", Reason: "GIF 缺少结束标记"}
	}
	return nil
}

func validateAVI(r io.ReaderAt, size int64) error {
	if size < 12 {
		return &IncompleteMediaError{Format: "AVI", Reason: "AVI 文件过短（已截断）"}
	}
	var hdr [12]byte
	if err := readExactAt(r, hdr[:], 0); err != nil {
		return &IncompleteMediaError{Format: "AVI", Reason: "AVI 头部读取失败（文件被截断）"}
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "AVI " {
		return &IncompleteMediaError{Format: "AVI", Reason: "AVI RIFF 头部标识不合法"}
	}
	riffSize := int64(binary.LittleEndian.Uint32(hdr[4:8]))
	if riffSize < 4 {
		return &IncompleteMediaError{Format: "AVI", Reason: "AVI RIFF 声明长度非法"}
	}
	// OpenDML 大 AVI（>2GiB）允许后续附带 AVIX 块，因此要求 size >= riffSize+8。
	if size < riffSize+8 {
		return &IncompleteMediaError{Format: "AVI", Reason: "AVI RIFF 声明长度超出实际文件大小（文件被截断）"}
	}
	return nil
}

func validateMatroska(r io.ReaderAt, size int64, formatLabel string) error {
	if size < matroskaMinBytes {
		return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 文件过短（已截断）"}
	}
	var head [5]byte
	if err := readExactAt(r, head[:], 0); err != nil {
		return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " 头部读取失败（文件被截断）"}
	}
	if !bytes.Equal(head[:4], ebmlMagicBytes) || head[4] == 0 {
		return &IncompleteMediaError{Format: formatLabel, Reason: formatLabel + " EBML 头部不合法或已截断"}
	}
	return nil
}

func readExactAt(r io.ReaderAt, buf []byte, off int64) error {
	n, err := r.ReadAt(buf, off)
	if n == len(buf) && (err == nil || errors.Is(err, io.EOF)) {
		return nil
	}
	if err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}

type ffprobeCompleteOutput struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		CodecType string `json:"codec_type"`
		Duration  string `json:"duration"`
	} `json:"streams"`
}

// ProbeVideoContainerComplete 使用 PATH 上的 ffprobe 对视频做容器完整性兜底校验。
// 若本机未安装 ffprobe，则平滑降级返回 nil（由纯 Go 容器校验兜底）；安装时单次限时 15s（超时短退避重试 1 次）校验存在有效音视频流且时长 > 0。
func ProbeVideoContainerComplete(ctx context.Context, absPath string) error {
	return ProbeVideoContainerCompleteWithBin(ctx, "", absPath)
}

// ProbeVideoContainerCompleteWithBin 允许组合根注入显式配置的 ffprobe 路径（空则回退 PATH 查找 "ffprobe"）。
// 统一附加 `-protocol_whitelist file`（SECURITY 红线），无 shell 拼接；遇到超时短退避重试 1 次，连续超时返回 *VideoProbeTimeoutError。
func ProbeVideoContainerCompleteWithBin(ctx context.Context, ffprobeBin, absPath string) error {
	cleaned := strings.TrimSpace(absPath)
	if cleaned == "" || strings.HasPrefix(cleaned, "-") || !filepath.IsAbs(cleaned) {
		return &IncompleteMediaError{Format: "video", Reason: "视频探测路径必须为合法绝对路径"}
	}
	targetBin := strings.TrimSpace(ffprobeBin)
	if targetBin == "" {
		targetBin = "ffprobe"
	}
	resolvedBin, err := ffprobeLookPath(targetBin)
	if err != nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	timeout := probeTimeoutOverride
	if timeout <= 0 {
		timeout = videoProbeTimeout
	}
	backoff := probeRetryBackoffOverride
	if backoff < 0 {
		backoff = videoProbeRetryBackoff
	}

	args := []string{
		"-v", "error",
		"-protocol_whitelist", "file",
		"-show_entries", "format=duration",
		"-show_entries", "stream=codec_type,duration",
		"-of", "json",
		"-i", cleaned,
	}
	for attempt := 1; attempt <= videoProbeMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		probeCtx, cancel := context.WithTimeout(ctx, timeout)
		stdout, runErr := ffprobeCommandRunner(probeCtx, resolvedBin, args)
		probeErr := probeCtx.Err()
		cancel()
		if runErr == nil {
			return validateFFprobeCompleteJSON(stdout)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(probeErr, context.DeadlineExceeded) || errors.Is(runErr, context.DeadlineExceeded) {
			if attempt < videoProbeMaxAttempts {
				if err := sleepWithContext(ctx, backoff); err != nil {
					return err
				}
				continue
			}
			return &VideoProbeTimeoutError{
				Attempts: attempt,
				Timeout:  timeout,
				Reason:   "视频容器探测超时（磁盘或系统繁忙，文件本身未必损坏，请稍后重试，勿删除或重新下载）",
			}
		}
		return &IncompleteMediaError{Format: "video", Reason: "ffprobe 检测到视频容器不完整或已截断"}
	}
	return &VideoProbeTimeoutError{
		Attempts: videoProbeMaxAttempts,
		Timeout:  timeout,
		Reason:   "视频容器探测超时（磁盘或系统繁忙，文件本身未必损坏，请稍后重试，勿删除或重新下载）",
	}
}

func runFFprobeCommand(ctx context.Context, resolvedBin string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, resolvedBin, args...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	return stdout.Bytes(), err
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func validateFFprobeCompleteJSON(raw []byte) error {
	var parsed ffprobeCompleteOutput
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return &IncompleteMediaError{Format: "video", Reason: "无法解析视频容器元信息（文件可能已截断）"}
	}
	hasMediaStream := false
	hasPositiveDuration := parsePositiveDuration(parsed.Format.Duration)
	for _, st := range parsed.Streams {
		if st.CodecType == "video" || st.CodecType == "audio" {
			hasMediaStream = true
			if !hasPositiveDuration && parsePositiveDuration(st.Duration) {
				hasPositiveDuration = true
			}
		}
	}
	if !hasMediaStream {
		return &IncompleteMediaError{Format: "video", Reason: "视频容器中未检测到有效音视频流"}
	}
	if !hasPositiveDuration {
		return &IncompleteMediaError{Format: "video", Reason: "视频容器缺少有效时长（可能尚未下载完成）"}
	}
	return nil
}

func parsePositiveDuration(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, "N/A") {
		return false
	}
	v, err := strconv.ParseFloat(s, 64)
	return err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0
}
