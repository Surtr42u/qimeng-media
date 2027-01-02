//! 绮梦影库桌面壳（Tauri 2 连接模式）。
//!
//! 职责边界：壳只做「记住服务器地址 → 开窗加载 → 托盘 → 导航守卫」，
//! 全部业务 UI 由 Go 服务端（默认 :8420）托管的 Web UI 提供 —— B 站桌面客户端同款形态。
//!
//! 窗口不在 tauri.conf.json 里静态声明，而是启动时按「有无配置 / --setup 参数」动态创建：
//! 首次启动（无配置）→ 设置窗；有配置 → 主窗口。切换地址通过受管状态 + `navigate`
//! 原地换页（守卫实时读状态，无需销毁重建窗口，避开窗口 label 释放时序问题）。

#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")] // release 版不弹控制台

mod diag;
mod endpoint_resolve;
mod probe;
mod server_config;

use endpoint_resolve::DiscoveredServer;
use server_config::{
    load_config, navigation_allowed, normalize_fallback_urls, normalize_server_url, save_config,
    ServerConfig,
};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::Mutex;
use tauri::menu::{Menu, MenuItem};
use tauri::tray::{MouseButton, MouseButtonState, TrayIconBuilder, TrayIconEvent};
use tauri::{AppHandle, Manager, WebviewUrl, WebviewWindowBuilder, WindowEvent};

/// 品牌名：复用 android/app/src/main/res/values/strings.xml 的 app_name（单一来源原则）
const APP_TITLE: &str = "绮梦影库";
/// 设置窗静态页（相对 frontendDist = desktop/ui/）
const SETUP_PAGE: &str = "setup.html";
const SETUP_WINDOW_LABEL: &str = "setup";
const MAIN_WINDOW_LABEL: &str = "main";
/// 设置窗尺寸（含局域网自动发现与可选备用地址输入框）
const SETUP_WINDOW_WIDTH: f64 = 460.0;
const SETUP_WINDOW_HEIGHT: f64 = 580.0;
/// 主窗口尺寸（产品需求 1200×800，最小 900×600）
const MAIN_WINDOW_WIDTH: f64 = 1200.0;
const MAIN_WINDOW_HEIGHT: f64 = 800.0;
const MAIN_WINDOW_MIN_WIDTH: f64 = 900.0;
const MAIN_WINDOW_MIN_HEIGHT: f64 = 600.0;
/// 改地址的兜底入口：`绮梦影库 --setup` 直接进设置窗
const SETUP_FLAG: &str = "--setup";
/// 临时覆盖本次运行服务器地址（BL-PORT-1 自动切端口由启动脚本传入，绝不覆写 server.json）
const SERVER_URL_FLAG: &str = "--server-url";
const SERVER_URL_FLAG_PREFIX: &str = "--server-url=";

/// 启动命令行参数解析结果（纯数据，便于单测）。
#[derive(Debug, Default, PartialEq, Eq)]
struct LaunchArgs {
    force_setup: bool,
    server_url_override: Option<String>,
}

/// 解析启动参数（不含 argv[0]）：
/// - `--setup`：强制打开设置窗；
/// - `--server-url <url>` 或 `--server-url=<url>`：经 `normalize_server_url` 校验，非法值忽略。
fn parse_launch_args<I, S>(args: I) -> LaunchArgs
where
    I: IntoIterator<Item = S>,
    S: AsRef<str>,
{
    let mut parsed = LaunchArgs::default();
    let mut iter = args.into_iter();
    while let Some(raw_arg) = iter.next() {
        let arg = raw_arg.as_ref();
        if arg == SETUP_FLAG {
            parsed.force_setup = true;
        } else if arg == SERVER_URL_FLAG {
            if let Some(value) = iter.next() {
                let v = value.as_ref();
                if v == SETUP_FLAG {
                    parsed.force_setup = true;
                } else if let Ok(normalized) = normalize_server_url(v) {
                    parsed.server_url_override = Some(normalized);
                }
            }
        } else if let Some(value) = arg.strip_prefix(SERVER_URL_FLAG_PREFIX) {
            if let Ok(normalized) = normalize_server_url(value) {
                parsed.server_url_override = Some(normalized);
            }
        }
    }
    parsed
}

