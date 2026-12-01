# 从桌面技能固化过来的副本（MCP 使用）

来源：`%USERPROFILE%\Desktop\AI\skill\AI技能_推特媒体全量抓取与撤回保护`
固化时间：2026-11-26

## 为什么复制而不是引用

平台 MCP 需要一套**位置稳定**的实现，避免每次会话重新上传技能目录。
本副本只作为 MCP 的默认引擎；算法与账本格式仍由原技能维护。

## 目录内容

- `scripts/` 归档脚本（`batch_archiver.py` 暂存、`push_staged.py` 入库推送、`sync_phone.py` ADB）
- `references/` 操作与状态说明
- `config_rules.json` 角色/主题正则
- `targets_registry.json` 关注对象注册表（**本副本即 MCP 的权威注册表**）

## 刻意不包含

- `cookies.txt`：登录凭据不随仓库分发。MCP 通过 `QIMENG_TWITTER_COOKIES`
  （或 `TWITTER_COOKIES_FILE`、技能根 `cookies.txt`）读取。
- 历史一次性脚本与审计产物。

## 两个安全线的约定

| 用途 | 工具 | 凭据 |
|---|---|---|
| 公开资料（昵称/简介/粉丝/头像 URL） | `twitter.profile` | gallery-dl guest token，**不用登录 cookie** |
| 头像下载与校验 | `twitter.avatar` | 同上，**不用登录 cookie** |
| 时间轴媒体（增量下载） | `twitter.stage` | 登录 cookie，串行 + 间隔 + 遇限流即停 |
| 入库与手机推送 | `twitter.push` | 登录 cookie（手机段需要 ADB） |

## 环境变量（均可选）

- `QIMENG_TWITTER_SKILL_DIR` 技能目录
- `QIMENG_TWITTER_REGISTRY` 注册表路径
- `QIMENG_TWITTER_STAGE_DIR` 待审根（默认 `~/Desktop/推特待审推送`）
- `QIMENG_TWITTER_COOKIES` cookie 文件
- `ADB_PATH` adb 可执行文件

## 同步策略

若原技能升级了脚本，把 `scripts/` 再复制一次覆盖本目录即可；
`targets_registry.json` 以本副本为准，不要用桌面副本反向覆盖。
