package filing

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func makeBox(boxType string, payload []byte) []byte {
	total := uint32(8 + len(payload))
	buf := make([]byte, total)
	binary.BigEndian.PutUint32(buf[0:4], total)
	copy(buf[4:8], boxType)
	copy(buf[8:], payload)
	return buf
}

func makeExt64Box(boxType string, payload []byte) []byte {
	total := uint64(16 + len(payload))
	buf := make([]byte, total)
	binary.BigEndian.PutUint32(buf[0:4], 1)
	copy(buf[4:8], boxType)
	binary.BigEndian.PutUint64(buf[8:16], total)
	copy(buf[16:], payload)
	return buf
}

func makeMinimalValidMP4() []byte {
	var out []byte
	out = append(out, makeBox("ftyp", []byte("isom\x00\x00\x02\x00isomiso2"))...)
	out = append(out, makeBox("mdat", []byte("payload-bytes"))...)
	out = append(out, makeBox("moov", []byte("mvhd"))...)
	return out
}

func makeValidPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatalf("编码测试 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

func makeValidJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)), &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("编码测试 JPEG 失败: %v", err)
	}
	return buf.Bytes()
}

func makeValidWebP(payloadLen int) []byte {
	body := make([]byte, 4+payloadLen)
	copy(body[0:4], "WEBP")
	out := make([]byte, 8+len(body))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(body)))
	copy(out[8:], body)
	return out
}

func makeValidGIF() []byte {
	out := make([]byte, 0, 20)
	out = append(out, []byte("GIF89a")...)
	out = append(out, 0x01, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00) // Logical Screen Descriptor (7 bytes)
	out = append(out, 0x3B)                                     // Trailer
	return out
}

func TestHasPartialDownloadSuffix(t *testing.T) {
	positives := []string{
		"video.mp4.part",
		"VIDEO.MP4.PART",
		"clip.tmp",
		"photo.jpg.crdownload",
		"tg_video.mp4.tdl",
		"movie.mkv.downloading",
		"clip.mp4.aria2",
		"image.webp.partial",
		"  nested/a.MP4.TdL  ",
	}
	for _, name := range positives {
		if !HasPartialDownloadSuffix(name) {
			t.Errorf("HasPartialDownloadSuffix(%q) = false, want true", name)
		}
	}
	negatives := []string{
		"",
		"video.mp4",
		"part_01.jpg",
		"tmp_clip.mkv",
		"partial_view.png",
		"photo.webp",
	}
	for _, name := range negatives {
		if HasPartialDownloadSuffix(name) {
			t.Errorf("HasPartialDownloadSuffix(%q) = true, want false", name)
		}
	}
}

