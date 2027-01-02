//! 壳侧诊断落盘（2026-10-06 闪退排查增设，保留为常驻诊断设施）。
//!
//! 背景：release 版 windows_subsystem=windows 无控制台，且 2026-10-06 走查
//! 闪退时进程"干净退场"——无 Rust panic（qimeng-panic.log 空）、无 WER/事件
//! 1000/转储，系统侧零痕迹，只能靠壳自留生命周期痕迹定位。qimeng-shell.log
//! 追加写 exe 旁（target/ 内，不入库），每行独立 open-append：进程任意时刻
//! 死掉不丢已写行；写失败静默（诊断绝不反向影响功能）。

use std::fs::{self, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::OnceLock;
use std::time::{SystemTime, UNIX_EPOCH};

const LOG_FILE_NAME: &str = "qimeng-shell.log";
const LOG_BACKUP_FILE_NAME: &str = "qimeng-shell.log.1";
/// 单个诊断日志上限（2 MiB）；超出后轮转为 `.1`（总占用封顶 4 MiB）。
const MAX_LOG_BYTES: u64 = 2 * 1024 * 1024;

static FALLBACK_LOG_DIR: OnceLock<PathBuf> = OnceLock::new();

/// 注册 `app_log_dir` 作为 exe 目录不可写（如只读安装目录）时的诊断日志回退位置。
pub(crate) fn init_fallback_log_dir(dir: PathBuf) {
    let _ = FALLBACK_LOG_DIR.set(dir);
}

fn rotate_if_oversized(path: &Path, backup_path: &Path, max_bytes: u64) {
    if fs::metadata(path)
        .map(|meta| meta.len() >= max_bytes)
        .unwrap_or(false)
    {
        // Windows 上 rename 目标已存在会报错，先删旧备份再原子改名。
        let _ = fs::remove_file(backup_path);
        let _ = fs::rename(path, backup_path);
    }
}

fn append_bounded_line(dir: &Path, line: &[u8], max_bytes: u64) -> std::io::Result<()> {
    let path = dir.join(LOG_FILE_NAME);
    let backup_path = dir.join(LOG_BACKUP_FILE_NAME);
    rotate_if_oversized(&path, &backup_path, max_bytes);
    let mut file = OpenOptions::new()
        .create(true)
        .append(true)
        .write(true)
        .open(path)?;
    file.write_all(line)
}

fn write_trace_line(
    primary_dir: Option<&Path>,
    fallback_dir: Option<&Path>,
    line: &[u8],
    max_bytes: u64,
) {
    if let Some(dir) = primary_dir {
        if append_bounded_line(dir, line, max_bytes).is_ok() {
            return;
        }
    }
    if let Some(dir) = fallback_dir {
        if fs::create_dir_all(dir).is_ok() {
            let _ = append_bounded_line(dir, line, max_bytes);
        }
    }
}

/// 记一条诊断痕迹（毫秒时间戳 + 线程名 + 消息）。
pub(crate) fn trace(msg: &str) {
    let secs = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_millis())
        .unwrap_or(0);
    let thread = std::thread::current()
        .name()
        .unwrap_or("<unnamed>")
        .to_string();
    let line = format!("[{secs}] [{thread}] {msg}\r\n");
    let exe_dir = std::env::current_exe()
        .ok()
        .and_then(|exe| exe.parent().map(Path::to_path_buf));
    write_trace_line(
        exe_dir.as_deref(),
        FALLBACK_LOG_DIR.get().map(PathBuf::as_path),
        line.as_bytes(),
        MAX_LOG_BYTES,
    );
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicU64, Ordering};

    static TEST_SEQ: AtomicU64 = AtomicU64::new(1);

    fn temp_dir(tag: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "qm_diag_{}_{}_{}",
            tag,
            std::process::id(),
            TEST_SEQ.fetch_add(1, Ordering::Relaxed)
        ));
        let _ = fs::remove_dir_all(&dir);
        fs::create_dir_all(&dir).expect("创建临时目录应成功");
        dir
    }

    #[test]
    fn 超出上限后轮转为备份文件() {
        let dir = temp_dir("rotate");
        append_bounded_line(&dir, b"first-line\n", 16).expect("首行写入应成功");
        append_bounded_line(&dir, b"second-line\n", 16).expect("次行写入应成功");
        append_bounded_line(&dir, b"third\n", 16).expect("触发轮转写入应成功");

        let active = fs::read_to_string(dir.join(LOG_FILE_NAME)).expect("应存在活跃日志");
        let backup = fs::read_to_string(dir.join(LOG_BACKUP_FILE_NAME)).expect("应存在轮转备份");
        assert_eq!(active, "third\n");
        assert_eq!(backup, "first-line\nsecond-line\n");
        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn 主目录不可写时回退至备选日志目录() {
        let dir = temp_dir("fallback");
        let file_as_primary = dir.join("not-a-dir");
        fs::write(&file_as_primary, b"x").expect("创建占位文件应成功");
        let fallback_dir = dir.join("logs");

        write_trace_line(Some(&file_as_primary), Some(&fallback_dir), b"hello\n", 1024);
        assert_eq!(
            fs::read_to_string(fallback_dir.join(LOG_FILE_NAME)).expect("回退目录应写入成功"),
            "hello\n"
        );
        let _ = fs::remove_dir_all(&dir);
    }
}
