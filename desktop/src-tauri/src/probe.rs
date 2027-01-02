//! 保存服务器配置前的匿名 `/api/v1/instance` 探活与响应校验。
//!
//! 约束：Go 服务端刻意零 CORS 且设置窗 CSP 严格锁定 `connect-src ipc: http://ipc.localhost`，
//! 探活必须在 Rust 侧发起；禁用重定向、限制超时与响应体上限，失败绝不覆盖既有配置。

use serde::Deserialize;
use std::sync::OnceLock;
use std::time::Duration;

/// 服务端匿名实例探活路径（协议 `api/openapi.yaml` `GET /api/v1/instance`）
pub const INSTANCE_PROBE_PATH: &str = "/api/v1/instance";
/// 探活总超时（5 秒，局域网/隧道短探活窗口，超时即报错不阻塞保存）
pub const PROBE_TIMEOUT_SECS: u64 = 5;
/// 探活响应体读取上限（64 KiB，防止异常/恶意服务端返回超大载荷）
pub const PROBE_MAX_BODY_BYTES: usize = 64 * 1024;

static PROBE_CLIENT: OnceLock<Result<reqwest::Client, String>> = OnceLock::new();

fn shared_probe_client() -> Result<&'static reqwest::Client, String> {
    PROBE_CLIENT
        .get_or_init(|| {
            reqwest::Client::builder()
                .redirect(reqwest::redirect::Policy::none())
                // 显式禁用系统/环境变量代理（HTTP_PROXY/HTTPS_PROXY/ALL_PROXY）：局域网/Tailscale 探活与
                // 回环单测均应直连目标服务端，避免被宿主代理劫持导致误超时或误连
                .no_proxy()
                .build()
                .map_err(|e| format!("初始化探活客户端失败：{e}"))
        })
        .as_ref()
        .map_err(Clone::clone)
}

#[derive(Deserialize)]
struct InstanceProbePayload {
    #[serde(rename = "instanceId")]
    instance_id: Option<String>,
}

/// 基于已规范化的服务端根地址拼装 `/api/v1/instance` 探活 URL。
pub fn build_instance_probe_url(normalized_base: &str) -> Result<tauri::Url, String> {
    let mut url =
        tauri::Url::parse(normalized_base).map_err(|e| format!("探活地址无法解析：{e}"))?;
    if !matches!(url.scheme(), "http" | "https") {
        return Err(format!(
            "探活仅支持 http/https，不支持的协议：{}",
            url.scheme()
        ));
    }
    if url.host_str().filter(|h| !h.is_empty()).is_none() {
        return Err("探活地址缺少主机名".to_string());
    }
    url.set_path(INSTANCE_PROBE_PATH);
    url.set_query(None);
    url.set_fragment(None);
    Ok(url)
}

/// 校验并追加响应分块到有界缓冲区，超出 `max_bytes` 立即拒绝。
pub fn append_bounded_chunk(
    buf: &mut Vec<u8>,
    chunk: &[u8],
    max_bytes: usize,
) -> Result<(), String> {
    if buf.len().saturating_add(chunk.len()) > max_bytes {
        return Err("服务端实例信息响应体积超出上限".to_string());
    }
    buf.extend_from_slice(chunk);
    Ok(())
}

/// 校验 `/api/v1/instance` 响应体：体积 ≤ 64 KiB、合法 JSON 且包含非空字符串 `instanceId`。
pub fn validate_instance_probe_body(body: &[u8]) -> Result<String, String> {
    if body.len() > PROBE_MAX_BODY_BYTES {
        return Err("服务端实例信息响应体积超出上限".to_string());
    }
    let payload: InstanceProbePayload = serde_json::from_slice(body)
        .map_err(|_| "目标地址返回的不是有效的绮梦影库实例信息".to_string())?;
    let Some(id) = payload
        .instance_id
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
    else {
        return Err("目标地址不是有效的绮梦影库服务端（缺少 instanceId）".to_string());
    };
    Ok(id)
}

/// 向 `<normalized_base>/api/v1/instance` 发起匿名 `GET` 探活，返回校验通过的 `instanceId`。
pub async fn probe_instance(normalized_base: &str) -> Result<String, String> {
    probe_instance_with_timeout(normalized_base, Duration::from_secs(PROBE_TIMEOUT_SECS)).await
}

