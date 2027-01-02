# deploy - NAS 部署

服务端上 NAS 的标准路径（M5 部署三件套）：**Dockerfile（镜像）+ docker-compose.yml（生产样例）+ 本文档**。
2026-09-22 已在 fnOS 1.2 虚拟机（VirtualBox，amd64）全流程实测通过，实测记录见文末。

## PC 日常更新（云端出包）

当前 PC 的 Windows 服务端与 Web 使用 [build-pc.yml](../.github/workflows/build-pc.yml)，手动触发或推送 `codex/build-pc/**` 专用分支即可出 `pc-windows-amd64` artifact（7 天保留），包含 `qimeng-server.exe`、`web-dist/` 和 `release-manifest.json`，不包含用户数据、配置、FFmpeg 或桌面连接壳。此通道只出包，完整 CI/安全/文档门禁仍须按同一来源提交核对。

AI 下载后核对 GitHub artifact 摘要、清单逐文件哈希和服务端 `-version` 的版本/提交/非 dirty 身份，按 [升级清单](../docs/RESTORE.md#ai-升级与回退执行清单)判断兼容性与副本需求。正常停服后保留旧程序和 Web，整体替换到 `server/qimeng-server.exe` 与 `web/dist`，保持原配置、DataDir 和媒体根，再以原日常环境启动并核对监听进程、健康/就绪、Web 实际资源。根目录三份启动 bat 只运行已安装程序，不再触发本地编译；这些操作由 AI 完成，下载成功不等于已经部署。 当前 PC 与手机安装包的来源、实际安装字节和现场健康验证统一见 [HANDOVER](../docs/HANDOVER.md#2-当前源码运行包与验证边界)，后补文档提交不重标产物来源。

用户明确要求只安装、稍后自行启动时，保持安装后的服务关闭，不额外启动前台或改动其设置；已执行的短暂后台校验与最终停止状态分别记录于HANDOVER。

无头快捷方式连接的是这套共享启动脚本，不保留独立旧程序；它保留普通黑色后端控制台和任务栏入口，不打开浏览器或桌面端，也不另建图形状态窗。已有健康后端时只读显示状态，不再启动重复实例；控制台生命周期与输出约定见 [服务端入口](../server/README.md#构建身份)。

Windows 启动脚本会在拉起新服务前检查 8420 是否被 `winnat` 保留段占用（需要 PowerShell 7.1+，命令 `pwsh`）；故障现象、退出码、`netsh` 排查与 `QIMENG_LISTEN` 备选见 [Windows 启动端口预检](../server/README.md#windows-启动端口预检)。

清理策略：安装核验完成后，按用户明确授权清除旧下载包、重复解压目录与过期构建产物；当前保留最近实际安装来源的PC与Release APK各一份云端artifact及精简本地清单/核验记录。artifact仍受工作流保留期限约束，不是长期备份；不删除正在运行的程序、配置、密钥、真实数据或媒体，也不把Actions历史日志当安装包重复保留。已删除旧包的事实同步HANDOVER，不继续宣称它可用。

## Android 候选包与发布资格

[build-apk](../.github/workflows/build-apk.yml) 生成纯客户端轻量 Release APK（`app-release-apk`，不再内嵌 Go 服务端或 FFmpeg），随后执行 Debug 单测、`core:model` 测试和 Release Lint；任一失败直接阻断安装包 artifact 上传，保留原有签名与覆盖安装约束。

artifact 仅为候选包。AI 部署前必须核对产物来源 SHA 对应的 ci/security/docs 全部必需检查，并按当前用户授权处理审查边界，再核对签名与摘要；缺少必需 CI 检查、失败或过期结果均不取得发布资格。工作流绿色或 artifact 存在不能单独放行，不自动部署。项目审查重点见 [AGENTS Review guidelines](../AGENTS.md#review-guidelines)；后续发布逐次核验，不把旧装机记录当新版本资格。

## NAS 云端候选包（build-nas.yml）

手动按需触发 [build-nas.yml](../.github/workflows/build-nas.yml)（仅 `workflow_dispatch`，不增加日常 PR CI 耗时；`arch` 可选 `all` / `amd64` / `arm64`，默认 `all`），在 `ubuntu-latest` 生成 Go/Web 接口层并构建 `web/dist` 后静态交叉编译（`CGO_ENABLED=0 GOOS=linux GOARCH=<arch> -ldflags="-s -w"`），打包 `qimeng-server`、`web-dist/`、`deploy/{Dockerfile,config-docker.yaml,docker-compose.yml,docker-compose.hardened.yml}` 与 `release-manifest.json`（`arm64` 经 `qemu-user-static` 仿真运行 `-version` 核验身份），上传 `nas-linux-amd64` / `nas-linux-arm64`（7 天保留）。另提供可选 `publish_ghcr`（默认 `false`）：开启后由独立 `publish-ghcr` 任务（仅此任务授 `packages: write`）复用既有 artifact 以 `APT_MIRROR=deb.debian.org` 推送多架构摘要并通过 `docker buildx imagetools create` 合并至 `ghcr.io/<repo-lower>:v<version>` 与 `:sha-<short12>`（支持单架构触发）。

> **候选产物边界**：artifact / 镜像 **仅为候选产物**（不含用户数据或私有配置）；正式部署前必须核对同一 commit SHA 的完整 `ci.yml`/`security.yml`/`docs.yml` 门禁与清单逐文件哈希，解压后目录即可直接作为 `docker build -f Dockerfile -t qimeng-media:1.0 .` 构建上下文，并在目标 NAS 硬件完成实机验收。

## NAS 文件清单

| 文件 | 用途 |
|---|---|
| `Dockerfile` | 服务端镜像构建（`debian:bookworm-slim` + `ffmpeg` + 静态二进制 + SPA 产物；`STOPSIGNAL SIGTERM`，可选 `ARG APT_MIRROR=mirrors.ustc.edu.cn`，已移除 `curl` 改用内置 `qimeng-server -healthcheck`） |
| `config-docker.yaml` | 打进镜像的兜底配置（生产安全基线，部署差异走环境变量） |
| `docker-compose.yml` | 生产样例：端口/NVMe 与 HDD 分卷挂载/`TZ: Asia/Shanghai`/`stop_grace_period: 30s`/内置 `-healthcheck`（`60s` 间隔、`start_period: 10s`）/自动重启与 NAS 可选调优注释 |
| `docker-compose.hardened.yml` | 可选非 root / `cap_drop: [ALL]` / `no-new-privileges` 安全叠加配置 |

## 第一步 · 开发机构建产物

```bash
make web-build             # -> web/dist（SPA 静态产物）
make server-linux-amd64    # -> build/linux/amd64/qimeng-server（CGO_ENABLED=0 纯 Go 静态，-ldflags="-s -w"）
```

（亦可在仓库根直接执行 `make docker-build`，自动组装 `build/docker-ctx` 并构建镜像。）

## 第二步 · 组装构建上下文并构建镜像

构建上下文目录需要三个条目（名字固定）：`qimeng-server`、`web-dist/`、`config-docker.yaml`。

```bash
mkdir -p ctx/web-dist
cp build/linux/amd64/qimeng-server ctx/qimeng-server
cp -r web/dist/* ctx/web-dist/
cp deploy/config-docker.yaml ctx/config-docker.yaml
docker build -f deploy/Dockerfile -t qimeng-media:1.0 ctx
```

**网络备注**（国内环境实测）：Docker Hub 直连常超时。可先从镜像源拉基础镜像，按同一 digest 从受信镜像源拉取；替换
Dockerfile 的 `FROM` 时保留 digest，不能回退为裸 tag（虚拟机实测用的是 `docker.m.daocloud.io`；fnOS 自带
`docker.fnnas.com` 加速源）：

```bash
docker pull docker.m.daocloud.io/library/debian:bookworm-slim
```

海外或 CI 构建可传 `--build-arg APT_MIRROR=deb.debian.org`（或留空使用官方源）。

## 第三步 · NAS 上部署

1. 把镜像导入 NAS（`docker save qimeng-media:1.0 | ssh ... docker load`，或 NAS 能联网时直接构建）；
2. 把 `deploy/docker-compose.yml` 放到 NAS（如 `/vol1/1000/qimeng/`），改两处卷路径：
   - 媒体库根（推荐大容量 SATA HDD 阵列，挂到容器 `/media`，读写——上传/回收站要写权限）；
   - 服务端数据目录（推荐 NVMe SSD，挂到容器 `/data`，**绝不能指向媒体库目录内**）；
3. `docker compose up -d`，浏览器访问 `http://<NAS IP>:8420` 即可注册媒体库（填 `/media` 下子目录）。

## 配置调整

扫描调度支持 `QIMENG_SCANNER_POLL_INTERVAL`（默认 `5m`；本地存储启用 `fsnotify` 时可设 `off` 或 `0` 关闭周期全盘轮询以利机械盘休眠，监听异常自动回落 `5m`；负值回默认）与 `QIMENG_SCANNER_WATCH_ENABLED`（默认 `true`），启动生效。SMB/NFS 网络挂载可能静默漏通知，仍须保持 `5m` 或更长轮询周期。配置格式、事件处理与成本边界统一见 [服务端扫描说明](../server/README.md#媒体库后台扫描)。本次不代表未来 NAS 硬件已验收。

镜像内 yaml 只是兜底基线；所有部署差异用 `QIMENG_*` 环境变量覆盖（compose `environment:`），
可覆盖项清单见 `server/internal/config/config.go` 的 `applyEnv`。常用：

| 变量 | 说明 |
|---|---|
| `TZ` / `QIMENG_TIMEZONE` | 时区设置（compose 默认 `TZ: Asia/Shanghai`；服务端已内嵌 Go `time/tzdata`，精简容器无需安装 `tzdata` 包） |
| `QIMENG_AUTH_DEV_MODE` | 免密直进开关。**仅限内网测试，生产必须保持关闭（默认）** |
| `QIMENG_UPLOAD_MAX_BYTES` | **已退役（仅格式校验兼容）**：单文件业务大小上限已取消，环境变量仍校验正整数格式但不拦截单文件大小；空间与分片总预算走 `QIMENG_UPLOAD_MAX_TEMP_BYTES` / `MIN_FREE_BYTES` |
| `QIMENG_THUMBNAIL_WARMUP_CONCURRENCY` | 缩略图后台预热并发（默认 `2`，机械盘友好，范围 `1–16`；`QIMENG_THUMBNAIL_WORKERS` 仅兼容旧配） |
| `QIMENG_THUMBNAIL_HWACCEL` | 视频抽帧硬件加速：`off`（默认）/ `vaapi` / `auto`（失败自动回落 CPU；Intel UHD 等 NAS 开启时需同步透传 `/dev/dri:/dev/dri` 与 `group_add: [render]`） |
| `QIMENG_ALLOWED_LIBRARY_ROOTS` | 库注册白名单（镜像基线为 `/media`） |
| `QIMENG_INGEST_LOCAL_ROOTS` | 本机直接入库（`ingest-local`）允许作为源的绝对目录列表（逗号/分号分隔；默认空=拒绝；原 `QIMENG_LOCAL_SYNC_*` 已于 Phase 1 退役） |
| `QIMENG_TRASH_DIR` | 独立回收站目录（默认空=`/data/trash`）；NVMe 放 `/data`、SATA HDD 放 `/media` 时设为 `/media/.qimeng-trash` 可同卷 `<1ms` 原子 `rename`（避免跨盘整文件拷贝与 SSD 写放大） |
| `QIMENG_TRASH_RETENTION_DAYS` | 回收站保留天数（默认 30；到期自动物理清除） |
| `QIMENG_TRASH_SWEEP_INTERVAL` | 回收站到期巡检间隔（默认 1h） |
| `QIMENG_TRUSTED_HOSTS` | 允许的 Host 域名白名单（默认只放行 IP 直连与 localhost；用域名/魔法 DNS 访问时配置） |
| `QIMENG_BACKUP_ENABLED` / `QIMENG_BACKUP_INTERVAL` / `QIMENG_BACKUP_RETENTION` | 备份调度（compose 注释亦引用此族）：库文件热备快照 开关（默认 true）/ 间隔（默认 24h）/ 轮转保留份数（默认 7 份）。通过 `PUT /api/v1/backups/schedule` 保存过调度参数后（kv 覆盖），这三键即不再生效（优先级 kv>env>yaml>默认，热生效免重启；Web 调度卡已撤下，详见 [备份专题](../docs/api/backup.md)） |
| `GOMEMLIMIT` | Go 运行时内存软上限（可选，不在程序内硬编码）：建议设为容器可用内存的 ~70%（如 1 GiB 设 `256MiB`、4 GiB N100 设 `512MiB`、2 GiB 容器上限可设 `1536MiB`）；服务端默认 SQLite 32 MiB 页缓存 + 10m 空闲连接回收（写池/只读池各 `8 open / 4 idle`） |

### Linux / NAS 内核网络与监听调优（推荐）

内网浏览原图/视频通常存在数秒思考或切换空窗；Linux 内核默认启用 `tcp_slow_start_after_idle = 1`，连接空闲超过 1 个 RTO 后会将拥塞窗口重置回初始慢启动，导致大原图首屏与连续翻图重启慢。大目录库同时建议调高 `fs.inotify.max_user_watches` 以防 `fsnotify` 触发 `ENOSPC`（触发时服务端会记告警并退避 `30m`）。在宿主机（Linux / NAS）执行并持久化以下参数（需宿主机权限，容器内默认只读不代改，未来 NAS 硬件仍须现场实测）：

```bash
sudo sysctl -w net.ipv4.tcp_slow_start_after_idle=0 fs.inotify.max_user_watches=524288
# 持久化写入 /etc/sysctl.d/99-qimeng-network.conf
printf 'net.ipv4.tcp_slow_start_after_idle = 0\nfs.inotify.max_user_watches = 524288\n' | sudo tee /etc/sysctl.d/99-qimeng-network.conf
```

## 安全红线（部署时逐条自查）

- 不在公网暴露端口：8420 只在内网/隧道（Tailscale）可达；
- `auth_dev_mode` 生产必须关闭；
- 媒体库与数据目录分离，数据目录有自动备份（默认 24h 快照 × 7 份，可通过 `/api/v1/backups` 查询）；
- 删除语义 = 回收站；物理删除是维护页里的独立显式操作。

## 可选权限加固

设置部署环境的 `QIMENG_CONTAINER_UID`、`QIMENG_CONTAINER_GID`（不可为 0），核对 /data 与媒体/回收站卷对其可读写，再叠加：

```bash
docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.hardened.yml config
docker compose -f deploy/docker-compose.yml -f deploy/docker-compose.hardened.yml up -d
```

配置要求显式 UID/GID，丢弃全部 capability 并设置 no-new-privileges；不自动 chown 真实媒体。先在合成库验证健康、上传、回收站/恢复、快照及 ffmpeg，再在目标设备验收。当前环境无 Docker/NAS，未运行此部署。备份类型、独立原件副本和恢复清单见 [恢复指南](../docs/RESTORE.md)。

## 遗留项

- **buildx 双架构（arm64）**：2026-09-22 记录为 fnOS 虚拟机 amd64 彩排；当前无 NAS 硬件。[build-nas.yml](../.github/workflows/build-nas.yml) 已提供 `linux/amd64` 与 `linux/arm64` 静态二进制及部署件候选包导出，但最终 Docker 镜像构建与目标 NAS 硬件（含 arm64）仍须按未来设备实机验收，不能把旧彩排或候选包当目标硬件证明。
- 非 root/降权配置已提供，目标卷权限未验收，按下节显式选择并验证；基础镜像 digest 已固定并核对官方清单，实际镜像构建与目标设备运行验收仍待落实。
- 端口改动属协议改动：`api/openapi.yaml`、`config-docker.yaml`、compose 三处同步。

## 实测记录（2026-09-22，fnOS 虚拟机彩排）

- 环境：VirtualBox 7.2.16 + fnOS 1.2.0401（在线升级至 1.2.0604），amd64，桥接网络；
- 镜像 `qimeng-media:1.0`（590MB，含 ffmpeg）构建成功，容器内 ffmpeg/ffprobe 自检通过；
- compose 部署后：`GET /api/v1/healthz` 200（局域网 2ms）、Web UI 托管正常、
  容器状态 `healthy`；`restart=unless-stopped` 经服务重启验证自动拉起；
- 全链路：注册库（白名单内）→ 扫描 8 个合成测试文件 → 缩略图/时长 → 局域网播放 → 上传 201 入库。

## 局域网自动发现

原生Windows/Linux服务默认通配监听时使用UDP18421回答App，HTTP仍用原端口。宿主机防火墙需允许受信局域网的UDP18421入站及HTTP端口；程序更新可能使防火墙规则失配。手机与主机必须可互通，访客Wi-Fi/AP隔离、VPN路由和VLAN可能阻断广播或后续HTTP。换网后重新寻找，无需固定IP；这不提高链路速度，也不跨互联网自动连接。

NAS Docker的默认bridge样例继续支持手填HTTP地址，不能接收物理网卡广播；仅增加UDP端口映射不能保证广播被转发。若需要自动发现，在支持的Linux NAS上使用host网络（`network_mode: host`，移除`ports`映射，HTTP实际端口须与访问端口一致），并按NAS防火墙放行。host会扩大容器网络可见面，部署时须核对端口冲突与原鉴权配置；本轮没有目标NAS设备验收，不修改现有生产compose的网络策略。IPv6-only、绑定指定IP和HTTPS反代继续使用手填地址。

## Windows 永久保留 8420 端口与备选端口池（T-08）

为避免 Windows 更新或启用 Hyper-V/WSL2/Docker 后 `winnat` 动态抢占 `8420`，可在管理员 PowerShell 中一次性执行以下**可选**命令将 `8420` 从动态排除池中永久保留给本机（须先临时停 `winnat`，执行完立即恢复）：

```powershell
# 管理员 PowerShell 执行（可选；先确认当前无关键 WSL/Docker 会话受影响）
net stop winnat
netsh int ipv4 add excludedportrange protocol=tcp startport=8420 numberofports=1 store=persistent
net start winnat
netsh interface ipv4 show excludedportrange protocol=tcp
```

即使未执行上述保留，PC 启动器与服务端已内置**确定性短备选端口池**：首选 `8420` 不可用时按序尝试 **`18420, 28420, 38420`**（跨度 10,000 避开连续 100 端口 `winnat` 块且避开 `18421` 局域网发现端口；可用 `QIMENG_FALLBACK_PORTS` 逗号分隔覆写），全部被占才兜底随机 `:0`，并写入含 `instanceId` 的 `<DataDir>/runtime-endpoint.json`（`0600`）。

## 反向代理与 HTTPS 穿透对接（FRP / Tailscale Serve / Cloudflare Tunnel）

服务端全部媒体/字幕直链均为站内相对路径、鉴权走 `Bearer` 头（无 Cookie）且 SSE 已固定 `X-Accel-Buffering: no`，可直接挂接以下三种 HTTPS 穿透方式（**严禁裸露公网 HTTP 或开启 `QIMENG_AUTH_DEV_MODE`**）：

1. **前置配置**：关闭 `QIMENG_AUTH_DEV_MODE`，并将你的公网/隧道域名（仅填主机名，不含协议与端口）加入环境变量 `QIMENG_TRUSTED_HOSTS`（逗号分隔，否则 `hostCheck` 会返回 `403 INVALID_PARAM`）。
2. **Tailscale Serve（最省心，免自管证书）**：在本机/NAS 启用后将 HTTPS 反向代理到 `http://127.0.0.1:8420`（若走备选端口请填实际监听端口），例如 `tailscale serve --bg http://127.0.0.1:8420`；同时把 Tailscale MagicDNS 主机名加入 `QIMENG_TRUSTED_HOSTS`。
3. **FRP（Nginx/Caddy TLS 终止）**：`frpc` 仅转发内网 `127.0.0.1:8420` 至公网反代，反代层必须强制 HTTPS、透传 `Host` 与 `X-Forwarded-Proto: https`、关闭代理缓冲（`proxy_buffering off;` 配合服务端 `X-Accel-Buffering: no` 保证 SSE 实时推送）且不要限制大文件上传体（兼容断点分片）。
4. **Cloudflare Tunnel**：`cloudflared` ingress 指向 `http://127.0.0.1:8420`，将对应域名写入 `QIMENG_TRUSTED_HOSTS`（无需在路由器开放任何入站端口）。
5. **客户端接入**：将 HTTPS 穿透域名作为「远程/穿透」端点添加至 Android 或桌面壳的多端点列表；所有地址与令牌仅在设备本地保存，**切勿提交真实域名、内网 IP 或令牌入库**。
