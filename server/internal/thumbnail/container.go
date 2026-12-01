package thumbnail

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// containerHeaderMaxBytes 是视频容器魔数探测的读取上限（4 KiB，只读文件头不扫全文件）。
// 覆盖 EBML/Matroska、ISO BMFF ftyp、FLV、RIFF/AVI、Ogg、ASF 以及 3 包 188/192B MPEG-TS。
const containerHeaderMaxBytes = 4096

var (
	ebmlMagic = []byte{0x1A, 0x45, 0xDF, 0xA3}
	asfGUID   = []byte{
		0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11,
		0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C,
	}
)

// isoBMFFImageBrands 是基于 ISO BMFF (ftyp) 的静图格式主品牌：不能当作视频 mov
// 强行覆盖 demuxer，以免影响 ReadImageDimensions 对 HEIF/AVIF/JPEG 2000/JPEG XL 的 ffprobe 探测。
var isoBMFFImageBrands = map[string]bool{
	"heic": true,
	"heix": true,
	"hevc": true,
	"hevx": true,
	"heim": true,
	"heis": true,
	"mif1": true,
	"msf1": true,
	"avif": true,
	"avis": true,
	"jp2 ": true,
	"jpx ": true,
	"jpm ": true,
	"jxl ": true,
}

// containerExpectedExts 定义各 FFmpeg 视频 demuxer 对应的常规扩展名集合。
// 仅当文件头魔数对应的容器与文件名扩展名不一致时才显式传 `-f <demuxer>`，
// 避免改写正常文件的探测行为，同时彻底修复如 `.mkv` 伪装 `.mp4` 时的 demuxer 误判。
var containerExpectedExts = map[string]map[string]bool{
	"matroska": {".mkv": true, ".webm": true, ".mka": true, ".mks": true, ".mk3d": true},
	"mov":      {".mp4": true, ".mov": true, ".m4v": true, ".m4a": true, ".3gp": true, ".3g2": true},
	"flv":      {".flv": true, ".f4v": true},
	"avi":      {".avi": true},
	"ogg":      {".ogg": true, ".ogv": true, ".oga": true, ".ogm": true},
	"asf":      {".asf": true, ".wmv": true, ".wma": true},
	"mpegts":   {".ts": true, ".m2ts": true, ".mts": true},
}

// sniffContainerFormat 仅依据有界文件头字节识别明确的视频容器对应的 FFmpeg demuxer 名。
// 无法确定（坏头、纯文本、静图等）一律返回空串，由上游 ffmpeg/ffprobe 按常规探测或报错。
func sniffContainerFormat(header []byte) string {
	switch {
	case len(header) >= 5 && bytes.Equal(header[:4], ebmlMagic) && header[4] != 0:
		// EBML 头魔数（Matroska / WebM 共用 FFmpeg 的 matroska,webm demuxer）。
		return "matroska"
	case isISOBMFFVideo(header):
		return "mov"
	case len(header) >= 9 && bytes.Equal(header[:4], []byte{'F', 'L', 'V', 0x01}) &&
		header[4]&0xFA == 0 && binary.BigEndian.Uint32(header[5:9]) >= 9:
		return "flv"
	case len(header) >= 12 && bytes.Equal(header[:4], []byte("RIFF")) && bytes.Equal(header[8:12], []byte("AVI ")):
		return "avi"
	case len(header) >= 5 && bytes.Equal(header[:4], []byte("OggS")) && header[4] == 0x00:
		return "ogg"
	case len(header) >= len(asfGUID) && bytes.Equal(header[:len(asfGUID)], asfGUID):
		return "asf"
	case isMPEGTS(header):
		return "mpegts"
	default:
		return ""
	}
}

func isISOBMFFVideo(header []byte) bool {
	if len(header) < 12 || !bytes.Equal(header[4:8], []byte("ftyp")) {
		return false
	}
	boxSize := binary.BigEndian.Uint32(header[:4])
	if boxSize != 1 && boxSize < 12 {
		return false
	}
	brand := header[8:12]
	for _, b := range brand {
		if b < 0x20 || b > 0x7E {
			return false
		}
	}
	return !isoBMFFImageBrands[strings.ToLower(string(brand))]
}

func isMPEGTS(header []byte) bool {
	const (
		tsPacketBytes   = 188
		m2tsPacketBytes = 192
		tsSyncByte      = 0x47
	)
	if len(header) >= tsPacketBytes*2+1 &&
		header[0] == tsSyncByte && header[tsPacketBytes] == tsSyncByte && header[tsPacketBytes*2] == tsSyncByte {
		return true
	}
	if len(header) >= m2tsPacketBytes*2+5 &&
		header[4] == tsSyncByte && header[4+m2tsPacketBytes] == tsSyncByte && header[4+m2tsPacketBytes*2] == tsSyncByte {
		return true
	}
	return false
}

// inputFormatArgsForHeader 根据文件扩展名与实测文件头决定是否需要显式指定 `-f <demuxer>`。
// 返回的 demuxer 名严格来自固定编译期常量集合，绝不透传文件内容或用户输入。
func inputFormatArgsForHeader(path string, header []byte) []string {
	demuxer := sniffContainerFormat(header)
	if demuxer == "" {
		return nil
	}
	ext := strings.ToLower(filepath.Ext(path))
	if containerExpectedExts[demuxer][ext] {
		return nil
	}
	return []string{"-f", demuxer}
}

// inputFormatArgs 只读打开目标常规文件的前 containerHeaderMaxBytes 字节，
// 在真实容器头与扩展名不匹配时返回 `["-f", demuxer]`（须置于 `-i`/输入路径之前）。
// 打开或读取失败（例如文件不存在）静默返回 nil，交由后续 ffmpeg/ffprobe 报告权威错误。
func inputFormatArgs(path string) []string {
	if path == "" {
		return nil
	}
	clean := filepath.Clean(path)
	dir, base := filepath.Dir(clean), filepath.Base(clean)
	if base == "." || base == string(filepath.Separator) {
		return nil
	}
	f, err := os.OpenInRoot(dir, base)
	if err != nil {
		return nil
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			slog.Warn("关闭容器头探测只读文件失败", "error", cerr)
		}
	}()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	buf := make([]byte, containerHeaderMaxBytes)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil
	}
	return inputFormatArgsForHeader(clean, buf[:n])
}
