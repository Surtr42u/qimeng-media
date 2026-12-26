// protocol_test.go：ffmpeg/ffprobe 输入侧协议白名单参数的单测（2026-10-17
// 安全加固）。锁死"白名单只允许 file"与"参数以 -protocol_whitelist 开头"，
// 防止后续改动把唯一防线改回默认全协议集合。
package thumbnail

import (
	"runtime"
	"strconv"
	"testing"
)

// TestInputProtocolArgs 锁定输入侧协议白名单参数形态：ffmpeg/ffprobe 的
// -protocol_whitelist 必须为 file（库内媒体是不可信输入，禁止 http/https/
// concat 等外部引用面）。
func TestInputProtocolArgs(t *testing.T) {
	args := inputProtocolArgs()
	if len(args) != 2 {
		t.Fatalf("inputProtocolArgs 应为 2 个参数，得到 %v", args)
	}
	if args[0] != "-protocol_whitelist" {
		t.Errorf("参数名 = %q，期望 -protocol_whitelist", args[0])
	}
	if args[1] != "file" {
		t.Errorf("协议白名单 = %q，期望 file（库内媒体只允许本地文件输入）", args[1])
	}
}

// TestFFmpegThreadsConvergence 锁定 ffmpeg 单子进程线程数分档自适应策略：
// ≤2 核→1、3–4 核→2、5–8 核→3（DXP4800 Plus 6T 等中端 NAS）、≥9 核→4（PC/高核宿主机），
// 在发挥多核解码吞吐的同时避免不设上限引发解码帧缓冲暴涨。
func TestFFmpegThreadsConvergence(t *testing.T) {
	cases := []struct {
		cpus int
		want int
	}{
		{0, 1},
		{1, 1},
		{2, 1},
		{3, 2},
		{4, 2},
		{5, 3},
		{6, 3},
		{8, 3},
		{9, 4},
		{16, 4},
	}
	for _, tc := range cases {
		if got := ffmpegThreadsForCPUs(tc.cpus); got != tc.want {
			t.Errorf("ffmpegThreadsForCPUs(%d) = %d, want %d", tc.cpus, got, tc.want)
		}
	}
	args := ffmpegThreadArgs()
	wantArg := strconv.Itoa(ffmpegThreadsForCPUs(runtime.GOMAXPROCS(0)))
	if len(args) != 2 || args[0] != "-threads" || args[1] != wantArg {
		t.Fatalf("ffmpegThreadArgs() = %v, want [-threads %s]", args, wantArg)
	}
}