/// 解析本次运行生效的服务器地址（命令行临时覆盖优先于已保存配置，非法值安全回退）。
fn resolve_initial_server_url(
    override_url: Option<&str>,
    config_url: Option<&str>,
) -> Option<tauri::Url> {
    override_url
        .and_then(|u| normalize_server_url(u).ok())
        .and_then(|u| u.parse().ok())
        .or_else(|| config_url.and_then(|u| u.parse().ok()))
}
/// 主窗口无边框注入脚本（B 站同款：去系统边框，Web UI 顶栏即标题栏，见 titlebar.js 头注）
const TITLEBAR_INJECT: &str = include_str!("titlebar.js");
const TRAY_ID_OPEN_MAIN: &str = "tray-open-main";
const TRAY_ID_CHANGE_SERVER: &str = "tray-change-server";
const TRAY_ID_QUIT: &str = "tray-quit";

/// 弹窗/子窗口自增序号，确保每次 window.open 创建受管唯一 label
static CHILD_WINDOW_SEQ: AtomicU64 = AtomicU64::new(1);

/// 当前生效的服务器地址。None = 尚未配置。
/// 导航守卫每次导航实时读它（而非建窗时烤死），这样"切换服务器地址"只需 navigate 现有窗口。
struct ServerState(Mutex<Option<tauri::Url>>);

/// 守卫判定（读受管状态）：按完整 origin 放行主/子窗口导航；无配置时仅放行 about:blank 兜底
fn navigation_allowed_by_state(app: &AppHandle, target: &tauri::Url) -> bool {
    let state = app.state::<ServerState>();
    let current = state.0.lock().expect("ServerState 锁中毒");
    match current.as_ref() {
        Some(server) => navigation_allowed(server, target),
        None => target.as_str() == "about:blank",
    }
}

/// 关闭全部非主窗/非设置窗的既有子窗口，避免切换服务器后残留旧服原件子窗
fn close_child_windows(app: &AppHandle) {
    for (label, window) in app.webview_windows() {
        if label != MAIN_WINDOW_LABEL && label != SETUP_WINDOW_LABEL {
            let _ = window.close();
        }
    }
}

/// 受管子窗口创建守卫（主窗与子窗 `window.open` / `target="_blank"` 共用）：
/// 目标 URL 必须符合当前完整 origin，否则直接拒绝；放行时以受管 `WebviewWindow` 承接并挂载同款导航守卫。
fn open_guarded_child_window(
    app: &AppHandle,
    target: &tauri::Url,
    features: tauri::webview::NewWindowFeatures,
) -> tauri::webview::NewWindowResponse<tauri::Wry> {
    if !navigation_allowed_by_state(app, target) {
        return tauri::webview::NewWindowResponse::Deny;
    }
    let label = format!("child-{}", CHILD_WINDOW_SEQ.fetch_add(1, Ordering::Relaxed));
    let initial_url: tauri::Url = "about:blank"
        .parse()
        .expect("about:blank 应为合法内置 URL");
    let app_for_nav = app.clone();
    let app_for_nested = app.clone();
    match WebviewWindowBuilder::new(app, label, WebviewUrl::External(initial_url))
        .title(APP_TITLE)
        .window_features(features)
        .on_navigation(move |nav_url| navigation_allowed_by_state(&app_for_nav, nav_url))
        .on_new_window(move |nested_url, nested_features| {
            open_guarded_child_window(&app_for_nested, &nested_url, nested_features)
        })
        .build()
    {
        Ok(window) => tauri::webview::NewWindowResponse::Create { window },
        Err(e) => {
            diag::trace(&format!("child_window_build_failed err={e}"));
            tauri::webview::NewWindowResponse::Deny
        }
    }
}

