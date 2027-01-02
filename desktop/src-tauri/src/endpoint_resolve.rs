//! 直接启动时的自动追端口、局域网 UDP 发现与多端点回退。
//!
//! 安全铁律：
//! - 任何候选端点切换前都必须通过匿名 `GET /api/v1/instance`（禁重定向、无凭据）严格校验
//!   `instanceId == cfg.instance_id`；未绑定 `instance_id` 时仅在主地址自身可达时首次绑定，
//!   绝不对陌生发现地址或备用地址盲绑定；
//! - `runtime-endpoint.json` 仅在主地址为回环地址时读取，拒绝符号链接、非普通文件、超 `16 KiB`
//!   及非回环 URL；
//! - UDP `18421` 局域网发现线格式与 `server/internal/landiscovery/discovery.go` 逐字节一致。

use crate::probe::probe_instance_with_timeout;
use crate::server_config::{normalize_server_url, ServerConfig};
use serde::{Deserialize, Serialize};
use std::collections::HashSet;
use std::fs;
use std::future::{poll_fn, Future};
use std::io::Read;
use std::net::{IpAddr, Ipv4Addr, SocketAddr, UdpSocket};
use std::path::{Path, PathBuf};
use std::pin::Pin;
use std::sync::atomic::{AtomicU64, Ordering};
use std::task::Poll;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

/// 确定性短备选端口表（与 Android `ServerAddress.FALLBACK_PORTS` 对齐）。
pub const FALLBACK_PORTS: [u16; 4] = [8420, 18420, 28420, 38420];
/// 服务端 `BL-PORT-1` 落盘的本机运行端点文件名。
pub const RUNTIME_ENDPOINT_FILE_NAME: &str = "runtime-endpoint.json";
/// `runtime-endpoint.json` 读取体积上限（16 KiB）。
pub const RUNTIME_ENDPOINT_MAX_BYTES: usize = 16 * 1024;
/// 局域网无凭据 UDP 发现端口与线格式常量。
pub const LAN_DISCOVERY_PORT: u16 = 18421;
pub const DISCOVERY_PACKET_SIZE: usize = 96;
pub const DISCOVERY_REQUEST_PREFIX: &str = "QIMENG_DISCOVER_V1:";
pub const DISCOVERY_RESPONSE_PREFIX: &str = "QIMENG_SERVER_V1:";
pub const DISCOVERY_NONCE_LEN: usize = 32;
/// 启动追端口单次匿名探活、UDP 发现、首个回包提前收敛、远程回退预留与总预算上限（毫秒）。
pub const STARTUP_PROBE_TIMEOUT_MS: u64 = 900;
pub const DISCOVERY_TIMEOUT_MS: u64 = 800;
pub const DISCOVERY_EARLY_EXIT_MS: u64 = 150;
/// 预留给步骤 ④ `fallback_urls`（Tailscale / 穿透域名）的独立预算，防局域网黑洞饿死远程回退。
pub const STARTUP_FALLBACK_BUDGET_MS: u64 = 1000;
pub const STARTUP_RESOLVE_TOTAL_BUDGET_MS: u64 = 3200;
const MAX_DISCOVERED_ENDPOINTS: usize = 16;
/// 局域网一键扫描最多返回的已验证服务端条数上限（有界）。
pub const MAX_DISCOVERED_SERVERS: usize = 8;
/// 局域网一键扫描单次匿名探活超时上限（毫秒）。
pub const SCAN_PROBE_TIMEOUT_MS: u64 = 900;

static NONCE_SEQ: AtomicU64 = AtomicU64::new(1);

/// 局域网一键扫描发现并经匿名 `/api/v1/instance` 探活验证的服务端条目。
#[derive(Debug, Clone, Serialize, PartialEq, Eq)]
pub struct DiscoveredServer {
    pub url: String,
    pub instance_id: String,
    pub is_local: bool,
}

#[derive(Debug, Deserialize)]
struct RuntimeEndpointFile {
    #[serde(rename = "localUrl")]
    local_url: Option<String>,
    port: Option<u16>,
}

/// 启动解析成功结果，告知调用方实际生效地址以及是否需要回写 `server.json`。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ResolvedEndpoint {
    pub url: String,
    pub instance_id: String,
    /// 主地址首次可达且先前未绑定 `instance_id` 时为 `true`。
    pub should_bind_instance: bool,
    /// 局域网/固定备选端口追回同实例地址时为 `true`；临时 `runtime-endpoint.json` 与远程 `fallback_urls` 为 `false`。
    pub should_persist_primary: bool,
}

fn parse_ip_host(normalized_url: &str) -> Option<(tauri::Url, String, Option<IpAddr>)> {
    let parsed = tauri::Url::parse(normalized_url).ok()?;
    let host = parsed.host_str()?.to_string();
    let stripped = host.trim_start_matches('[').trim_end_matches(']');
    let ip = stripped.parse::<IpAddr>().ok();
    Some((parsed, host, ip))
}

/// 是否为本机回环地址（`127.0.0.1`、`localhost`、`::1`）。
pub fn is_loopback_url(normalized_url: &str) -> bool {
    let Some((_, host, ip)) = parse_ip_host(normalized_url) else {
        return false;
    };
    if host.eq_ignore_ascii_case("localhost") {
        return true;
    }
    matches!(ip, Some(addr) if addr.is_loopback())
}

fn is_tailscale_ip(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => {
            let o = v4.octets();
            o[0] == 100 && (o[1] & 0xc0) == 64
        }
        IpAddr::V6(v6) => {
            let s = v6.segments();
            s[0] == 0xfd7a && s[1] == 0x115c && s[2] == 0xa1e0
        }
    }
}

/// 是否为私网局域网地址（排除回环与 Tailscale `100.64.0.0/10` / `fd7a:115c:a1e0::/48` / `*.ts.net`）。
pub fn is_private_lan_url(normalized_url: &str) -> bool {
    let Some((_, host, ip)) = parse_ip_host(normalized_url) else {
        return false;
    };
    if host.to_ascii_lowercase().ends_with(".ts.net") {
        return false;
    }
    match ip {
        Some(addr) if addr.is_loopback() || is_tailscale_ip(addr) => false,
        Some(IpAddr::V4(v4)) => v4.is_private() || v4.is_link_local(),
        Some(IpAddr::V6(v6)) => {
            let s0 = v6.segments()[0];
            (s0 & 0xfe00) == 0xfc00 || (s0 & 0xffc0) == 0xfe80
        }
        None => false,
    }
}

