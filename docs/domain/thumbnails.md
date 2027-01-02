# 媒体类型与缩略图

> 本专题是领域规则正文；[领域目录](../DOMAIN_RULES.md)保留原 §编号。公式与常量保持原义，标记「逐字遵守」者未经用户明确要求不得改变。
> **代码落点**：`server/internal/thumbnail/`、`server/internal/thumbnailwarmup/`、`server/internal/bgbudget/`、`server/internal/httpapi/media.go`。

## 11. 媒体类型与缩略图

### 回填与并发

- **256 键统一预算**：待处理不同表示统一限 `256`（键为最终缓存路径；队列、外层尺寸集合与内层单尺寸共用引用不重复计数），集合元数据上限 `256`。后台最多新增 `255`，恒为新前台保留 `1` 格（单核/1 格预算允许后台用、前台等当前结束）。
- **前后台准入与合并**：后台 `Submit` 非阻塞，满返 `ErrQueueFull` 由回填 `250ms` 可取消背压重试（原件 stat 失败归 `ErrSourceUnavailable` 跳过不中止遍历）；前台先在请求栈等最多 `60s`（可取消，未接纳不启后台体）。同缓存路径前后台合并共享进行中任务，前台可提升已有后台任务并用保留预算；请求取消只离等待、不杀已开始生成。`Close` 停准入、取消根 context 并等待收齐（默认 `60s`）。
- **范围回填与防抖**：开机静默窗（`warmup_delay=60s`）后全量回填；内部库变更按资产/库/全量入待办（最多 `256` 范围键，超限逐级提升至库/全量，不进对外 SSE 载荷），对账间隔 ≥ `30s`，独立 `10min` 全量兜底；游标每次读 `256` 条启用库资产。
- **低并发与 `bgbudget` 让路（D-05 / D-08）**：进程执行闸按 `GOMAXPROCS` 收敛并封顶 `1–4`（4 核→3、≥5 核→4；多核后台仅在总占用 `< 容量-1` 且无前台等待时启动）；单路 `ffmpeg` 解/编码 `-threads` 按核数阶梯分配（`<=2 核→1`、`3–4 核→2`、`5–8 核→3`、`>=9 核→4`）；后台预热工作池并发默认 `warmup_concurrency = 2`（上限 `16`，兼容旧 `workers`）。接入 `bgbudget` P1 让路：P0 前台请求 `5s` 活跃窗内预热自动降并发 `1` + 步进退避；`Generator.HasPendingWork()` 向 P2 哈希补算提供让路信号。尺寸补算与缩略图回填维护有界失败隔离表（`4,096` 条、键为 `(assetID, sizeBytes, mtime)`，指数退避 `30m → 24h`），避免坏文件反复阻塞后台队列。
- **覆盖进度口径**：按启用库资产当前单档（`1024px`）表示已落盘统计（不数孤儿/旧版本），复用全量快照缓存 `30s`（库变更立即失效、局部回填不发布局部分母）；快照不替代原件授权或版本校验。

### 图片尺寸后台准备

- 同一后台回填主管分批补齐缺失/非法尺寸的静图与动图（256 项/页，已知尺寸不碰原件）：JPEG/PNG/GIF 用有界读头解析（JPEG 按 EXIF 方向交换 90° 宽高），其余格式复用带 `-protocol_whitelist file`、5s 超时与后台准入的 `ffprobe`。
- 测量前后复核安全根内常规文件及 `size+mtime`，SQL 以 `(asset_id, library, root, rel_path, size, mtime, updated_at)` 且仍缺尺寸条件写入（不改源时间与身份）；一轮有写入时合并发内部仅派生尺寸信号（不清推荐缓存、不推资产修订号、不重唤回填）。相同 `size/mtime` 外部改写不在检测范围。

### 媒体表示规则