func TestValidateMediaCompletenessMP4AndMOV(t *testing.T) {
	validMP4 := makeMinimalValidMP4()
	if err := ValidateMediaCompleteness(bytes.NewReader(validMP4), int64(len(validMP4)), VideoMP4); err != nil {
		t.Fatalf("完整 MP4 应通过校验: %v", err)
	}

	// 64-bit extended size box 合法通过
	extMP4 := append(makeBox("ftyp", []byte("isom\x00\x00\x02\x00")), makeExt64Box("mdat", []byte("abc"))...)
	extMP4 = append(extMP4, makeBox("moov", []byte("ok"))...)
	if err := ValidateMediaCompleteness(bytes.NewReader(extMP4), int64(len(extMP4)), VideoMP4); err != nil {
		t.Fatalf("带 64-bit box 的 MP4 应通过校验: %v", err)
	}

	// boxSize == 0 延伸至 EOF 的合法 moov
	eofMoov := append(makeBox("ftyp", []byte("isom\x00\x00\x02\x00")), []byte{0, 0, 0, 0, 'm', 'o', 'o', 'v', 1, 2, 3}...)
	if err := ValidateMediaCompleteness(bytes.NewReader(eofMoov), int64(len(eofMoov)), VideoMP4); err != nil {
		t.Fatalf("尾部 boxSize==0 的 MP4 应通过校验: %v", err)
	}

	// 完整 MOV (qt  )
	validMOV := append(makeBox("ftyp", []byte("qt  \x00\x00\x00\x00")), makeBox("moov", []byte("mvhd"))...)
	if err := ValidateMediaCompleteness(bytes.NewReader(validMOV), int64(len(validMOV)), VideoQuickTime); err != nil {
		t.Fatalf("完整 MOV 应通过校验: %v", err)
	}

	// 模拟 TG 下载器只写了 ftyp + 截断 mdat（缺 moov）
	tgPartial := append(makeBox("ftyp", []byte("isom\x00\x00\x02\x00")), []byte{0x00, 0x10, 0x00, 0x00, 'm', 'd', 'a', 't', 1, 2, 3, 4}...)
	if err := ValidateMediaCompleteness(bytes.NewReader(tgPartial), int64(len(tgPartial)), VideoMP4); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("TG 半截 MP4 应返回 ErrIncompleteMedia, got %v", err)
	}

	// 仅 ftyp 无 moov（完整 box 但缺索引原子）
	onlyFTYP := makeBox("ftyp", []byte("isom\x00\x00\x02\x00"))
	if err := ValidateMediaCompleteness(bytes.NewReader(onlyFTYP), int64(len(onlyFTYP)), VideoMP4); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("缺 moov 的 MP4 应返回 ErrIncompleteMedia, got %v", err)
	}

	// faststart MP4（moov 在前，mdat 在后）截断 1 字节
	faststart := append(makeBox("ftyp", []byte("isom\x00\x00\x02\x00")), makeBox("moov", []byte("mvhd"))...)
	faststart = append(faststart, makeBox("mdat", []byte("0123456789"))...)
	truncatedFaststart := faststart[:len(faststart)-1]
	if err := ValidateMediaCompleteness(bytes.NewReader(truncatedFaststart), int64(len(truncatedFaststart)), VideoMP4); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("faststart MP4 尾部截断 1 字节应被拦住, got %v", err)
	}

	// 顶层 boxSize < 8 非法
	badSize := append(makeBox("ftyp", []byte("isom\x00\x00\x02\x00")), []byte{0, 0, 0, 4, 'f', 'r', 'e', 'e'}...)
	if err := ValidateMediaCompleteness(bytes.NewReader(badSize), int64(len(badSize)), VideoMP4); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("boxSize<8 应返回 ErrIncompleteMedia, got %v", err)
	}

	// 超过 maxISOBMFFBoxes 防死循环保护
	manyBoxes := makeBox("ftyp", []byte("isom\x00\x00\x02\x00"))
	freeBox := makeBox("free", nil)
	for range maxISOBMFFBoxes + 2 {
		manyBoxes = append(manyBoxes, freeBox...)
	}
	manyBoxes = append(manyBoxes, makeBox("moov", nil)...)
	if err := ValidateMediaCompleteness(bytes.NewReader(manyBoxes), int64(len(manyBoxes)), VideoMP4); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("超限 box 数量应返回 ErrIncompleteMedia, got %v", err)
	}

	// 0 字节文件
	if err := ValidateMediaCompleteness(bytes.NewReader(nil), 0, VideoMP4); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("0 字节文件应返回 ErrIncompleteMedia, got %v", err)
	}
}