fn ipv4_of_url(normalized_url: &str) -> Option<Ipv4Addr> {
    match parse_ip_host(normalized_url)?.2 {
        Some(IpAddr::V4(v4)) => Some(v4),
        _ => None,
    }
}

/// 生成同主机确定性短备选端口 URL 列表（跳过当前端口，保持原 scheme 与 IPv6 方括号）。
pub fn candidate_port_urls(normalized_url: &str) -> Vec<String> {
    let Ok(base) = tauri::Url::parse(normalized_url) else {
        return Vec::new();
    };
    let current_port = base.port_or_known_default();
    let mut out = Vec::new();
    for port in FALLBACK_PORTS {
        if current_port == Some(port) {
            continue;
        }
        let mut next = base.clone();
        if next.set_port(Some(port)).is_err() {
            continue;
        }
        if let Ok(norm) = normalize_server_url(next.as_str()) {
            if !out.contains(&norm) {
                out.push(norm);
            }
        }
    }
    out
}

/// 安全读取 `runtime-endpoint.json`：拒绝符号链接、非普通文件、超出 16 KiB 与非回环 URL。
pub fn read_runtime_endpoint_file(path: &Path) -> Option<String> {
    let meta = fs::symlink_metadata(path).ok()?;
    if !meta.file_type().is_file() || meta.len() > RUNTIME_ENDPOINT_MAX_BYTES as u64 {
        return None;
    }
    let file = fs::File::open(path).ok()?;
    let mut buf = Vec::new();
    file.take((RUNTIME_ENDPOINT_MAX_BYTES + 1) as u64)
        .read_to_end(&mut buf)
        .ok()?;
    if buf.len() > RUNTIME_ENDPOINT_MAX_BYTES {
        return None;
    }
    let parsed: RuntimeEndpointFile = serde_json::from_slice(&buf).ok()?;
    let candidate = if let Some(local_url) = parsed
        .local_url
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty())
    {
        normalize_server_url(local_url).ok()?
    } else if let Some(port) = parsed.port.filter(|&p| p >= 1) {
        format!("http://127.0.0.1:{port}")
    } else {
        return None;
    };
    if !is_loopback_url(&candidate) {
        return None;
    }
    Some(candidate)
}

/// 推导可能的本机 `runtime-endpoint.json` 候选路径（仅基于环境变量与可执行文件相对目录）。
pub fn candidate_runtime_endpoint_paths() -> Vec<PathBuf> {
    let mut paths = Vec::new();
    if let Some(dir) = std::env::var_os("QIMENG_DATA_DIR").filter(|v| !v.is_empty()) {
        paths.push(PathBuf::from(dir).join(RUNTIME_ENDPOINT_FILE_NAME));
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(parent) = exe.parent() {
            paths.push(parent.join("qimeng-data").join(RUNTIME_ENDPOINT_FILE_NAME));
            paths.push(parent.join(RUNTIME_ENDPOINT_FILE_NAME));
            if let Some(grand) = parent.parent() {
                paths.push(grand.join("qimeng-data").join(RUNTIME_ENDPOINT_FILE_NAME));
            }
        }
    }
    let mut deduped = Vec::new();
    for p in paths {
        if !deduped.contains(&p) {
            deduped.push(p);
        }
    }
    deduped
}

fn is_lower_hex_nonce(nonce: &str) -> bool {
    nonce.len() == DISCOVERY_NONCE_LEN
        && nonce
            .bytes()
            .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
}

/// 构造定长 96 字节 ASCII 空格填充的 UDP 发现请求包。
pub fn build_discovery_request(nonce_hex: &str) -> Result<[u8; DISCOVERY_PACKET_SIZE], String> {
    if !is_lower_hex_nonce(nonce_hex) {
        return Err("发现 nonce 必须是 32 位小写十六进制字符串".to_string());
    }
    let mut packet = [b' '; DISCOVERY_PACKET_SIZE];
    let prefix = DISCOVERY_REQUEST_PREFIX.as_bytes();
    let nonce = nonce_hex.as_bytes();
    packet[..prefix.len()].copy_from_slice(prefix);
    packet[prefix.len()..prefix.len() + nonce.len()].copy_from_slice(nonce);
    Ok(packet)
}

/// 解析局域网发现回包，仅接受 nonce 匹配、端口合法且来源为私网/链路本地/回环 IPv4。
pub fn parse_discovery_response(
    packet: &[u8],
    expected_nonce: &str,
    sender_ip: Ipv4Addr,
) -> Option<String> {
    if packet.len() > DISCOVERY_PACKET_SIZE || !is_lower_hex_nonce(expected_nonce) {
        return None;
    }
    if !sender_ip.is_private() && !sender_ip.is_link_local() && !sender_ip.is_loopback() {
        return None;
    }
    let text = std::str::from_utf8(packet).ok()?;
    let rest = text.strip_prefix(DISCOVERY_RESPONSE_PREFIX)?;
    let (nonce, port_text) = rest.split_once(':')?;
    if nonce != expected_nonce {
        return None;
    }
    if port_text.is_empty() || !port_text.bytes().all(|b| b.is_ascii_digit()) {
        return None;
    }
    let port: u16 = port_text.parse().ok()?;
    if port == 0 {
        return None;
    }
    Some(format!("http://{sender_ip}:{port}"))
}

fn splitmix64(mut x: u64) -> u64 {
    x = x.wrapping_add(0x9e37_79b9_7f4a_7c15);
    x = (x ^ (x >> 30)).wrapping_mul(0xbf58_476d_1ce4_e5b9);
    x = (x ^ (x >> 27)).wrapping_mul(0x94d0_49bb_1331_11eb);
    x ^ (x >> 31)
}

fn generate_nonce_hex32() -> String {
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos() as u64)
        .unwrap_or(0);
    let pid = u64::from(std::process::id());
    let seq = NONCE_SEQ.fetch_add(1, Ordering::Relaxed);
    let hi = splitmix64(nanos ^ pid.rotate_left(17) ^ seq);
    let lo = splitmix64(hi ^ nanos.rotate_right(13) ^ seq.wrapping_mul(0x517c_c1b7_2722_0a95));
    format!("{hi:016x}{lo:016x}")
}

