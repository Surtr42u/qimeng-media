# 绮梦影库（qimeng-media）

**面向 NAS 的自托管多端媒体库（单中心 Go 服务端 + 纯客户端）**

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE) [![Go](https://img.shields.io/badge/Go-1.27-00ADD8.svg)](https://go.dev) [![Node](https://img.shields.io/badge/Node-24%20LTS-339933.svg)](https://nodejs.org)

> 本项目由 AI 实施维护，以协议先行（`api/openapi.yaml`）和文档驱动组织开发；重大技术决策见 `docs/adr/`。
> 旧 Android 单机项目与本仓早期 Android 内嵌单机模式均已停用/退役（Phase 1 起 Android 收口为纯客户端），仅提供历史交互/领域依据。
> 当前以 PC 原生服务端过渡部署，未来 NAS 硬件须重新部署验收。AI 工作先读 [AGENTS.md](AGENTS.md)，再按任务补读，不默认通读文档。

## 这是什么

一个自托管的家庭媒体库系统：

- **服务端**（Go 模块化单体，部署于常开 PC 或未来 NAS）：扫描媒体目录、生成 `1024px` 单档缩略图、存储索引与行为数据、计算推荐、提供 API 与媒体直链
- **Web 端**（React PWA）：电脑浏览器打开即用，手机可"安装"到桌面
- **Android 端**（Kotlin + Compose 纯客户端）：连接 PC/NAS 服务端，支持 LAN ↔ Tailscale 主备自动切换、直链播放、外挂字幕、上传采集与离线浏览事件补传
- **桌面壳**（Tauri 2）：复用同一套 Web UI 的原生桌面应用
- **使用场景**：单中心集中存储与 PC 过渡部署形态。上传后需按独立副本与恢复核对要求再释放原机文件，不能把上传成功当作灾备已具备

## 核心特性

- 动态自适应推荐算法 v2（智能推荐 / 精准对味 / 探索发现三模式，常规与 COS 物理隔离）
- 排行榜（日/周/月/季/年/总）与紧凑多维筛选（Web 两行轻玻璃筛选栏 / Android 一屏化筛选弹层）
- 出处/角色自动匹配引擎（规范名+变体+角色检索表）
- 作者管理（TXT 导入 + COS 目录扫描双体系）
- 双域内置层级标签（视频/图集独立 3 级树与隐标签）、收藏、点赞、视频时间轴标记
- 全维度浏览统计（趋势、库健康与整理覆盖、互动与入库增长、常看排行）与独立[浏览回顾](docs/GUIDE_UI.md#浏览回顾与相关交互)
- 文件上传与整理（移动/重命名/回收站防误删）；手机首次上传采用本次时间，归档后再传PC/NAS保留
- 全场景多端点网络自愈（Go 确定性备选端口池、Android 同 `instanceId` 多端点池与 Wi-Fi UDP 自愈、Tauri 启动追端口）

## 技术架构（一图流）

```
手机 App (Compose) ─┐                      ┌─ 扫描器 (fsnotify + 轮询)
浏览器/PWA (React) ─┼──► Go 服务端          ┼─ 缩略图管线 (ffmpeg)
桌面壳 (Tauri)     ─┤    SQLite + REST/SSE  ├─ 推荐与统计 (纯函数)
未来: TV           ─┘                       └─ 媒体直链 (HTTP Range)
                          ▲
                          │
                    openapi.yaml ← 协议宪法，三端 SDK 自动生成
```

服务端在常开 PC 原生运行或通过 Docker 部署于 NAS；Android、Web 与 Tauri 桌面壳均为连接该服务端的纯客户端。原件释放条件见[恢复与备份](docs/RESTORE.md)，上传成功不代表已具备独立备份。

## 快速开始（Docker）

以下是集中部署示例，不代表当前已在 NAS 硬件验收。现用 PC/Android 的入口、安装来源与限制见 [HANDOVER](docs/HANDOVER.md)，完整部署前提见 [deploy/README](deploy/README.md)。

```bash
git clone https://github.com/Surtr42u/qimeng-media.git
cd qimeng-media
make docker-build                     # 构建 amd64 镜像（完整流程见 deploy/README.md）
cd deploy && docker compose up -d     # 按注释修改媒体目录挂载
```

浏览器打开 `http://NAS_IP:8420` 注册管理员账号即可使用。默认部署关闭免密开发模式（dev-login）；当前 PC 启动脚本的受信家庭内网例外见 [SECURITY](docs/SECURITY.md#开发模式红线-5-的受限例外)，生产或远程访问须关闭。

## 仓库结构

```
qimeng-media/
├── api/openapi.yaml     协议宪法（先改协议，再生成代码）
├── server/              Go 服务端（模块化单体）
├── web/                 React + Vite + shadcn/ui (PWA)
├── android/             Kotlin + Compose（纯客户端）
├── desktop/             Tauri 2 桌面壳（连接模式：加载服务端 Web UI，ADR-0020）
└── docs/                架构、领域规则、安全、监控、计划、ADR
```

## 开发

以下列出命令用途。AI 默认将构建、自动单测和基准放到云端；本地检查边界见 [协作规范](AI_README_FIRST.md#验证与交付)，代码审查见 [Review guidelines](AGENTS.md#review-guidelines)。`make server-run` 的默认 8420 是日常真库端口，不能用于测试；隔离验证必须另选端口与临时 DataDir。

```bash
make help          # 查看全部命令
make sdk           # 从 openapi.yaml 重新生成三端 SDK（生成物不入库，改协议后须同步 api/sdk.lock；亦可触发云端 codegen.yml 生成回收）
make server-run    # 本地跑服务端（:8420）
make server-test   # 服务端全部测试（go test ./...）
make web-dev       # 本地跑 Web 开发服务器
make web-test      # Web 构建/类型检查 + oxlint（不含 Vitest/Playwright）
make lint          # 全部静态检查（redocly + golangci-lint + TS）
make docker-build  # amd64 Docker 镜像（deploy/Dockerfile；手动 build-nas.yml 另产出 linux/amd64、arm64 候选静态包，与镜像构建区分，详见 deploy/README.md）
```

CI 覆盖协议、多平台服务端、Web、SDK 生成链、Android 与桌面壳；实际作业与门禁只维护在 [架构 §10](docs/ARCHITECTURE.md#10-工程基础设施)。`make lint` 是本地静态检查入口，不能替代完整 CI。

## 文档导航

| 文档 | 内容 |
|---|---|
| [AGENTS.md](AGENTS.md) | 唯一强制入口：任务路由、短红线与代码审查指南 |
| [AI_README_FIRST.md](AI_README_FIRST.md) | 按需协作细则、验证与文档维护 |
| `llms.txt` | 文档导航总索引（只导航，不增加必读项） |
| `docs/ARCHITECTURE.md` | 架构总纲与技术选型 |
| `docs/DOMAIN_RULES.md` | 领域专题目录（保留旧 §编号，按任务读取） |
| `docs/CAPABILITY_MAP.md` | 能力地图（对标 Jellyfin/Immich/Plex 的现状与缺口） |
| `docs/SECURITY.md` | 安全设计（鉴权/路径穿越/上传防护/回收站/远程访问） |
| `docs/OBSERVABILITY.md` | 监控与仪表盘 |
| `docs/PROJECT_PLAN.md` | 已收官里程碑与未来储备，按需追溯 |
| [GUIDE_UI](docs/GUIDE_UI.md) | 本仓现行交互约束与各端入口 |
| [HANDOVER](docs/HANDOVER.md) | 当前源码、运行包与验证边界 |
| [NEXT_PHASE_TASKBOOK](docs/NEXT_PHASE_TASKBOOK.md) | 现行下一阶段总控任务书（双域内置层级标签、搜索与动态推荐 v2、返回与全场景网络） |
| [AI_PLATFORM_TASKBOOK](docs/AI_PLATFORM_TASKBOOK.md) | 外部 AI 接入平台现行 19 工具契约与运维边界 |
| [RESTORE](docs/RESTORE.md) | 备份类型、停服恢复与隔离演练 |
| [历史索引](docs/history/INDEX.md) | 分期 CHANGELOG、已结项重构归档与任务书，按编号关键词查 |
| `docs/adr/` | 架构决策记录（每个重大决策的"为什么"，索引见 `docs/adr/INDEX.md`） |

## License

MIT