func TestValidateMediaCompletenessImages(t *testing.T) {
	// PNG
	validPNG := makeValidPNG(t)
	if err := ValidateMediaCompleteness(bytes.NewReader(validPNG), int64(len(validPNG)), ImagePNG); err != nil {
		t.Fatalf("完整 PNG 应通过校验: %v", err)
	}
	paddedPNG := append(append([]byte{}, validPNG...), 0x00, 0x00)
	if err := ValidateMediaCompleteness(bytes.NewReader(paddedPNG), int64(len(paddedPNG)), ImagePNG); err != nil {
		t.Fatalf("带少量尾部 0 字节的 PNG 应通过校验: %v", err)
	}
	truncPNG := validPNG[:len(validPNG)-1]
	if err := ValidateMediaCompleteness(bytes.NewReader(truncPNG), int64(len(truncPNG)), ImagePNG); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("截断 1 字节的 PNG 应返回 ErrIncompleteMedia, got %v", err)
	}

	// JPEG
	validJPG := makeValidJPEG(t)
	if err := ValidateMediaCompleteness(bytes.NewReader(validJPG), int64(len(validJPG)), ImageJPEG); err != nil {
		t.Fatalf("完整 JPEG 应通过校验: %v", err)
	}
	paddedJPG := append(append([]byte{}, validJPG...), 0x00, 0x00, 0x00)
	if err := ValidateMediaCompleteness(bytes.NewReader(paddedJPG), int64(len(paddedJPG)), ImageJPEG); err != nil {
		t.Fatalf("带尾部 0 填充的 JPEG 应通过校验: %v", err)
	}
	truncJPG := validJPG[:len(validJPG)-2]
	if err := ValidateMediaCompleteness(bytes.NewReader(truncJPG), int64(len(truncJPG)), ImageJPEG); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("缺少 EOI 的 JPEG 应返回 ErrIncompleteMedia, got %v", err)
	}
	// Android/Pixel Motion Photo：合法 JPEG 末尾拼接数 KB MP4（含 ftyp/mdat/moov），尾 256B 不含 FF D9。
	mp4Tail := append(makeBox("ftyp", []byte("mp42\x00\x00\x00\x00mp42isom")), makeBox("mdat", bytes.Repeat([]byte{0x41}, 4096))...)
	mp4Tail = append(mp4Tail, makeBox("moov", []byte("mvhd-motion-photo"))...)
	motionPhoto := append(append([]byte{}, validJPG...), mp4Tail...)
	if err := ValidateMediaCompleteness(bytes.NewReader(motionPhoto), int64(len(motionPhoto)), ImageJPEG); err != nil {
		t.Fatalf("合法 Android Motion Photo 应通过校验: %v", err)
	}
	// 截断 JPEG 即使 APP1 内嵌缩略图含 FF D9，主图缺少 EOI 仍必须被拦截。
	app1Payload := append([]byte("Exif\x00\x00"), 0xFF, 0xD8, 0x01, 0x02, 0xFF, 0xD9)
	app1Seg := make([]byte, 4+len(app1Payload))
	app1Seg[0], app1Seg[1] = 0xFF, 0xE1
	binary.BigEndian.PutUint16(app1Seg[2:4], uint16(2+len(app1Payload)))
	copy(app1Seg[4:], app1Payload)
	truncWithThumbEOI := make([]byte, 0, len(validJPG)+len(app1Seg))
	truncWithThumbEOI = append(truncWithThumbEOI, validJPG[:2]...)
	truncWithThumbEOI = append(truncWithThumbEOI, app1Seg...)
	truncWithThumbEOI = append(truncWithThumbEOI, validJPG[2:len(validJPG)-2]...)
	if err := ValidateMediaCompleteness(bytes.NewReader(truncWithThumbEOI), int64(len(truncWithThumbEOI)), ImageJPEG); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("仅 APP1 缩略图含 FF D9 但主图截断的 JPEG 应返回 ErrIncompleteMedia, got %v", err)
	}

	// WebP
	validWebP := makeValidWebP(16)
	if err := ValidateMediaCompleteness(bytes.NewReader(validWebP), int64(len(validWebP)), ImageWEBP); err != nil {
		t.Fatalf("完整 WebP 应通过校验: %v", err)
	}
	evenPaddedWebP := append(append([]byte{}, validWebP...), 0x00)
	if err := ValidateMediaCompleteness(bytes.NewReader(evenPaddedWebP), int64(len(evenPaddedWebP)), ImageWEBP); err != nil {
		t.Fatalf("尾部 1 字节对齐 padding 的 WebP 应通过校验: %v", err)
	}
	truncWebP := validWebP[:len(validWebP)-1]
	if err := ValidateMediaCompleteness(bytes.NewReader(truncWebP), int64(len(truncWebP)), ImageWEBP); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("截断 1 字节的 WebP 应返回 ErrIncompleteMedia, got %v", err)
	}

	// GIF
	validGIF := makeValidGIF()
	if err := ValidateMediaCompleteness(bytes.NewReader(validGIF), int64(len(validGIF)), ImageGIF); err != nil {
		t.Fatalf("完整 GIF 应通过校验: %v", err)
	}
	paddedGIF := append(append([]byte{}, validGIF...), 0x00, 0x00, 0x00)
	if err := ValidateMediaCompleteness(bytes.NewReader(paddedGIF), int64(len(paddedGIF)), ImageGIF); err != nil {
		t.Fatalf("尾部带 0x00 填充的完整 GIF 应通过校验: %v", err)
	}
	truncGIF := validGIF[:len(validGIF)-1]
	if err := ValidateMediaCompleteness(bytes.NewReader(truncGIF), int64(len(truncGIF)), ImageGIF); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("缺少结束符 0x3B 的 GIF 应返回 ErrIncompleteMedia, got %v", err)
	}
	// 回归：截断 GIF 中间 LZW 数据恰好含 0x3B，但最后非零字节不是 0x3B，必须拦截。
	truncGIFWithMid3B := append(append([]byte{}, validGIF[:len(validGIF)-1]...), 0x3B, 0x11, 0x22, 0x33, 0x00, 0x00)
	if err := ValidateMediaCompleteness(bytes.NewReader(truncGIFWithMid3B), int64(len(truncGIFWithMid3B)), ImageGIF); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("截断 GIF 含中间 0x3B 字节应返回 ErrIncompleteMedia, got %v", err)
	}

	// AVIF
	validAVIF := append(makeBox("ftyp", []byte("avif\x00\x00\x00\x00")), makeBox("meta", []byte("hdlr"))...)
	validAVIF = append(validAVIF, makeBox("mdat", []byte("av1-frame"))...)
	if err := ValidateMediaCompleteness(bytes.NewReader(validAVIF), int64(len(validAVIF)), ImageAVIF); err != nil {
		t.Fatalf("完整 AVIF 应通过校验: %v", err)
	}
	truncAVIF := validAVIF[:len(validAVIF)-2]
	if err := ValidateMediaCompleteness(bytes.NewReader(truncAVIF), int64(len(truncAVIF)), ImageAVIF); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("截断的 AVIF 应返回 ErrIncompleteMedia, got %v", err)
	}
	noMetaAVIF := makeBox("ftyp", []byte("avif\x00\x00\x00\x00"))
	if err := ValidateMediaCompleteness(bytes.NewReader(noMetaAVIF), int64(len(noMetaAVIF)), ImageAVIF); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("缺 meta 的 AVIF 应返回 ErrIncompleteMedia, got %v", err)
	}
}

