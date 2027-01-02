# 绮梦影库 · 桌面壳（Tauri 2 连接模式）

> 本端入口；全局规则按 [AGENTS](../AGENTS.md) 读取。只改共享 Web UI 时先读 web/README；触及标题栏、设置、托盘、导航/播放才补读本文对应节。

B 站桌面客户端同款形态的薄壳：本体 UI 由 Go 服务端（默认 `:8420`）托管的完整 Web UI 提供，
桌面壳只负责「记住服务器地址 → 开窗加载 → 托盘 → 导航守卫」。

- 品牌名 `绮梦影库` 复用 `android/app/src/main/res/values/strings.xml` 的 `app_name`（单一来源）
- 应用标识 `media.qimeng.desktop`
- 图标 `app-icon.png` 由 Android 启动图标前景 + 品牌底色 `#DDBC98`（`values/colors.xml` 冻结资产）合成

## 首次使用

1. 启动应用。没有配置时自动弹出「连接服务器」设置窗。
2. 填服务器地址（与手机 App 登录页填同一个地址，如 `http://192.0.2.8:8420`）。
   可以省略 `http://`、省略结尾 `/`，会自动补全规范化。
3. 点「保存并连接」→ 配置写入系统标准配置目录 → 主窗口打开并加载该地址。

配置文件位置（Tauri 标准 app_config_dir，即 `config_dir/media.qimeng.desktop/server.json`）：

- Windows：`%APPDATA%\media.qimeng.desktop\server.json`
- macOS：`~/Library/Application Support/media.qimeng.desktop/server.json`
- Linux：`~/.config/media.qimeng.desktop/server.json`

## 改服务器地址

三种入口（任选）：

- 托盘右键 → 「切换服务器地址」
- 带参数启动：`绮梦影库 --setup`（兜底入口，直接进设置窗）
- 带临时地址启动：`绮梦影库 --server-url http://127.0.0.1:<port>`（亦兼容 `--server-url=<url>`；由 `_server-common.cmd desktop` 自动切端口时传入，经 `normalize_server_url` 校验后仅作用于本次运行与 `ServerState`，**不覆写**已保存 `server.json`，非法值忽略并回退既有配置/设置窗）
- 手工改上面那个 `server.json`（删掉它 = 回到首次启动流程）

## 开发

桌面壳 `tauri 2.13.0` 已原生采用上游安全版本 `glib 0.22.11`（原 `ADR-0047` `desktop/vendor/glib` 临时补丁与 `glib-regression` 专属门禁已整件退役，由 `cargo-audit` 常规守护）。

前置：Rust（含 Windows 的 MSVC 工具链 + WebView2）、Node.js。

```bash
cd desktop
npm install       # 装 @tauri-apps/cli
npm run icon      # 首次构建前必须跑一次：从 app-icon.png 生成 src-tauri/icons/ 全套
                  #（不跑的话 tauri::generate_context! 因缺图标编译失败）
npm run dev       # 开发调试
npm run build     # 出包（产物在 src-tauri/target/release/bundle/）
```

### 云端候选出包（build-desktop.yml）

手动按需触发 [build-desktop.yml](../.github/workflows/build-desktop.yml)（仅 `workflow_dispatch`，不影响日常 PR CI 耗时），在 `windows-latest` 先于 `desktop/src-tauri` 运行 `cargo test --locked` 作为**阻断门禁**，通过后于 `desktop/` 执行 `npm ci` + `npx tauri build --bundles nsis`（显式仅构建 Unicode 友好的 NSIS 安装包，规避中文 `productName` 在默认 `en-US` WiX MSI 下的 `LGHT0311` 代码页报错），上传 `desktop/src-tauri/target/release/bundle/nsis/` 为 `desktop-windows-x64`（7 天保留）。

> **候选产物边界**：artifact **仅为候选产物**，**不包含自动更新器**；正式使用前必须核对同一 commit SHA 的完整 `ci.yml`/`security.yml`/`docs.yml` 门禁，并在 Windows 实机完成安装、探活与主/子窗实跑验收。

