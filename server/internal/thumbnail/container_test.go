package thumbnail

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func makeFTYPHeader(brand string) []byte {
	hdr := make([]byte, 16)
	binary.BigEndian.PutUint32(hdr[0:4], 16)
	copy(hdr[4:8], "ftyp")
	copy(hdr[8:12], brand)
	return hdr
}

func makeMPEGTSHeader(stride, offset int) []byte {
	hdr := make([]byte, offset+stride*2+1)
	hdr[offset] = 0x47
	hdr[offset+stride] = 0x47
	hdr[offset+stride*2] = 0x47
	return hdr
}

func TestSniffContainerFormat(t *testing.T) {
	avi := []byte("RIFF\x24\x00\x00\x00AVI ")
	webp := []byte("RIFF\x24\x00\x00\x00WEBP")
	flv := []byte{'F', 'L', 'V', 0x01, 0x05, 0x00, 0x00, 0x00, 0x09}
	ogg := []byte{'O', 'g', 'g', 'S', 0x00, 0x02}
	ebml := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F, 0x42, 0x86, 0x81}

	cases := []struct {
		name   string
		header []byte
		want   string
	}{
		{"Matroska/WebM EBML", ebml, "matroska"},
		{"MP4 ftyp isom", makeFTYPHeader("isom"), "mov"},
		{"QuickTime ftyp qt", makeFTYPHeader("qt  "), "mov"},
		{"HEIC 静图不强转 mov", makeFTYPHeader("heic"), ""},
		{"AVIF 静图不强转 mov", makeFTYPHeader("avif"), ""},
		{"JPEG 2000 静图不强转 mov", makeFTYPHeader("jp2 "), ""},
		{"JPEG XL 静图不强转 mov", makeFTYPHeader("jxl "), ""},
		{"FLV", flv, "flv"},
		{"AVI", avi, "avi"},
		{"WebP 不误判为 AVI", webp, ""},
		{"Ogg", ogg, "ogg"},
		{"ASF/WMV", asfGUID, "asf"},
		{"MPEG-TS 188B", makeMPEGTSHeader(188, 0), "mpegts"},
		{"M2TS 192B", makeMPEGTSHeader(192, 4), "mpegts"},
		{"截断 EBML 坏头", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x00}, ""},
		{"纯文本坏头", []byte("not a video file at all"), ""},
		{"PNG 静图头", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR"), ""},
		{"JPEG 静图头", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}, ""},
		{"空输入", nil, ""},
	}
	for _, tc := range cases {
		if got := sniffContainerFormat(tc.header); got != tc.want {
			t.Errorf("%s: sniffContainerFormat = %q，期望 %q", tc.name, got, tc.want)
		}
	}
}

func TestInputFormatArgsForHeader(t *testing.T) {
	ebml := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F}
	mp4 := makeFTYPHeader("isom")
	flv := []byte{'F', 'L', 'V', 0x01, 0x05, 0x00, 0x00, 0x00, 0x09}

	cases := []struct {
		name   string
		path   string
		header []byte
		want   []string
	}{
		{"MKV伪装MP4强制matroska", "clip.mp4", ebml, []string{"-f", "matroska"}},
		{"MKV正常扩展名不覆盖", "clip.mkv", ebml, nil},
		{"WebM正常扩展名不覆盖", "clip.webm", ebml, nil},
		{"MP4伪装MKV强制mov", "clip.mkv", mp4, []string{"-f", "mov"}},
		{"MP4正常扩展名不覆盖", "clip.MP4", mp4, nil},
		{"FLV伪装MP4强制flv", "clip.mp4", flv, []string{"-f", "flv"}},
		{"未知坏头不强行指定格式", "bad.mp4", []byte("<html>404</html>"), nil},
	}
	for _, tc := range cases {
		if got := inputFormatArgsForHeader(tc.path, tc.header); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: inputFormatArgsForHeader(%q) = %v，期望 %v", tc.name, tc.path, got, tc.want)
		}
	}
}

func TestInputFormatArgsBoundedDiskRead(t *testing.T) {
	dir := t.TempDir()
	// 写一个大于 containerHeaderMaxBytes 的 EBML 头部文件，伪装 .mp4：只读头部即可识别。
	disguised := filepath.Join(dir, "disguised.mp4")
	payload := append([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F}, bytes.Repeat([]byte{0x01}, containerHeaderMaxBytes*2)...)
	if err := os.WriteFile(disguised, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := inputFormatArgs(disguised); !reflect.DeepEqual(got, []string{"-f", "matroska"}) {
		t.Fatalf("磁盘探测伪装 MP4 期望 [-f matroska]，得到 %v", got)
	}
	// 不存在文件与目录必须干净返回 nil（由下游 ffprobe/ffmpeg 报告权威错误）。
	if got := inputFormatArgs(filepath.Join(dir, "missing.mp4")); got != nil {
		t.Fatalf("不存在文件应返回 nil，得到 %v", got)
	}
	if got := inputFormatArgs(dir); got != nil {
		t.Fatalf("目录应返回 nil，得到 %v", got)
	}
}

func TestParseTagDuration(t *testing.T) {
	cases := []struct {
		name string
		tags map[string]string
		want float64
	}{
		{"MKV标准DURATION标签", map[string]string{"DURATION": "00:01:02.500000000"}, 62.5},
		{"小写键兼容", map[string]string{"duration": "01:00:00.000"}, 3600},
		{"纯秒数兜底", map[string]string{"DURATION": "12.5"}, 12.5},
		{"非法格式返回0", map[string]string{"DURATION": "invalid"}, 0},
		{"负值返回0", map[string]string{"DURATION": "-00:00:05"}, 0},
		{"中间段负值返回0", map[string]string{"DURATION": "00:-01:05"}, 0},
		{"缺失返回0", nil, 0},
	}
	for _, tc := range cases {
		if got := parseTagDuration(tc.tags); got != tc.want {
			t.Errorf("%s: parseTagDuration = %v，期望 %v", tc.name, got, tc.want)
		}
	}
}