- **类型与抽帧优先级**：`IMAGE` / `ANIMATED_IMAGE(gif)` / `VIDEO`。图片取缩放帧；动图取首帧静帧；视频优先**内嵌封面（`disposition.attached_pic`）** → 无则取 **35% 时长代表帧** → 系统兜底（列表/详情实时渲染用首帧，代表帧专用于预生成缓存）。
- **单遍 FFmpeg 与安全约束**：视频抽帧经 `extractFrameAndLuma` 使用单遍 `-filter_complex split=2` 同步产出 `10×10` 亮度采样与目标缩放 WebP/JPEG，`firstFrameScaled` 与 `extractAttachedPicScaled` 直接输出缩放图（消除临时 PNG 中转）；同视频仅计算一次输入格式参数（`probeVideoWithFormat`/`lumaSamplesAtWithFormat`）；全路径带 `-an -sn -dn` 与 `-max_pixels 100000000`；可选 `thumbnail.hwaccel`（`QIMENG_THUMBNAIL_HWACCEL`：`off`/`vaapi`/`auto`，默认 `off`，硬件不可用自动回落 CPU）。
- **黑白极端帧判定**：采样 `100` 像素，**全部** `<15` 判黑、**全部** `>240` 判白（99/100 黑不判黑，保护台标/淡入）；不合格按扩散序 **`35% → 25% → 45% → 15% → 55% → 5% → 65% → 0ms`** 重试（毫秒精度去重，无时长短路 `0ms`）。抽帧策略变更须使旧缓存失效重建。
- **单档 `v5` 缓存与表示身份（ADR-0040 / D-05）**：
  - 策略段 **`v5`**：全库唯一生成 `1024px`（`SizeDefault`，可由 `thumbnail.long_side` 覆盖）WebP 质量 **`85`**（缺 `libwebp` 降级 mjpeg `jpegQuality=2`）；Phase 2b 已彻底移除 HTTP `size` 查询参数与 `AssetDetail.thumbUrlMd` 过渡别名，列表/详情/排行/去重全站统一下发规范直链 `/media/thumb/{assetId}?exp=...&sig=...&v=...` 并直达唯一 `CanonicalSize()` 单档缓存与单飞组；
  - 表示版本由策略、原件 `size+mtime`（毫秒）、输出格式与配置像素导出；磁盘键 `SHA-256(策略:assetId:尺寸:表示版本)`；旧版本请求返 `410` + `no-store`，缺 `v` 返 `private, no-cache`，强 `ETag` 含实际缩略图字节哈希；`etag_cache.go` 维护 `16,384` 条内存 LRU（按路径记录 `(size, mtimeUnixNano, sha256Hex)`），命中时免读体直接把 `*os.File` 交 `http.ServeContent` 走 OS `sendfile(2)` 零拷贝与 `304`（未命中时在 ≤ `8 MiB` 预算内单次预分配读盘）；预取比较 `thumbnailVersion + revision`；
  - **永不按数量上限驱逐有效缓存**；永久删除/清空/到期/删库及重探测联动清理该资产缓存。
- **全量孤儿缓存对账清理（P2-2）**：限定 `os.OpenRoot(dataDir/thumbs)` 跳符号链接、零触碰原件。三道防误删门禁：① `256/页` 游标全量枚举启用库有效 `v5` 路径（DB 错或取消即中止零删除）；② 实时跳过 `Generator` 在途租约及活跃目录临时件；③ 跳过 `mtime >= snapshotStart - 5m`（`DefaultOrphanMinAge`）的新鲜文件。支持 `EstimateOrphans`（只读）与安全清理，全量回填完成后按 `1h` 冷却周期执行；若周期内无库或缓存变更则跳过空扫以利盘面休眠。
- **异常视频容器头探测（P2-1）**：调用 `ffprobe`/`ffmpeg` 前经 `os.OpenInRoot` 只读前 `4 KiB` 魔数（EBML/ISO BMFF 视频排除 HEIC/AVIF/FLV/AVI/Ogg/ASF/MPEG-TS）；仅容器与扩展名不符（如 `.mkv` 伪装 `.mp4`）时在 `-protocol_whitelist file` 后传编译期白名单 `-f <demuxer>`，并兼容读 Matroska `stream.tags.DURATION`。
- **静图 EXIF 方向**：手写解析 JPEG APP1 Orientation tag（前置 2 字节 JPEG SOI 栈预检、零新依赖，非 JPEG/解析失败按 1），于缩放前加显式 `transpose`/`hflip`/`vflip` 滤镜，且 `scaleStill` 输入恒带 **`-noautorotate`** 防跨版本双重旋转；原图直链由浏览器/客户端按 EXIF 展示，原件永不转码或按需缩放。
- **原件出口边界**：`/media/orig/{assetId}` 始终按原文件逐字节/Range 直出并提供强 `ETag` 支持 `If-Range`/`If-None-Match`；`GetAssetWithLibrary` 走只读 WAL 池；缩略图仅独立预览不替代原件。