## 行为说明

- **保存前实例探活、一键局域网发现与启动自动追端口（`T-08`）**：设置窗（`ui/setup.html`，对齐三端 `Obsidian Clean` 暗/浅玻璃风格）提供 `discover_lan_servers` 一键局域网扫描（复用本机 `runtime-endpoint.json` 与 UDP `18421` 发现并逐个匿名探活 `/api/v1/instance`，首次无配置自动静默扫、点击候选胶囊回填主地址）；提交地址（含可选备用地址 `fallback_urls`）后在 Rust 侧复用共享 `OnceLock<reqwest::Client>` 发起匿名 `GET /api/v1/instance`（5 秒超时、禁用重定向、64 KiB 上限，校验 HTTP 200 与非空 `instanceId` 并落盘 `server.json` 的 `instance_id`），失败不覆盖既有配置；无 `--server-url` 直接启动且主地址不可达时经 `std::future::poll_fn` 并发追探回环 `runtime-endpoint.json` / 短备选端口（`8420/18420/28420/38420`）/ UDP `18421`（首条合法回包后 `150ms` 早退）/ `fallback_urls`，总预算 `STARTUP_RESOLVE_TOTAL_BUDGET_MS = 3200ms`（LAN 阶段上限 `2200ms`、备用端专用 `STARTUP_FALLBACK_BUDGET_MS = 1000ms`），所有候选均须先匿名校验 `instanceId == cfg.instance_id` 后方更新 `ServerState`。无边框主窗预置 `#111216` 底色防首帧白闪，`Cargo.toml` 启用 `[profile.release]` 体积裁剪。
- **完整 origin 导航与子窗守卫**：主窗与受管子窗的 `on_navigation` 与 `on_new_window` 均按完整 origin `(scheme, host, port_or_known_default)` 校验（处理 `http:80` / `https:443` 等价，保留 `about:blank` 兜底，拒绝跨 scheme、不同端口、不同主机与非法 scheme）。
- **切换服务器自动关闭旧子窗**：探活成功并更新 `ServerState` 后、跳转主窗前，遍历关闭全部非 `main`、非 `setup` 子窗口，避免切服残留旧服原件子窗（`WindowEvent::Destroyed` 仅在主窗与设置窗均不存在时退出）。
- **CSP（2026-09-20 审计 R14）**：`tauri.conf.json` 的 CSP 只注入本地页
  （`ui/setup.html` 设置窗）：脚本/样式放行内联（该页为静态内置表单）、
  IPC 走 Tauri 2 官方基线 `ipc: http://ipc.localhost`。主窗口加载的是
  服务端远端 URL，远端页响应头由服务端自主决定，本 CSP 不覆盖。
- **关主窗口 = 退出应用**（不做托盘常驻，批次 1 从简）。
- **托盘**：左键单击 = 打开/聚焦主窗口；右键菜单 = 打开主窗口 / 切换服务器地址 / 退出。

## 目录结构

```
desktop/
├── app-icon.png            # 1024×1024 图标源（`npm run icon` 的输入）
├── ui/
│   ├── setup.html          # 设置窗静态页（frontendDist，无前端构建步骤）
│   └── app-icon.png        # 设置窗引用的应用图标
└── src-tauri/
    ├── tauri.conf.json     # Tauri 2 配置（窗口在 Rust 侧按配置有无动态创建）
    ├── capabilities/       # ACL：core:default 最小权限
    ├── icons/              # `npm run icon` 生成，勿手工编辑
    └── src/
        ├── main.rs             # 窗口/托盘/命令编排 + #111216 底色 + 启动追端口 + 主/子窗守卫 + 切服关子窗
        ├── diag.rs             # 壳侧生命周期诊断落盘（2 MiB 轮转，exe 旁 qimeng-shell.log 失败回退 app_log_dir，不入库）
        ├── endpoint_resolve.rs # 回环 runtime-endpoint.json / 短备选端口 / UDP 18421（150ms 早退）/ fallback_urls 并发追端口（带单测）
        ├── probe.rs            # 共享 OnceLock<reqwest::Client> 匿名 /api/v1/instance 探活与响应校验（带单测）
        ├── server_config.rs    # 地址规范化 + 完整 origin 导航守卫纯函数 + server.json（兼容旧单字段与 instance_id/fallback_urls）
        └── titlebar.js         # 无边框窗口的顶栏注入脚本（见下方跨仓契约）
```