func TestValidateMediaCompletenessAVIAndMatroska(t *testing.T) {
	// AVI
	avi := make([]byte, 32)
	copy(avi[0:4], "RIFF")
	binary.LittleEndian.PutUint32(avi[4:8], 24)
	copy(avi[8:12], "AVI ")
	if err := ValidateMediaCompleteness(bytes.NewReader(avi), int64(len(avi)), VideoAVI); err != nil {
		t.Fatalf("完整 AVI 应通过校验: %v", err)
	}
	truncAVI := avi[:len(avi)-1]
	if err := ValidateMediaCompleteness(bytes.NewReader(truncAVI), int64(len(truncAVI)), VideoAVI); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("截断的 AVI 应返回 ErrIncompleteMedia, got %v", err)
	}

	// MKV / WebM
	mkv := append([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F}, make([]byte, 40)...)
	if err := ValidateMediaCompleteness(bytes.NewReader(mkv), int64(len(mkv)), VideoMatroska); err != nil {
		t.Fatalf("合法 MKV 头部应通过纯 Go 基础校验: %v", err)
	}
	shortMKV := mkv[:20]
	if err := ValidateMediaCompleteness(bytes.NewReader(shortMKV), int64(len(shortMKV)), VideoWEBM); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("过短 WebM 应返回 ErrIncompleteMedia, got %v", err)
	}
}