/// 打开（或聚焦）设置窗
fn open_setup_window(app: &AppHandle) -> Result<(), String> {
    if let Some(existing) = app.get_webview_window(SETUP_WINDOW_LABEL) {
        let _ = existing.unminimize();
        let _ = existing.show();
        let _ = existing.set_focus();
        return Ok(());
    }
    WebviewWindowBuilder::new(app, SETUP_WINDOW_LABEL, WebviewUrl::App(SETUP_PAGE.into()))
        .title(format!("连接服务器 · {APP_TITLE}"))
        .inner_size(SETUP_WINDOW_WIDTH, SETUP_WINDOW_HEIGHT)
        .resizable(false)
        .build()
        .map_err(|e| format!("打开设置窗口失败：{e}"))?;
    Ok(())
}

/// 打开主窗口（已有则原地 navigate 到新地址并聚焦）
fn open_main_window(app: &AppHandle, server: &tauri::Url) -> Result<(), String> {
    if let Some(existing) = app.get_webview_window(MAIN_WINDOW_LABEL) {
        existing
            .navigate(server.clone())
            .map_err(|e| format!("跳转新服务器地址失败：{e}"))?;
        let _ = existing.unminimize();
        let _ = existing.show();
        let _ = existing.set_focus();
        return Ok(());
    }
    let app_for_nav = app.clone();
    let app_for_new_win = app.clone();
    WebviewWindowBuilder::new(app, MAIN_WINDOW_LABEL, WebviewUrl::External(server.clone()))
        .title(APP_TITLE)
        // B 站同款无边框：窗口行为（拖动/三按钮）由 TITLEBAR_INJECT 注入给 Web UI 既有件，
        // 页面加载失败时托盘菜单仍是退出兜底
        .decorations(false)
        // 与 Web 暗色画布 #111216 对齐，消除 LAN/Tailscale 远程加载首帧白闪。
        .background_color(tauri::window::Color(0x11, 0x12, 0x16, 0xFF))
        .initialization_script(TITLEBAR_INJECT)
        .inner_size(MAIN_WINDOW_WIDTH, MAIN_WINDOW_HEIGHT)
        .min_inner_size(MAIN_WINDOW_MIN_WIDTH, MAIN_WINDOW_MIN_HEIGHT)
        .on_navigation(move |target| navigation_allowed_by_state(&app_for_nav, target))
        .on_new_window(move |url, features| open_guarded_child_window(&app_for_new_win, &url, features))
        .build()
        .map_err(|e| format!("打开主窗口失败：{e}"))?;
    Ok(())
}

/// 托盘左键 / 「打开主窗口」共用逻辑：有配置开主窗，没配置进设置窗
fn open_main_or_setup(app: &AppHandle) -> Result<(), String> {
    let state = app.state::<ServerState>();
    let current = state.0.lock().expect("ServerState 锁中毒").clone();
    match current {
        Some(server) => open_main_window(app, &server),
        None => open_setup_window(app),
    }
}