/// 发起轻量 UDP `18421` 局域网无凭据发现，返回最多 16 个去重候选 HTTP URL。
pub fn discover_lan_urls(preferred_host: Option<Ipv4Addr>, timeout: Duration) -> Vec<String> {
    let Ok(socket) = UdpSocket::bind("0.0.0.0:0") else {
        return Vec::new();
    };
    let _ = socket.set_broadcast(true);
    let nonce = generate_nonce_hex32();
    let Ok(packet) = build_discovery_request(&nonce) else {
        return Vec::new();
    };

    if let Some(host) = preferred_host {
        if host.is_private() || host.is_link_local() || host.is_loopback() {
            let _ = socket.send_to(&packet, SocketAddr::from((host, LAN_DISCOVERY_PORT)));
        }
    }
    let _ = socket.send_to(
        &packet,
        SocketAddr::from((Ipv4Addr::BROADCAST, LAN_DISCOVERY_PORT)),
    );

    let mut deadline = Instant::now() + timeout;
    let mut got_first_reply = false;
    let mut buf = [0u8; DISCOVERY_PACKET_SIZE + 1];
    let mut results = Vec::new();
    loop {
        let Some(remaining) = deadline.checked_duration_since(Instant::now()) else {
            break;
        };
        if remaining.is_zero() {
            break;
        }
        let _ = socket.set_read_timeout(Some(remaining));
        let Ok((n, SocketAddr::V4(peer))) = socket.recv_from(&mut buf) else {
            break;
        };
        if let Some(url) = parse_discovery_response(&buf[..n], &nonce, *peer.ip()) {
            if !results.contains(&url) {
                results.push(url);
                if !got_first_reply {
                    got_first_reply = true;
                    let early_deadline =
                        Instant::now() + Duration::from_millis(DISCOVERY_EARLY_EXIT_MS);
                    if early_deadline < deadline {
                        deadline = early_deadline;
                    }
                }
                if results.len() >= MAX_DISCOVERED_ENDPOINTS {
                    break;
                }
            }
        }
    }
    results
}

/// 规范化、安全过滤（仅保留本机回环与私网局域网）、去重并整理候选发现地址：
/// 本机回环优先排前，其余按发现先后保留，总数受 `MAX_DISCOVERED_ENDPOINTS` 封顶。
pub fn prepare_discovery_candidates(raw_urls: Vec<String>) -> Vec<String> {
    let mut seen = HashSet::new();
    let mut local = Vec::new();
    let mut lan = Vec::new();
    for raw in raw_urls {
        let Ok(norm) = normalize_server_url(&raw) else {
            continue;
        };
        let is_local = is_loopback_url(&norm);
        if !is_local && !is_private_lan_url(&norm) {
            continue;
        }
        if !seen.insert(norm.clone()) {
            continue;
        }
        if is_local {
            local.push(norm);
        } else {
            lan.push(norm);
        }
    }
    local.extend(lan);
    local.truncate(MAX_DISCOVERED_ENDPOINTS);
    local
}

/// 汇总整理探活通过的发现结果（纯函数）：
/// 规范化 URL、过滤非法/非局域网回环地址与空 `instance_id`、按 URL 去重、
/// 稳定排序（本机回环最前 → 最近可用地址次之 → 其余按响应先后），并截断至 `max_items`。
pub fn finalize_discovered_servers(
    entries: Vec<DiscoveredServer>,
    preferred_url: Option<&str>,
    max_items: usize,
) -> Vec<DiscoveredServer> {
    if max_items == 0 {
        return Vec::new();
    }
    let preferred_norm = preferred_url.and_then(|u| normalize_server_url(u).ok());
    let mut seen = HashSet::new();
    let mut cleaned = Vec::new();
    for entry in entries {
        let Ok(norm_url) = normalize_server_url(&entry.url) else {
            continue;
        };
        let instance_id = entry.instance_id.trim();
        if instance_id.is_empty() {
            continue;
        }
        let is_local = is_loopback_url(&norm_url);
        if !is_local && !is_private_lan_url(&norm_url) {
            continue;
        }
        if !seen.insert(norm_url.clone()) {
            continue;
        }
        cleaned.push(DiscoveredServer {
            url: norm_url,
            instance_id: instance_id.to_string(),
            is_local,
        });
    }
    cleaned.sort_by_key(|server| {
        if server.is_local {
            0u8
        } else if preferred_norm.as_deref() == Some(server.url.as_str()) {
            1u8
        } else {
            2u8
        }
    });
    cleaned.truncate(max_items);
    cleaned
}

/// 过滤探活失败项并将成功项汇总去重、排序与截断（纯函数，供生产扫描与单元测试共用）。
pub fn collect_probed_servers(
    outcomes: Vec<(String, Result<String, String>)>,
    preferred_url: Option<&str>,
    max_items: usize,
) -> Vec<DiscoveredServer> {
    let verified = outcomes
        .into_iter()
        .filter_map(|(url, res)| {
            let instance_id = res.ok()?;
            let is_local = is_loopback_url(&url);
            Some(DiscoveredServer {
                url,
                instance_id,
                is_local,
            })
        })
        .collect();
    finalize_discovered_servers(verified, preferred_url, max_items)
}

/// 可注入探活与发现依赖的局域网扫描编排函数，便于确定性单测。
#[cfg(test)]
pub async fn discover_lan_servers_with<P, PFut, D, DFut>(
    runtime_paths: &[PathBuf],
    preferred_url: Option<&str>,
    mut probe_fn: P,
    discover_fn: D,
) -> Vec<DiscoveredServer>
where
    P: FnMut(String) -> PFut,
    PFut: Future<Output = Result<String, String>>,
    D: FnOnce() -> DFut,
    DFut: Future<Output = Vec<String>>,
{
    let mut raw_urls: Vec<String> = runtime_paths
        .iter()
        .filter_map(|p| read_runtime_endpoint_file(p))
        .collect();
    raw_urls.extend(discover_fn().await);
    let candidates = prepare_discovery_candidates(raw_urls);
    if candidates.is_empty() {
        return Vec::new();
    }

    let mut outcomes = Vec::with_capacity(candidates.len());
    for url in candidates {
        let res = probe_fn(url.clone()).await;
        outcomes.push((url, res));
    }
    collect_probed_servers(outcomes, preferred_url, MAX_DISCOVERED_SERVERS)
}