func TestValidateFFprobeCompleteJSON(t *testing.T) {
	okJSON := []byte(`{"streams":[{"codec_type":"video"}],"format":{"duration":"12.345"}}`)
	if err := validateFFprobeCompleteJSON(okJSON); err != nil {
		t.Fatalf("合法 ffprobe JSON 应通过: %v", err)
	}
	streamDurJSON := []byte(`{"streams":[{"codec_type":"video","duration":"3.5"}],"format":{"duration":"N/A"}}`)
	if err := validateFFprobeCompleteJSON(streamDurJSON); err != nil {
		t.Fatalf("stream 级正时长应通过: %v", err)
	}
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"空流", `{"streams":[],"format":{"duration":"10.0"}}`},
		{"零时长", `{"streams":[{"codec_type":"video"}],"format":{"duration":"0.0"}}`},
		{"缺失时长", `{"streams":[{"codec_type":"video"}],"format":{}}`},
		{"坏JSON", `{not-json`},
	} {
		if err := validateFFprobeCompleteJSON([]byte(tc.raw)); !errors.Is(err, ErrIncompleteMedia) {
			t.Errorf("%s 应返回 ErrIncompleteMedia, got %v", tc.name, err)
		}
	}
}

func TestProbeVideoContainerCompleteMissingBinaryDegrades(t *testing.T) {
	absTarget := filepath.Join(t.TempDir(), "any.mp4")
	err := ProbeVideoContainerCompleteWithBin(context.Background(), "/no-such-bin/qimeng-missing-ffprobe", absTarget)
	if err != nil {
		t.Fatalf("ffprobe 不存在时应平滑降级返回 nil, got %v", err)
	}
}

func TestProbeVideoContainerCompleteRejectsUnsafePaths(t *testing.T) {
	for _, bad := range []string{"", "   ", "relative.mp4", "-v", "-i/tmp/video.mp4"} {
		err := ProbeVideoContainerCompleteWithBin(context.Background(), "/no-such-bin/qimeng-missing-ffprobe", bad)
		if !errors.Is(err, ErrIncompleteMedia) {
			t.Errorf("非法探测路径 %q 应返回 ErrIncompleteMedia, got %v", bad, err)
		}
	}
}

func TestProbeVideoContainerCompleteIntegration(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("本机未安装 ffmpeg，跳过真实容器集成探测测试")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("本机未安装 ffprobe，跳过真实容器集成探测测试")
	}
	dir := t.TempDir()
	validPath := filepath.Join(dir, "valid.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "color=c=blue:s=64x64:d=0.5", "-pix_fmt", "yuv420p", validPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg 生成测试视频失败（跳过）: %v: %s", err, string(out))
	}
	if err := ProbeVideoContainerComplete(context.Background(), validPath); err != nil {
		t.Fatalf("完整真实视频应通过 ffprobe 校验: %v", err)
	}
	raw, err := os.ReadFile(validPath)
	if err != nil || len(raw) < 64 {
		t.Fatalf("读取测试视频失败: len=%d err=%v", len(raw), err)
	}
	truncPath := filepath.Join(dir, "truncated.mp4")
	if err := os.WriteFile(truncPath, raw[:len(raw)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ProbeVideoContainerComplete(context.Background(), truncPath); !errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("半截视频应被 ffprobe 拒绝并返回 ErrIncompleteMedia, got %v", err)
	}
}

