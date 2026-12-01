// Package hashbackfill 实现 P2 存量资产 SHA-256 后台单并发限速补算 Worker（Phase 4 D-08）。
//
// 核心契约：
//   - 严格单并发，按 asset_id 游标分批（<=256/批）枚举启用库中 content_sha256 为空的资产；
//   - 接入 bgbudget 让路调度与 RateLimitedReader 流式读限速，遇扫描、缩略图忙碌或前台 10s 活跃即暂停；
//   - 经 os.Root 打开并拒绝符号链接/非普通文件，写回前二次复核同一常规文件与 size+mtime，
//     SQL 采用条件更新严防覆盖并发修改或已有哈希。
package hashbackfill