/// 托盘：尽力实现，失败仅告警降级为无托盘（设置窗 --setup 仍是改地址兜底入口）
fn setup_tray(app: &tauri::App) -> Result<(), tauri::Error> {
    let open_main_item = MenuItem::with_id(app, TRAY_ID_OPEN_MAIN, "打开主窗口", true, None::<&str>)?;
    let change_server_item =
        MenuItem::with_id(app, TRAY_ID_CHANGE_SERVER, "切换服务器地址", true, None::<&str>)?;
    let quit_item = MenuItem::with_id(app, TRAY_ID_QUIT, "退出", true, None::<&str>)?;
    let menu = Menu::with_items(app, &[&open_main_item, &change_server_item, &quit_item])?;

    let mut builder = TrayIconBuilder::new()
        .menu(&menu)
        // 左键留给"打开/聚焦主窗口"（B 站同款），菜单走右键
        .show_menu_on_left_click(false)
        .tooltip(APP_TITLE);
    // default_window_icon 来自 bundle.icon（构建期经 tauri icon 生成），拿不到就不设图标
    if let Some(icon) = app.default_window_icon().cloned() {
        builder = builder.icon(icon);
    }
    builder
        .on_menu_event(|app, event| match event.id.as_ref() {
            TRAY_ID_OPEN_MAIN => {
                let _ = open_main_or_setup(app);
            }
            TRAY_ID_CHANGE_SERVER => {
                let _ = open_setup_window(app);
            }
            TRAY_ID_QUIT => app.exit(0),
            _ => {}
        })
        .on_tray_icon_event(|tray, event| {
            if let TrayIconEvent::Click {
                button: MouseButton::Left,
                button_state: MouseButtonState::Up,
                ..
            } = event
            {
                let _ = open_main_or_setup(tray.app_handle());
            }
        })
        .build(app)?;
    Ok(())
}

/// 设置窗回显当前地址（没有配置返回 null，前端保持 placeholder）
#[tauri::command]
fn get_server_url(app: AppHandle) -> Option<String> {
    let dir = app.path().app_config_dir().ok()?;
    load_config(&dir).map(|cfg| cfg.server_url)
}

/// 设置窗回显完整服务器配置（含可选备用地址列表与已绑定实例 ID）
#[tauri::command]
fn get_server_config(app: AppHandle) -> Option<ServerConfig> {
    let dir = app.path().app_config_dir().ok()?;
    load_config(&dir)
}

/// 设置窗「局域网自动发现」：复用本机端点与 UDP 18421 无凭据发现，经匿名 `/api/v1/instance` 探活验证后返回有界去重列表。
#[tauri::command]
async fn discover_lan_servers() -> Vec<DiscoveredServer> {
    endpoint_resolve::discover_lan_servers_live().await
}

/// 设置窗「保存并连接」：规范化 → Rust 侧匿名探活 `/api/v1/instance` → 落盘 → 更新受管状态 → 关闭旧子窗 → 开/跳主窗口 → 关设置窗。
/// 探活失败直接返回错误，绝不覆盖已有 `server.json` 与 `ServerState`；先开主窗再关设置窗，避免出现"全部窗口已销毁"的中间态。
#[tauri::command]
async fn save_server_url(
    app: AppHandle,
    url: String,
    fallback_urls: Option<Vec<String>>,
) -> Result<(), String> {
    let normalized = normalize_server_url(&url)?;
    let instance_id = probe::probe_instance(&normalized).await?;

    let dir = app
        .path()
        .app_config_dir()
        .map_err(|e| format!("无法定位配置目录：{e}"))?;
    let existing = load_config(&dir);
    let resolved_fallbacks = match fallback_urls {
        Some(raw) => normalize_fallback_urls(&raw, &normalized),
        None => existing
            .filter(|old| old.instance_id.as_deref() == Some(instance_id.as_str()))
            .map(|old| normalize_fallback_urls(&old.fallback_urls, &normalized))
            .unwrap_or_default(),
    };
    save_config(
        &dir,
        &ServerConfig {
            server_url: normalized.clone(),
            instance_id: Some(instance_id),
            fallback_urls: resolved_fallbacks,
        },
    )?;

    let server: tauri::Url = normalized
        .parse()
        .map_err(|e| format!("规范化地址回读失败：{e}"))?;
    *app.state::<ServerState>().0.lock().expect("ServerState 锁中毒") = Some(server.clone());
    close_child_windows(&app);
    open_main_window(&app, &server)?;

    if let Some(setup) = app.get_webview_window(SETUP_WINDOW_LABEL) {
        let _ = setup.close();
    }
    Ok(())
}