func TestProbeVideoTimeoutRetryAndDistinctError(t *testing.T) {
	origLookPath := ffprobeLookPath
	origRunner := ffprobeCommandRunner
	origTimeout := probeTimeoutOverride
	origBackoff := probeRetryBackoffOverride
	t.Cleanup(func() {
		ffprobeLookPath = origLookPath
		ffprobeCommandRunner = origRunner
		probeTimeoutOverride = origTimeout
		probeRetryBackoffOverride = origBackoff
	})

	ffprobeLookPath = func(file string) (string, error) { return "/mock/ffprobe", nil }
	probeTimeoutOverride = 50 * time.Millisecond
	probeRetryBackoffOverride = 10 * time.Millisecond

	absTarget := filepath.Join(t.TempDir(), "clip.mp4")

	// 1) 首次超时 + 短退避重试成功 -> 返回 nil 且共调用 2 次。
	attempts := 0
	ffprobeCommandRunner = func(ctx context.Context, _ string, _ []string) ([]byte, error) {
		attempts++
		if attempts == 1 {
			return nil, context.DeadlineExceeded
		}
		return []byte(`{"streams":[{"codec_type":"video"}],"format":{"duration":"8.5"}}`), nil
	}
	if err := ProbeVideoContainerCompleteWithBin(context.Background(), "", absTarget); err != nil {
		t.Fatalf("首次超时重试成功应返回 nil, got %v", err)
	}
	if attempts != 2 {
		t.Fatalf("重试成功应调用 2 次, got %d", attempts)
	}

	// 2) 连续两次超时 -> 返回 *VideoProbeTimeoutError（匹配 ErrVideoProbeTimeout 且绝不匹配 ErrIncompleteMedia）。
	attempts = 0
	ffprobeCommandRunner = func(_ context.Context, _ string, _ []string) ([]byte, error) {
		attempts++
		return nil, context.DeadlineExceeded
	}
	err := ProbeVideoContainerCompleteWithBin(context.Background(), "", absTarget)
	if !errors.Is(err, ErrVideoProbeTimeout) {
		t.Fatalf("连续超时应返回 ErrVideoProbeTimeout, got %v", err)
	}
	if errors.Is(err, ErrIncompleteMedia) {
		t.Fatalf("VideoProbeTimeoutError 绝不能 Unwrap 到 ErrIncompleteMedia, got %v", err)
	}
	var timeoutErr *VideoProbeTimeoutError
	if !errors.As(err, &timeoutErr) || timeoutErr.Attempts != videoProbeMaxAttempts {
		t.Fatalf("期望 *VideoProbeTimeoutError(Attempts=%d), got %#v", videoProbeMaxAttempts, err)
	}
	if attempts != videoProbeMaxAttempts {
		t.Fatalf("连续超时应尝试 %d 次, got %d", videoProbeMaxAttempts, attempts)
	}

	// 3) 非超时探测失败（真实容器损坏）-> 不重试，直接返回 ErrIncompleteMedia 且不匹配 ErrVideoProbeTimeout。
	attempts = 0
	ffprobeCommandRunner = func(_ context.Context, _ string, _ []string) ([]byte, error) {
		attempts++
		return nil, errors.New("exit status 1")
	}
	err = ProbeVideoContainerCompleteWithBin(context.Background(), "", absTarget)
	if !errors.Is(err, ErrIncompleteMedia) || errors.Is(err, ErrVideoProbeTimeout) {
		t.Fatalf("非超时失败应返回 ErrIncompleteMedia 而非 ErrVideoProbeTimeout, got %v", err)
	}
	if attempts != 1 {
		t.Fatalf("非超时失败不应重试, got %d 次", attempts)
	}

	// 4) 退避期间父 ctx 取消 -> 立即返回 context.Canceled。
	probeRetryBackoffOverride = 5 * time.Second
	parentCtx, cancel := context.WithCancel(context.Background())
	ffprobeCommandRunner = func(_ context.Context, _ string, _ []string) ([]byte, error) {
		go func() {
			time.Sleep(15 * time.Millisecond)
			cancel()
		}()
		return nil, context.DeadlineExceeded
	}
	err = ProbeVideoContainerCompleteWithBin(parentCtx, "", absTarget)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("父 ctx 取消应返回 context.Canceled, got %v", err)
	}
}
