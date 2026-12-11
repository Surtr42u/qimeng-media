// Package phashbackfill 负责按 P2 最低优先级单并发后台补算启用库资产的感知哈希（dHash64/pHash64）。
//
// 硬边界（Phase 6 D-13）：
//   - 仅经 os.Root(filepath.Join(dataDir, "thumbs")) 只读打开 Phase 2 生成的 1024px 缩略图，
//     纯 Go 解码计算，绝不读取媒体原件、绝不启动 ffmpeg 子进程、绝不删除原件。
//   - 缩略图尚未生成时温和跳过并计入 MissingThumbAssets，等待预热/懒生成补齐后再自动补算。
//   - 接入 bgbudget P2 让路与流式限速，写回前原子核对启用库与 size_bytes/mtime/updated_at 未漂移。
package phashbackfill