/// panic 落盘（release 版 windows_subsystem=windows 无控制台，panic 默认进黑洞；
/// 2026-10-06 走查闪退取证增设）：全局钩子把 panic 的时间/线程/位置/消息追加写
/// exe 旁 qimeng-panic.log，再交回默认钩子（调试台行为不变）。钩子内禁止 panic：
/// 全部可失败操作 let _ 吞掉。日志属本机诊断产物，不入库（.gitignore 已盖 target/）。
fn install_panic_logger() {
    let default_hook = std::panic::take_hook();
    std::panic::set_hook(Box::new(move |info| {
        let location = info.location().map(|l| l.to_string()).unwrap_or_default();
        let thread = std::thread::current();
        let thread_name = thread.name().unwrap_or("<unnamed>").to_string();
        let msg = info
            .payload()
            .downcast_ref::<&str>()
            .map(|s| (*s).to_string())
            .or_else(|| info.payload().downcast_ref::<String>().cloned())
            .unwrap_or_else(|| "<非字符串载荷>".to_string());
        let secs = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .map(|d| d.as_secs())
            .unwrap_or(0);
        let line = format!("[{secs}] thread={thread_name} at {location} : {msg}\r\n");
        if let Ok(exe) = std::env::current_exe() {
            if let Some(dir) = exe.parent() {
                let _ = std::fs::OpenOptions::new()
                    .create(true)
                    .append(true)
                    .write(true)
                    .open(dir.join("qimeng-panic.log"))
                    .and_then(|mut f| std::io::Write::write_all(&mut f, line.as_bytes()));
            }
        }
        default_hook(info);
    }));
}

