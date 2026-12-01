package thumbnail

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestMKVDisguisedAsMP4Integration 验证真实 Matroska(.mkv) 改名为 .mp4 时：
// 魔数探测返回 [-f matroska]，可正常探测时长/宽高并抽取代表帧生成 1024px 单档缩略图；
// sm/md/lg 复用同一磁盘文件且原件字节零修改。
func TestMKVDisguisedAsMP4Integration(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	gen := NewGenerator(filepath.Join(dir, "data"), nil, Options{})
	t.Cleanup(gen.Close)

	rawMKV := filepath.Join(dir, "real.mkv")
	var buf bytes.Buffer
	if err := run(context.Background(), DefaultFFmpegBin, &buf,
		"-y", "-f", "lavfi", "-i", "color=red:size=1280x720:rate=10:duration=2",
		"-pix_fmt", "yuv420p", "-f", "matroska", rawMKV,
	); err != nil {
		t.Fatalf("合成 Matroska 测试视频失败: %v", err)
	}
	disguised := filepath.Join(dir, "disguised.mp4")
	if err := os.Rename(rawMKV, disguised); err != nil {
		t.Fatalf("重命名伪装 .mp4 失败: %v", err)
	}
	beforeBytes, err := os.ReadFile(disguised)
	if err != nil {
		t.Fatal(err)
	}
	if got := inputFormatArgs(disguised); len(got) != 2 || got[0] != "-f" || got[1] != "matroska" {
		t.Fatalf("容器头探测应返回 [-f matroska]，得到 %v", got)
	}
	probe, err := gen.ProbeVideo(context.Background(), disguised)
	if err != nil {
		t.Fatalf("ProbeVideo(MKV伪装MP4) 失败: %v", err)
	}
	if diff := probe.Duration - 2*time.Second; diff > 300*time.Millisecond || diff < -300*time.Millisecond {
		t.Errorf("时长 = %v，期望 2s±300ms", probe.Duration)
	}
	if probe.Width != 1280 || probe.Height != 720 {
		t.Errorf("宽高 = %dx%d，期望 1280x720", probe.Width, probe.Height)
	}
	const assetID = "asset-mkv-as-mp4"
	if err := gen.Ensure(context.Background(), assetID, disguised, KindVideo, []Size{SizeGrid}); err != nil {
		t.Fatalf("Ensure(MKV伪装MP4) 失败: %v", err)
	}
	version, err := gen.sourceVersion(disguised)
	if err != nil {
		t.Fatal(err)
	}
	dst := gen.VersionedPath(assetID, SizeDefault, version)
	if w, h := ffprobeImageSize(t, dst); w != int(SizeDefault) || h != 576 {
		t.Errorf("1280x720 缩放为 1024px 单档期望 1024x576，得到 %dx%d", w, h)
	}
	infoBefore, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := gen.Ensure(context.Background(), assetID, disguised, KindVideo, []Size{SizeSmall, SizePreview}); err != nil {
		t.Fatalf("Ensure(sm/lg) 复用单档失败: %v", err)
	}
	infoAfter, err := os.Stat(dst)
	if err != nil || !infoAfter.ModTime().Equal(infoBefore.ModTime()) {
		t.Fatalf("sm/lg 请求不应重写单档缓存: err=%v", err)
	}
	if afterBytes, err := os.ReadFile(disguised); err != nil || !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("探测或抽帧意外修改了原件字节")
	}
}

// TestMP4DisguisedAsMKVIntegration 验证反向容器错配（真实 MP4 改名为 .mkv）。
func TestMP4DisguisedAsMKVIntegration(t *testing.T) {
	requireFFmpeg(t)
	dir := t.TempDir()
	gen := NewGenerator(filepath.Join(dir, "data"), nil, Options{})
	t.Cleanup(gen.Close)

	rawMP4 := makeSolidVideo(t, dir, "blue", 2)
	disguised := filepath.Join(dir, "reverse.mkv")
	if err := os.Rename(rawMP4, disguised); err != nil {
		t.Fatalf("重命名伪装 .mkv 失败: %v", err)
	}
	if got := inputFormatArgs(disguised); len(got) != 2 || got[0] != "-f" || got[1] != "mov" {
		t.Fatalf("反向错配应返回 [-f mov]，得到 %v", got)
	}
	if _, err := gen.ProbeVideo(context.Background(), disguised); err != nil {
		t.Fatalf("ProbeVideo(MP4伪装MKV) 失败: %v", err)
	}
	if err := gen.Ensure(context.Background(), "asset-mp4-as-mkv", disguised, KindVideo, []Size{SizeDefault}); err != nil {
		t.Fatalf("Ensure(MP4伪装MKV) 失败: %v", err)
	}
}

// TestSpoofedBadVideoHeaderFailsCleanlyIntegration 验证伪造非视频坏头（纯文本与截断 EBML 魔数）
// 改名 .mp4 时干净报错，不在缓存目录留下半成品或临时残片。
func TestSpoofedBadVideoHeaderFailsCleanlyIntegration(t *testing.T) {
	requireFFmpeg(t)
	badCases := []struct {
		name string
		data []byte
	}{
		{"纯文本伪装MP4", []byte("not a valid video stream at all\n")},
		{"伪造EBML头后接垃圾", append([]byte{0x1A, 0x45, 0xDF, 0xA3, 0x9F}, bytes.Repeat([]byte{0xFF}, 64)...)},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			gen := NewGenerator(filepath.Join(t.TempDir(), "data"), nil, Options{})
			t.Cleanup(gen.Close)

			badPath := filepath.Join(t.TempDir(), "corrupt.mp4")
			if err := os.WriteFile(badPath, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := gen.ProbeVideo(context.Background(), badPath); err == nil {
				t.Fatal("坏文件 ProbeVideo 应报错")
			}
			if err := gen.Ensure(context.Background(), "asset-bad", badPath, KindVideo, []Size{SizeDefault}); err == nil {
				t.Fatal("坏文件 Ensure 应报错")
			}
			if n, err := gen.CountOnDisk(); err != nil || n != 0 {
				t.Fatalf("坏文件失败后不得在 thumbs/ 留下缓存或临时残片：count=%d err=%v", n, err)
			}
		})
	}
}