/// 同 `probe_instance`，允许启动自动追端口场景使用更短超时以免阻塞开窗。
pub async fn probe_instance_with_timeout(
    normalized_base: &str,
    timeout: Duration,
) -> Result<String, String> {
    let url = build_instance_probe_url(normalized_base)?;
    let client = shared_probe_client()?;

    let mut resp = client.get(url).timeout(timeout).send().await.map_err(|e| {
        if e.is_timeout() {
            "连接服务器超时，请确认地址与端口可达".to_string()
        } else if e.is_connect() {
            "无法连接到服务器，请确认服务端已启动且网络可达".to_string()
        } else {
            format!("请求服务器探活失败：{e}")
        }
    })?;

    let status = resp.status();
    if status.is_redirection() {
        return Err(format!(
            "服务端探活失败：禁止重定向（HTTP {}）",
            status.as_u16()
        ));
    }
    if status != reqwest::StatusCode::OK {
        return Err(format!("服务端探活失败：HTTP {}", status.as_u16()));
    }
    if let Some(len) = resp.content_length() {
        if len > PROBE_MAX_BODY_BYTES as u64 {
            return Err("服务端实例信息响应体积超出上限".to_string());
        }
    }

    let mut body = Vec::new();
    while let Some(chunk) = resp
        .chunk()
        .await
        .map_err(|e| format!("读取服务端探活响应失败：{e}"))?
    {
        append_bounded_chunk(&mut body, &chunk, PROBE_MAX_BODY_BYTES)?;
    }
    validate_instance_probe_body(&body)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::io::{Read, Write};
    use std::net::TcpListener;

    fn spawn_single_http_response(response: Vec<u8>) -> String {
        let listener = TcpListener::bind("127.0.0.1:0").expect("绑定回环测试端口应成功");
        let addr = listener.local_addr().expect("读取回环地址应成功");
        std::thread::spawn(move || {
            if let Ok((mut stream, _)) = listener.accept() {
                let mut req_buf = [0u8; 1024];
                let _ = stream.read(&mut req_buf);
                let _ = stream.write_all(&response);
                let _ = stream.flush();
            }
        });
        format!("http://{addr}")
    }

    #[test]
    fn 拼装探活url_规范化根地址与ipv6() {
        assert_eq!(
            build_instance_probe_url("http://192.0.2.8:8420")
                .unwrap()
                .as_str(),
            "http://192.0.2.8:8420/api/v1/instance"
        );
        assert_eq!(
            build_instance_probe_url("https://nas.local/")
                .unwrap()
                .as_str(),
            "https://nas.local/api/v1/instance"
        );
        assert_eq!(
            build_instance_probe_url("http://[::1]:8420")
                .unwrap()
                .as_str(),
            "http://[::1]:8420/api/v1/instance"
        );
        assert!(build_instance_probe_url("ftp://nas.local").is_err());
        assert!(build_instance_probe_url("http://").is_err());
    }

    #[test]
    fn 响应体校验_合法与各类非法输入() {
        assert_eq!(
            validate_instance_probe_body(br#"{"instanceId":"inst-001","version":"1.2.3"}"#)
                .expect("合法响应应通过"),
            "inst-001"
        );
        assert!(validate_instance_probe_body(br#"{"version":"1.2.3"}"#).is_err());
        assert!(validate_instance_probe_body(br#"{"instanceId":"   "}"#).is_err());
        assert!(validate_instance_probe_body(br#"{"instanceId":123}"#).is_err());
        assert!(validate_instance_probe_body(b"<html>not json</html>").is_err());

        let oversized = vec![b'a'; PROBE_MAX_BODY_BYTES + 1];
        assert!(validate_instance_probe_body(&oversized).is_err());
    }

    #[test]
    fn 分块追加超限即拒绝() {
        let mut buf = Vec::new();
        assert!(append_bounded_chunk(&mut buf, &[1u8; 64], 64).is_ok());
        assert!(append_bounded_chunk(&mut buf, &[2u8; 1], 64).is_err());
    }

    #[test]
    fn 异步探活_成功_禁重定向_非200与超限拒绝() {
        let ok_base = spawn_single_http_response(
            b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 39\r\nConnection: close\r\n\r\n{\"instanceId\":\"qimeng-1\",\"version\":\"1\"}"
                .to_vec(),
        );
        let id = tauri::async_runtime::block_on(probe_instance(&ok_base))
            .expect("200 合法实例响应应通过");
        assert_eq!(id, "qimeng-1");

        let redir_base = spawn_single_http_response(
            b"HTTP/1.1 302 Found\r\nLocation: http://evil.example.com/\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                .to_vec(),
        );
        let err = tauri::async_runtime::block_on(probe_instance(&redir_base))
            .expect_err("重定向必须拒绝");
        assert!(err.contains("重定向"), "错误信息应明确提示禁止重定向：{err}");

        let bad_status_base = spawn_single_http_response(
            b"HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
                .to_vec(),
        );
        assert!(tauri::async_runtime::block_on(probe_instance(&bad_status_base)).is_err());

        let oversized_len = PROBE_MAX_BODY_BYTES + 1;
        let big_resp = format!(
            "HTTP/1.1 200 OK\r\nContent-Length: {oversized_len}\r\nConnection: close\r\n\r\n"
        );
        let big_base = spawn_single_http_response(big_resp.into_bytes());
        assert!(tauri::async_runtime::block_on(probe_instance(&big_base)).is_err());
    }

    #[test]
    fn 共享客户端_单请求超时独立生效且不影响后续请求() {
        let listener = TcpListener::bind("127.0.0.1:0").expect("绑定慢响应测试端口应成功");
        let slow_addr = listener.local_addr().expect("读取慢响应端口应成功");
        std::thread::spawn(move || {
            if let Ok((_stream, _)) = listener.accept() {
                std::thread::sleep(Duration::from_millis(400));
            }
        });
        let slow_base = format!("http://{slow_addr}");
        let err = tauri::async_runtime::block_on(probe_instance_with_timeout(
            &slow_base,
            Duration::from_millis(120),
        ))
        .expect_err("慢响应应触发单请求超时");
        assert!(err.contains("超时"), "应返回超时错误：{err}");

        let ok_base = spawn_single_http_response(
            b"HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 40\r\nConnection: close\r\n\r\n{\"instanceId\":\"qimeng-ok\",\"version\":\"1\"}"
                .to_vec(),
        );
        let id = tauri::async_runtime::block_on(probe_instance_with_timeout(
            &ok_base,
            Duration::from_secs(2),
        ))
        .expect("超时后共享客户端应继续正常探活");
        assert_eq!(id, "qimeng-ok");
    }
}