## 跨仓契约：Web TopBar ↔ titlebar.js

主窗口无边框（decorations=false），窗口按钮由 `web/src/components/shell/TopBar.tsx` 渲染，`titlebar.js` 以 `data-qimeng-window-action` 的 minimize/maximize/close 值分派动作，拖动区标记 `data-qimeng-titlebar`。未知新动作不回退文案，避免误触发。样式类和中文 title 不再是新壳的主分派协议。

导航侧键与快捷键（`BL-NAV-1`）：`titlebar.js` 捕获监听鼠标侧键返回（`button === 3`）/前进（`button === 4`，`mouseup` 阻断默认防 WebView2 双退）及 `Alt+ArrowLeft` / `Alt+ArrowRight`（输入框/`textarea`/`select`/`[contenteditable]` 内不抢快捷键），优先调用 `window.__QIMENG_NAV_BACK__()` / `window.__QIMENG_NAV_FORWARD__()`（老服务端无挂载时回退 `window.history.back()/forward()`）。

兼容期：新壳继续识别旧 Web 的 `button.win-btn` + 中文 title + header；新 Web 保留这些旧属性，兼容未更新的旧壳。两端尚未全部部署前仍不得修改旧 title/header。双向注释互指；`web/tests/desktop-titlebar.test.ts` 执行实际注入脚本，验证文案独立、新壳读旧 Web、未知动作拒绝和旧壳所需属性保留。自动化不替代原生窗口验收。

## 媒体播放

桌面壳（Tauri 2 连接模式）通过 WebView2 呈现服务端 Web UI，媒体播放全端统一使用标准 **ArtPlayer（HTML5 `<video>`）**：
- 与浏览器模式/PWA 端共享完全一致的播控逻辑、交互体验与设计语言；
- 进度、断点续播、倍速、时间轴打点、全屏展示均由 Web 前端同一套组件驱动，无额外的原生内核桥接与多头维护负担。

当前未接入视频超分、HDR 增强或插帧 SDK；WebView2 的实际增强支持须单独验证，不能以 Edge 浏览器支持推定本壳支持。视频增强属于解码/帧/GPU 管线适配；Go 可调度外部处理，不提供直接加载 GPU 增强算法的通用能力。用户已决定暂缓，当前不安排实现；状态与触发条件见 [能力地图](../docs/CAPABILITY_MAP.md)，未更换播放内核。

## 已知限制（记档，暂不处理）

- 标题栏双击最大化机制（2026-10-06 修复）：废除脆弱的浏览器全局 `e.detail === 2`，
  改为严格记录合法 header 空白拖拽区的 mousedown 时间戳与坐标（350ms 内且位移 ≤ 5px 判定为双击），
  并对三枚窗口控件以及全屏浮层（如图片查看器关闭）卸载增加 400ms 冷却拦截，
  彻底解决双击最小化或关闭图片查看器时的误触发最大化；窗口控件与浮层显式声明 `-webkit-app-region: no-drag`
  并贴顶贴边扩大热区，满足菲茨定律并提供瞬时 `:active` 触感反馈。
- `capabilities/default.json` 的 remote 授权是 `http(s)://*` 通配——服务器
  地址是用户运行时配置，静态 capability 无法收窄到具体主机（文件 description
  注明的是「远程源须显式声明才生效」，通配的理由即本条）。威胁模型是用户
  自己的 NAS，接受；若将来远程隧道暴露常态化，再评估收紧。
- 无自动更新器（单用户自用，接受；HANDOVER 记档级同条）。