fn main() {
    install_panic_logger();
    tauri::Builder::default()
        .invoke_handler(tauri::generate_handler![
            get_server_url,
            get_server_config,
            save_server_url,
            discover_lan_servers,
        ])
        .on_window_event(|window, event| {
            if let WindowEvent::Destroyed = event {
                let app = window.app_handle();
                diag::trace(&format!("window_destroyed label={}", window.label()));
                // 产品需求：关闭主窗口 = 退出应用（无托盘常驻）。
                // 实现为"任一窗口销毁后若再无窗口则整体退出"，对用户关闭任意最后一个窗口都成立，
                // 也兼容 macOS 默认不随最后一窗退出行为的差异。
                if app.get_webview_window(MAIN_WINDOW_LABEL).is_none()
                    && app.get_webview_window(SETUP_WINDOW_LABEL).is_none()
                {
                    diag::trace("exit_via_all_windows_closed");
                    app.exit(0);
                }
            }
        })
        .setup(|app| {
            if let Ok(log_dir) = app.path().app_log_dir() {
                diag::init_fallback_log_dir(log_dir);
            }
            // 命令行 --server-url 仅作用于本次运行（不覆写 server.json）；非法值自动回退配置/设置窗
            let dir = app.path().app_config_dir()?;
            let launch_args = parse_launch_args(std::env::args().skip(1));
            let mut config = load_config(&dir);
            let mut config_url = config.as_ref().map(|cfg| cfg.server_url.clone());

            // 直接启动（无 --setup 且无 --server-url）时执行匿名追端口、局域网发现与多端点回退
            if !launch_args.force_setup && launch_args.server_url_override.is_none() {
                if let Some(ref mut cfg) = config {
                    if let Some(resolved) =
                        tauri::async_runtime::block_on(endpoint_resolve::resolve_startup_config(cfg))
                    {
                        diag::trace(&format!(
                            "startup_endpoint_resolved url={} bound={} persisted={}",
                            resolved.url, resolved.should_bind_instance, resolved.should_persist_primary
                        ));
                        config_url = Some(resolved.url.clone());
                        if resolved.should_bind_instance {
                            cfg.instance_id = Some(resolved.instance_id);
                            let _ = save_config(&dir, cfg);
                        } else if resolved.should_persist_primary && cfg.server_url != resolved.url {
                            cfg.fallback_urls =
                                normalize_fallback_urls(&cfg.fallback_urls, &resolved.url);
                            cfg.server_url = resolved.url;
                            let _ = save_config(&dir, cfg);
                        }
                    }
                }
            }

            let initial = resolve_initial_server_url(
                launch_args.server_url_override.as_deref(),
                config_url.as_deref(),
            );
            // clone：initial 稍后还要在本闭包里判断走主窗还是设置窗，Mutex 入库会移走所有权
            app.manage(ServerState(Mutex::new(initial.clone())));

            if let Err(e) = setup_tray(app) {
                eprintln!("[qimeng-desktop] 托盘初始化失败，降级为无托盘运行：{e}");
            }

            // App 无 Deref<AppHandle> 实现，窗口辅助函数统一收 &AppHandle，经 handle() 转换
            let handle = app.handle();
            if launch_args.force_setup {
                open_setup_window(handle)?;
            } else if let Some(server) = initial {
                open_main_window(handle, &server)?;
            } else {
                open_setup_window(handle)?;
            }
            Ok(())
        })
        .build(tauri::generate_context!())
        .expect("绮梦影库桌面壳启动失败")
        .run(|_app, event| match event {
            // 退出原因落盘（2026-10-06 闪退排查）：进程"干净退场"不留系统级
            // 崩溃痕迹，这里能回答「tauri 为什么决定退出」
            tauri::RunEvent::ExitRequested { code, .. } => {
                diag::trace(&format!("exit_requested code={code:?}"));
            }
            tauri::RunEvent::Exit => diag::trace("event_loop_exit"),
            _ => {}
        });
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parse_launch_args_supports_setup_and_server_url_forms() {
        assert_eq!(
            parse_launch_args(["--setup"]),
            LaunchArgs {
                force_setup: true,
                server_url_override: None,
            }
        );
        assert_eq!(
            parse_launch_args(["--server-url", "127.0.0.1:28420/"]),
            LaunchArgs {
                force_setup: false,
                server_url_override: Some("http://127.0.0.1:28420".to_string()),
            }
        );
        assert_eq!(
            parse_launch_args(["--server-url=http://127.0.0.1:28421/"]),
            LaunchArgs {
                force_setup: false,
                server_url_override: Some("http://127.0.0.1:28421".to_string()),
            }
        );
    }

    #[test]
    fn parse_launch_args_ignores_invalid_or_missing_server_url() {
        assert_eq!(
            parse_launch_args(["--server-url", "ftp://127.0.0.1:8420"]),
            LaunchArgs::default()
        );
        assert_eq!(
            parse_launch_args(["--server-url=http://127.0.0.1:8420/subpath"]),
            LaunchArgs::default()
        );
        assert_eq!(parse_launch_args(["--server-url"]), LaunchArgs::default());
        assert_eq!(
            parse_launch_args(["--server-url", "--setup"]),
            LaunchArgs {
                force_setup: true,
                server_url_override: None,
            }
        );
        assert_eq!(
            parse_launch_args(["--server-url", "http://127.0.0.1:28422", "--server-url", "ftp://bad"]),
            LaunchArgs {
                force_setup: false,
                server_url_override: Some("http://127.0.0.1:28422".to_string()),
            }
        );
    }

    #[test]
    fn resolve_initial_server_url_prefers_valid_override_without_losing_fallback() {
        let overridden = resolve_initial_server_url(
            Some("http://127.0.0.1:28420"),
            Some("http://192.0.2.8:8420"),
        );
        assert_eq!(
            overridden.as_ref().map(|u| u.as_str()),
            Some("http://127.0.0.1:28420/")
        );

        let fallback = resolve_initial_server_url(
            Some("ftp://invalid"),
            Some("http://192.0.2.8:8420"),
        );
        assert_eq!(
            fallback.as_ref().map(|u| u.as_str()),
            Some("http://192.0.2.8:8420/")
        );

        assert!(resolve_initial_server_url(None, None).is_none());
    }
}