/// 生产入口：复用本机 `runtime-endpoint.json` 与 UDP `18421` 发现，
/// 并发执行匿名 `/api/v1/instance` 探活（禁重定向、零凭据），返回去重排序后的有界服务端列表。
pub async fn discover_lan_servers_live() -> Vec<DiscoveredServer> {
    let mut raw_urls: Vec<String> = candidate_runtime_endpoint_paths()
        .iter()
        .filter_map(|p| read_runtime_endpoint_file(p))
        .collect();
    let udp_urls = tauri::async_runtime::spawn_blocking(|| {
        discover_lan_urls(None, Duration::from_millis(DISCOVERY_TIMEOUT_MS))
    })
    .await
    .unwrap_or_default();
    raw_urls.extend(udp_urls);

    let candidates = prepare_discovery_candidates(raw_urls);
    if candidates.is_empty() {
        return Vec::new();
    }

    let probe_timeout = Duration::from_millis(SCAN_PROBE_TIMEOUT_MS);
    let mut tasks = Vec::with_capacity(candidates.len());
    for url in candidates {
        let handle = tauri::async_runtime::spawn(async move {
            let res = probe_instance_with_timeout(&url, probe_timeout).await;
            (url, res)
        });
        tasks.push(handle);
    }

    let mut outcomes = Vec::with_capacity(tasks.len());
    for handle in tasks {
        if let Ok(outcome) = handle.await {
            outcomes.push(outcome);
        }
    }
    collect_probed_servers(outcomes, None, MAX_DISCOVERED_SERVERS)
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
enum ProbePhase {
    Primary,
    Lan,
    Fallback,
}

async fn try_candidates<P, PFut>(
    candidates: Vec<String>,
    expected_instance_id: &str,
    should_persist_primary: bool,
    tried: &mut HashSet<String>,
    mut probe_fn: P,
) -> Option<ResolvedEndpoint>
where
    P: FnMut(String) -> PFut,
    PFut: Future<Output = Result<String, String>>,
{
    for raw in candidates {
        let Ok(norm) = normalize_server_url(&raw) else {
            continue;
        };
        if !tried.insert(norm.clone()) {
            continue;
        }
        if let Ok(actual_id) = probe_fn(norm.clone()).await {
            if actual_id == expected_instance_id {
                return Some(ResolvedEndpoint {
                    url: norm,
                    instance_id: actual_id,
                    should_bind_instance: false,
                    should_persist_primary,
                });
            }
        }
    }
    None
}

/// 无外部依赖并发竞速探活多个候选 URL（仅用 `std::future::poll_fn` + `Pin<Box<_>>`）。
/// 返回首个匹配 `expected_instance_id` 的端点并立即丢弃其余在途探测，避免黑洞端口串行耗尽预算。
async fn try_candidates_concurrent<P, PFut>(
    candidates: Vec<String>,
    expected_instance_id: &str,
    should_persist_primary: bool,
    tried: &mut HashSet<String>,
    mut probe_fn: P,
) -> Option<ResolvedEndpoint>
where
    P: FnMut(String) -> PFut,
    PFut: Future<Output = Result<String, String>>,
{
    let mut pending: Vec<(String, Pin<Box<PFut>>)> = Vec::new();
    for raw in candidates {
        let Ok(norm) = normalize_server_url(&raw) else {
            continue;
        };
        if !tried.insert(norm.clone()) {
            continue;
        }
        pending.push((norm.clone(), Box::pin(probe_fn(norm))));
    }
    if pending.is_empty() {
        return None;
    }

    poll_fn(|cx| {
        let mut i = 0;
        while i < pending.len() {
            match pending[i].1.as_mut().poll(cx) {
                Poll::Ready(Ok(actual_id)) if actual_id == expected_instance_id => {
                    let (url, _) = pending.swap_remove(i);
                    return Poll::Ready(Some(ResolvedEndpoint {
                        url,
                        instance_id: actual_id,
                        should_bind_instance: false,
                        should_persist_primary,
                    }));
                }
                Poll::Ready(_) => {
                    pending.swap_remove(i);
                }
                Poll::Pending => {
                    i += 1;
                }
            }
        }
        if pending.is_empty() {
            Poll::Ready(None)
        } else {
            Poll::Pending
        }
    })
    .await
}

/// 分阶段启动端点解析（区分主地址/LAN/远程回退阶段以便为 `fallback_urls` 预留独立预算）。
async fn resolve_startup_endpoint_phased<P, PFut, D, DFut>(
    cfg: &ServerConfig,
    runtime_paths: &[PathBuf],
    mut probe_fn: P,
    discover_fn: D,
) -> Option<ResolvedEndpoint>
where
    P: FnMut(String, ProbePhase) -> PFut,
    PFut: Future<Output = Result<String, String>>,
    D: FnOnce(Option<Ipv4Addr>) -> DFut,
    DFut: Future<Output = Vec<String>>,
{
    let primary = normalize_server_url(&cfg.server_url).ok()?;
    let expected = cfg
        .instance_id
        .as_deref()
        .map(str::trim)
        .filter(|s| !s.is_empty());

    // ① 主地址匿名探活
    if let Ok(actual_id) = probe_fn(primary.clone(), ProbePhase::Primary).await {
        match expected {
            None => {
                return Some(ResolvedEndpoint {
                    url: primary,
                    instance_id: actual_id,
                    should_bind_instance: true,
                    should_persist_primary: false,
                });
            }
            Some(exp) if exp == actual_id => {
                return Some(ResolvedEndpoint {
                    url: primary,
                    instance_id: actual_id,
                    should_bind_instance: false,
                    should_persist_primary: false,
                });
            }
            Some(_) => {
                // 主地址端口已被其他实例占用，继续按已绑定 instance_id 追回真实实例
            }
        }
    }

    // 未绑定 instance_id 时绝不向陌生发现地址或备用地址追连/盲绑定
    let expected_id = expected?;
    let mut tried = HashSet::new();
    tried.insert(primary.clone());

    // ② 回环主地址：先读 runtime-endpoint.json（不覆写主地址），再并发探确定性短备选端口
    if is_loopback_url(&primary) {
        let runtime_urls: Vec<String> = runtime_paths
            .iter()
            .filter_map(|p| read_runtime_endpoint_file(p))
            .collect();
        if let Some(found) = try_candidates(runtime_urls, expected_id, false, &mut tried, |u| {
            probe_fn(u, ProbePhase::Lan)
        })
        .await
        {
            return Some(found);
        }
        let port_urls = candidate_port_urls(&primary);
        if let Some(found) =
            try_candidates_concurrent(port_urls, expected_id, true, &mut tried, |u| {
                probe_fn(u, ProbePhase::Lan)
            })
            .await
        {
            return Some(found);
        }
    } else if is_private_lan_url(&primary) {
        // ③ 私网局域网主地址：并发探同主机短备选端口（仅占 1 个超时窗），再发起轻量 UDP 18421 发现
        let port_urls = candidate_port_urls(&primary);
        if let Some(found) =
            try_candidates_concurrent(port_urls, expected_id, true, &mut tried, |u| {
                probe_fn(u, ProbePhase::Lan)
            })
            .await
        {
            return Some(found);
        }
        let discovered: Vec<String> = discover_fn(ipv4_of_url(&primary))
            .await
            .into_iter()
            .filter(|u| is_private_lan_url(u))
            .collect();
        if let Some(found) =
            try_candidates_concurrent(discovered, expected_id, true, &mut tried, |u| {
                probe_fn(u, ProbePhase::Lan)
            })
            .await
        {
            return Some(found);
        }
    }

    // ④ 远程/备用地址兜底（并发探活 + 独立预留预算，不覆写已保存主地址）
    try_candidates_concurrent(
        cfg.fallback_urls.clone(),
        expected_id,
        false,
        &mut tried,
        |u| probe_fn(u, ProbePhase::Fallback),
    )
    .await
}

/// 纯编排启动端点解析（注入探活与 UDP 发现函数，便于确定性单测）。
pub async fn resolve_startup_endpoint<P, PFut, D, DFut>(
    cfg: &ServerConfig,
    runtime_paths: &[PathBuf],
    mut probe_fn: P,
    discover_fn: D,
) -> Option<ResolvedEndpoint>
where
    P: FnMut(String) -> PFut,
    PFut: Future<Output = Result<String, String>>,
    D: FnOnce(Option<Ipv4Addr>) -> DFut,
    DFut: Future<Output = Vec<String>>,
{
    resolve_startup_endpoint_phased(
        cfg,
        runtime_paths,
        move |url, _phase| probe_fn(url),
        discover_fn,
    )
    .await
}

/// 生产入口：使用真实匿名 HTTP 探活（并发端口探活 + 远程回退独立预留预算）与 `spawn_blocking` UDP `18421` 发现。
pub async fn resolve_startup_config(cfg: &ServerConfig) -> Option<ResolvedEndpoint> {
    let runtime_paths = candidate_runtime_endpoint_paths();
    let probe_cap = Duration::from_millis(STARTUP_PROBE_TIMEOUT_MS);
    let discovery_cap = Duration::from_millis(DISCOVERY_TIMEOUT_MS);
    let start = Instant::now();
    let total_deadline = start + Duration::from_millis(STARTUP_RESOLVE_TOTAL_BUDGET_MS);
    let lan_deadline = start
        + Duration::from_millis(
            STARTUP_RESOLVE_TOTAL_BUDGET_MS.saturating_sub(STARTUP_FALLBACK_BUDGET_MS),
        );
    resolve_startup_endpoint_phased(
        cfg,
        &runtime_paths,
        move |url, phase| async move {
            let phase_deadline = match phase {
                ProbePhase::Fallback => total_deadline,
                ProbePhase::Primary | ProbePhase::Lan => lan_deadline,
            };
            let remaining = phase_deadline.saturating_duration_since(Instant::now());
            if remaining.is_zero() {
                return Err("启动追端口阶段预算已耗尽".to_string());
            }
            let req_cap = match phase {
                ProbePhase::Fallback => Duration::from_millis(STARTUP_FALLBACK_BUDGET_MS),
                ProbePhase::Primary | ProbePhase::Lan => probe_cap,
            };
            probe_instance_with_timeout(&url, remaining.min(req_cap)).await
        },
        move |preferred_host| async move {
            let remaining = lan_deadline.saturating_duration_since(Instant::now());
            if remaining.is_zero() {
                return Vec::new();
            }
            let disc_timeout = remaining.min(discovery_cap);
            tauri::async_runtime::spawn_blocking(move || {
                discover_lan_urls(preferred_host, disc_timeout)
            })
            .await
            .unwrap_or_default()
        },
    )
    .await
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::server_config::navigation_allowed;
    use std::io::Write;
    use std::net::TcpListener;
    use std::sync::Arc;
    use std::sync::atomic::AtomicBool;

    fn spawn_instance_server(instance_id: &'static str) -> (String, Arc<AtomicBool>) {
        let listener = TcpListener::bind("127.0.0.1:0").expect("绑定回环测试端口应成功");
        let addr = listener.local_addr().expect("读取回环地址应成功");
        let _ = listener.set_nonblocking(true);
        let stop = Arc::new(AtomicBool::new(false));
        let stop_flag = stop.clone();
        let body = format!(r#"{{"instanceId":"{instance_id}","version":"2.0.0"}}"#);
        let response = format!(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}",
            body.len(),
            body
        )
        .into_bytes();
        std::thread::spawn(move || {
            while !stop_flag.load(Ordering::Relaxed) {
                match listener.accept() {
                    Ok((mut stream, _)) => {
                        let _ = stream.set_nonblocking(false);
                        let mut req = [0u8; 1024];
                        let _ = stream.read(&mut req);
                        let _ = stream.write_all(&response);
                        let _ = stream.flush();
                    }
                    Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {
                        std::thread::sleep(Duration::from_millis(10));
                    }
                    Err(_) => break,
                }
            }
        });
        (format!("http://{addr}"), stop)
    }

    fn temp_dir(tag: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "qm_ep_resolve_{}_{}_{}",
            tag,
            std::process::id(),
            NONCE_SEQ.fetch_add(1, Ordering::Relaxed)
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).expect("创建临时目录应成功");
        dir
    }

    #[test]
    fn url分类_回环_局域网_排除tailscale() {
        assert!(is_loopback_url("http://127.0.0.1:8420"));
        assert!(is_loopback_url("http://localhost:8420"));
        assert!(is_loopback_url("http://[::1]:8420"));
        assert!(!is_loopback_url("http://192.0.2.8:8420"));

        assert!(is_private_lan_url("http://192.168.1.10:8420"));
        assert!(is_private_lan_url("http://10.0.0.5:8420"));
        assert!(is_private_lan_url("http://172.16.0.9:8420"));
        assert!(!is_private_lan_url("http://127.0.0.1:8420"));
        assert!(!is_private_lan_url("http://100.64.10.2:8420"));
        assert!(!is_private_lan_url("https://nas.example.ts.net:8420"));
        assert!(!is_private_lan_url("http://[fd7a:115c:a1e0::1]:8420"));
        assert!(!is_private_lan_url("https://qimeng.example.com"));
    }

    #[test]
    fn udp发现线格式_定长96字节与严格校验() {
        let nonce = "0123456789abcdef0123456789abcdef";
        let req = build_discovery_request(nonce).expect("合法 nonce 应生成 96 字节包");
        assert_eq!(req.len(), DISCOVERY_PACKET_SIZE);
        let req_str = std::str::from_utf8(&req).unwrap();
        assert!(req_str.starts_with("QIMENG_DISCOVER_V1:0123456789abcdef0123456789abcdef"));
        assert!(req_str[51..].bytes().all(|b| b == b' '));
        assert!(build_discovery_request("UPPER0123456789abcdef0123456789a").is_err());
        assert!(build_discovery_request("short").is_err());

        let private_ip = Ipv4Addr::new(192, 168, 1, 20);
        let reply = format!("QIMENG_SERVER_V1:{nonce}:28420");
        assert_eq!(
            parse_discovery_response(reply.as_bytes(), nonce, private_ip),
            Some("http://192.168.1.20:28420".to_string())
        );
        // nonce 不匹配 / 公网来源 / 非法端口 / 超长载荷全部拒绝
        assert!(parse_discovery_response(
            b"QIMENG_SERVER_V1:fedcba9876543210fedcba9876543210:8420",
            nonce,
            private_ip
        )
        .is_none());
        assert!(parse_discovery_response(reply.as_bytes(), nonce, Ipv4Addr::new(198, 51, 100, 1)).is_none());
        assert!(parse_discovery_response(
            format!("QIMENG_SERVER_V1:{nonce}:0").as_bytes(),
            nonce,
            private_ip
        )
        .is_none());
        let oversized = vec![b'x'; DISCOVERY_PACKET_SIZE + 1];
        assert!(parse_discovery_response(&oversized, nonce, private_ip).is_none());
    }

    #[test]
    fn 读取runtime_endpoint_拒绝非回环与超限() {
        let dir = temp_dir("runtime");
        let ok_file = dir.join(RUNTIME_ENDPOINT_FILE_NAME);
        fs::write(&ok_file, r#"{"pid":1,"port":28420,"localUrl":"http://127.0.0.1:28420"}"#).unwrap();
        assert_eq!(
            read_runtime_endpoint_file(&ok_file),
            Some("http://127.0.0.1:28420".to_string())
        );

        let port_only = dir.join("port-only.json");
        fs::write(&port_only, r#"{"pid":1,"port":38420}"#).unwrap();
        assert_eq!(
            read_runtime_endpoint_file(&port_only),
            Some("http://127.0.0.1:38420".to_string())
        );

        let non_loopback = dir.join("lan.json");
        fs::write(&non_loopback, r#"{"localUrl":"http://192.168.1.9:28420"}"#).unwrap();
        assert!(read_runtime_endpoint_file(&non_loopback).is_none());

        let too_big = dir.join("big.json");
        fs::write(&too_big, vec![b' '; RUNTIME_ENDPOINT_MAX_BYTES + 1]).unwrap();
        assert!(read_runtime_endpoint_file(&too_big).is_none());

        assert!(read_runtime_endpoint_file(&dir.join("missing.json")).is_none());
        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn 未绑定实例_主地址可达首次绑定_不可达拒绝追连() {
        let cfg = ServerConfig {
            server_url: "http://127.0.0.1:8420".to_string(),
            instance_id: None,
            fallback_urls: vec!["https://nas.example.ts.net:8420".to_string()],
        };
        let bound = tauri::async_runtime::block_on(resolve_startup_endpoint(
            &cfg,
            &[],
            |_url| async { Ok("inst-alpha".to_string()) },
            |_h| async { vec!["http://192.168.1.20:8420".to_string()] },
        ));
        assert_eq!(
            bound,
            Some(ResolvedEndpoint {
                url: "http://127.0.0.1:8420".to_string(),
                instance_id: "inst-alpha".to_string(),
                should_bind_instance: true,
                should_persist_primary: false,
            })
        );

        let mut probed = Vec::new();
        let refused = tauri::async_runtime::block_on(resolve_startup_endpoint(
            &cfg,
            &[],
            |url| {
                probed.push(url);
                async { Err("down".to_string()) }
            },
            |_h| async { vec!["http://192.168.1.20:8420".to_string()] },
        ));
        assert!(refused.is_none());
        assert_eq!(probed, vec!["http://127.0.0.1:8420".to_string()]);
    }

    #[test]
    fn 回环不可达_通过真实TcpListener与runtime_endpoint追回同实例并同步导航守卫() {
        let (target_url, stop) = spawn_instance_server("inst-loop-1");
        let dir = temp_dir("chase");
        let ep_file = dir.join(RUNTIME_ENDPOINT_FILE_NAME);
        fs::write(&ep_file, format!(r#"{{"localUrl":"{target_url}"}}"#)).unwrap();

        let cfg = ServerConfig {
            server_url: "http://127.0.0.1:9".to_string(), // 不可达端口
            instance_id: Some("inst-loop-1".to_string()),
            fallback_urls: vec![],
        };
        let resolved = tauri::async_runtime::block_on(resolve_startup_endpoint(
            &cfg,
            &[ep_file],
            |url| async move { probe_instance_with_timeout(&url, Duration::from_millis(800)).await },
            |_h| async { vec![] },
        ))
        .expect("应从 runtime-endpoint.json 追回真实实例");
        stop.store(true, Ordering::Relaxed);
        let _ = fs::remove_dir_all(&dir);

        assert_eq!(resolved.url, target_url);
        assert_eq!(resolved.instance_id, "inst-loop-1");
        assert!(!resolved.should_persist_primary);

        // 导航守卫跟随实际生效 origin 放行新端口、拒绝旧端口
        let active: tauri::Url = resolved.url.parse().unwrap();
        assert!(navigation_allowed(&active, &format!("{}/albums", resolved.url).parse().unwrap()));
        assert!(!navigation_allowed(&active, &"http://127.0.0.1:9/albums".parse().unwrap()));
    }

    #[test]
    fn instance_id不匹配拒绝切换_局域网udp与fallback按序兜底() {
        let cfg_lan = ServerConfig {
            server_url: "http://192.168.1.10:8420".to_string(),
            instance_id: Some("inst-home".to_string()),
            fallback_urls: vec!["https://qimeng.example.com".to_string()],
        };
        // 短备选端口返回错误实例 ID，UDP 返回同实例地址 → 仅接受 UDP 同实例地址
        let resolved_udp = tauri::async_runtime::block_on(resolve_startup_endpoint(
            &cfg_lan,
            &[],
            |url| async move {
                match url.as_str() {
                    "http://192.168.1.10:18420" => Ok("inst-stranger".to_string()),
                    "http://192.168.1.25:28420" => Ok("inst-home".to_string()),
                    _ => Err("unreachable".to_string()),
                }
            },
            |_h| async {
                vec![
                    "https://evil.example.com".to_string(), // 非私网会被过滤
                    "http://192.168.1.25:28420".to_string(),
                ]
            },
        ));
        assert_eq!(
            resolved_udp,
            Some(ResolvedEndpoint {
                url: "http://192.168.1.25:28420".to_string(),
                instance_id: "inst-home".to_string(),
                should_bind_instance: false,
                should_persist_primary: true,
            })
        );

        // 局域网全灭时回退 fallback_urls 且不覆写主地址
        let resolved_fb = tauri::async_runtime::block_on(resolve_startup_endpoint(
            &cfg_lan,
            &[],
            |url| async move {
                if url == "https://qimeng.example.com" {
                    Ok("inst-home".to_string())
                } else {
                    Err("unreachable".to_string())
                }
            },
            |_h| async { vec![] },
        ));
        assert_eq!(
            resolved_fb,
            Some(ResolvedEndpoint {
                url: "https://qimeng.example.com".to_string(),
                instance_id: "inst-home".to_string(),
                should_bind_instance: false,
                should_persist_primary: false,
            })
        );
    }

    #[test]
    fn 发现结果整理_去重排序本机与最近优先并截断上限() {
        let mut entries = vec![
            // 非法与非私网/Tailscale/空 instance_id 均被过滤
            DiscoveredServer {
                url: "https://evil.example.com".to_string(),
                instance_id: "inst-evil".to_string(),
                is_local: true,
            },
            DiscoveredServer {
                url: "http://100.64.10.2:8420".to_string(),
                instance_id: "inst-ts".to_string(),
                is_local: false,
            },
            DiscoveredServer {
                url: "http://192.168.1.11:8420".to_string(),
                instance_id: "   ".to_string(),
                is_local: false,
            },
            // 合法局域网 + 重复项（带末尾斜杠）
            DiscoveredServer {
                url: "http://192.168.1.20:8420/".to_string(),
                instance_id: "inst-lan-1".to_string(),
                is_local: false,
            },
            DiscoveredServer {
                url: "http://192.168.1.20:8420".to_string(),
                instance_id: "inst-lan-1-dup".to_string(),
                is_local: false,
            },
            // 最近可用地址
            DiscoveredServer {
                url: "http://192.168.1.30:8420".to_string(),
                instance_id: "inst-recent".to_string(),
                is_local: false,
            },
            // 本机回环（即使入参 is_local=false 也会按 URL 重算为 true 并排最前）
            DiscoveredServer {
                url: "http://127.0.0.1:8420/".to_string(),
                instance_id: " inst-local ".to_string(),
                is_local: false,
            },
        ];
        // 追加多个局域网地址验证有界截断（总共 11 条合法唯一，截断至 8 条）
        for octet in 40..48 {
            entries.push(DiscoveredServer {
                url: format!("http://192.168.1.{octet}:8420"),
                instance_id: format!("inst-extra-{octet}"),
                is_local: false,
            });
        }

        let finalized = finalize_discovered_servers(
            entries,
            Some("http://192.168.1.30:8420/"),
            MAX_DISCOVERED_SERVERS,
        );
        assert_eq!(finalized.len(), MAX_DISCOVERED_SERVERS);
        assert_eq!(
            finalized[0],
            DiscoveredServer {
                url: "http://127.0.0.1:8420".to_string(),
                instance_id: "inst-local".to_string(),
                is_local: true,
            }
        );
        assert_eq!(
            finalized[1],
            DiscoveredServer {
                url: "http://192.168.1.30:8420".to_string(),
                instance_id: "inst-recent".to_string(),
                is_local: false,
            }
        );
        assert_eq!(
            finalized[2],
            DiscoveredServer {
                url: "http://192.168.1.20:8420".to_string(),
                instance_id: "inst-lan-1".to_string(),
                is_local: false,
            }
        );
        assert!(finalize_discovered_servers(vec![], None, MAX_DISCOVERED_SERVERS).is_empty());
        assert!(finalize_discovered_servers(finalized, None, 0).is_empty());
    }

    #[test]
    fn 局域网扫描编排_过滤探活失败与合并本机回环() {
        let dir = temp_dir("scan_merge");
        let ep_file = dir.join(RUNTIME_ENDPOINT_FILE_NAME);
        fs::write(&ep_file, r#"{"localUrl":"http://127.0.0.1:18420"}"#).unwrap();

        let mut probed = Vec::new();
        let found = tauri::async_runtime::block_on(discover_lan_servers_with(
            &[ep_file],
            Some("http://192.168.1.50:8420"),
            |url| {
                probed.push(url.clone());
                async move {
                    match url.as_str() {
                        "http://127.0.0.1:18420" => Ok("inst-local-01".to_string()),
                        "http://192.168.1.40:8420" => Err("timeout".to_string()),
                        "http://192.168.1.45:8420" => Ok("inst-lan-45".to_string()),
                        "http://192.168.1.50:8420" => Ok("inst-lan-50".to_string()),
                        _ => Err("unreachable".to_string()),
                    }
                }
            },
            || async {
                vec![
                    "https://public.example.com".to_string(),
                    "http://192.168.1.40:8420".to_string(),
                    "http://192.168.1.45:8420/".to_string(),
                    "http://192.168.1.45:8420".to_string(),
                    "http://192.168.1.50:8420".to_string(),
                    "http://127.0.0.1:18420".to_string(),
                ]
            },
        ));
        let _ = fs::remove_dir_all(&dir);

        // 外部 URL 与重复项不会重复触发探活
        assert_eq!(
            probed,
            vec![
                "http://127.0.0.1:18420".to_string(),
                "http://192.168.1.40:8420".to_string(),
                "http://192.168.1.45:8420".to_string(),
                "http://192.168.1.50:8420".to_string(),
            ]
        );
        // 探活失败项被过滤，排序为：本机回环 → 最近可用 → 其余局域网
        assert_eq!(
            found,
            vec![
                DiscoveredServer {
                    url: "http://127.0.0.1:18420".to_string(),
                    instance_id: "inst-local-01".to_string(),
                    is_local: true,
                },
                DiscoveredServer {
                    url: "http://192.168.1.50:8420".to_string(),
                    instance_id: "inst-lan-50".to_string(),
                    is_local: false,
                },
                DiscoveredServer {
                    url: "http://192.168.1.45:8420".to_string(),
                    instance_id: "inst-lan-45".to_string(),
                    is_local: false,
                },
            ]
        );
    }

    #[test]
    fn 局域网扫描编排_空列表与全探活失败场景() {
        let mut probe_count = 0usize;
        let empty = tauri::async_runtime::block_on(discover_lan_servers_with(
            &[],
            None,
            |_url| {
                probe_count += 1;
                async { Ok("should-not-run".to_string()) }
            },
            || async { Vec::new() },
        ));
        assert!(empty.is_empty());
        assert_eq!(probe_count, 0);

        let all_failed = tauri::async_runtime::block_on(discover_lan_servers_with(
            &[],
            None,
            |_url| async { Err("connection refused".to_string()) },
            || async {
                vec![
                    "http://192.168.1.88:8420".to_string(),
                    "http://127.0.0.1:8420".to_string(),
                ]
            },
        ));
        assert!(all_failed.is_empty());
    }

    #[test]
    fn 局域网扫描编排_真实回环匿名探活验证() {
        let (target_url, stop) = spawn_instance_server("inst-scan-live");
        let dir = temp_dir("scan_live");
        let ep_file = dir.join(RUNTIME_ENDPOINT_FILE_NAME);
        fs::write(&ep_file, format!(r#"{{"localUrl":"{target_url}"}}"#)).unwrap();

        let found = tauri::async_runtime::block_on(discover_lan_servers_with(
            &[ep_file],
            None,
            |url| async move { probe_instance_with_timeout(&url, Duration::from_millis(800)).await },
            || async { vec!["http://127.0.0.1:9".to_string()] },
        ));
        stop.store(true, Ordering::Relaxed);
        let _ = fs::remove_dir_all(&dir);

        assert_eq!(
            found,
            vec![DiscoveredServer {
                url: target_url,
                instance_id: "inst-scan-live".to_string(),
                is_local: true,
            }]
        );
    }

    #[test]
    fn 备选端口并发竞速_首个匹配即胜出且不等待黑洞端口() {
        struct PendingForever;
        impl Future for PendingForever {
            type Output = Result<String, String>;
            fn poll(self: Pin<&mut Self>, _cx: &mut std::task::Context<'_>) -> Poll<Self::Output> {
                Poll::Pending
            }
        }

        let mut tried = HashSet::new();
        let mut started = Vec::new();
        let found = tauri::async_runtime::block_on(try_candidates_concurrent(
            vec![
                "http://192.168.1.10:18420".to_string(),
                "http://192.168.1.10:28420".to_string(),
                "http://192.168.1.10:38420".to_string(),
            ],
            "inst-home",
            true,
            &mut tried,
            |url| {
                started.push(url.clone());
                let is_target = url == "http://192.168.1.10:38420";
                async move {
                    if is_target {
                        Ok("inst-home".to_string())
                    } else {
                        PendingForever.await
                    }
                }
            },
        ));
        // 三个端口全部同时启动，且无需等待黑洞端口即可命中 38420 返回。
        assert_eq!(started.len(), 3);
        assert_eq!(
            found,
            Some(ResolvedEndpoint {
                url: "http://192.168.1.10:38420".to_string(),
                instance_id: "inst-home".to_string(),
                should_bind_instance: false,
                should_persist_primary: true,
            })
        );
    }

    #[test]
    fn 局域网黑洞预算隔离_仍触发fallback远程回退() {
        assert!(STARTUP_FALLBACK_BUDGET_MS > 0);
        assert!(STARTUP_RESOLVE_TOTAL_BUDGET_MS > STARTUP_FALLBACK_BUDGET_MS);

        let cfg = ServerConfig {
            server_url: "http://192.168.1.10:8420".to_string(),
            instance_id: Some("inst-home".to_string()),
            fallback_urls: vec!["https://nas.example.ts.net:8420".to_string()],
        };
        let mut phases = Vec::new();
        let resolved = tauri::async_runtime::block_on(resolve_startup_endpoint_phased(
            &cfg,
            &[],
            |url, phase| {
                phases.push((url.clone(), phase));
                async move {
                    if phase == ProbePhase::Fallback && url == "https://nas.example.ts.net:8420" {
                        Ok("inst-home".to_string())
                    } else {
                        Err("lan blackhole timeout".to_string())
                    }
                }
            },
            |_h| async { Vec::new() },
        ));
        assert!(phases.contains(&("http://192.168.1.10:8420".to_string(), ProbePhase::Primary)));
        assert!(phases
            .iter()
            .any(|(u, p)| u == "http://192.168.1.10:18420" && *p == ProbePhase::Lan));
        assert!(phases.contains(&(
            "https://nas.example.ts.net:8420".to_string(),
            ProbePhase::Fallback
        )));
        assert_eq!(
            resolved,
            Some(ResolvedEndpoint {
                url: "https://nas.example.ts.net:8420".to_string(),
                instance_id: "inst-home".to_string(),
                should_bind_instance: false,
                should_persist_primary: false,
            })
        );
    }
}
